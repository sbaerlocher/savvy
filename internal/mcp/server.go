// Package mcp serves a user's cards, vouchers and gift cards to AI agents over the Model Context
// Protocol (Streamable HTTP, stateless), behind savvy's own OAuth server.
package mcp

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/auth"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"savvy/internal/logsafe"
	"savvy/internal/middleware"
	"savvy/internal/services"
)

// ResourceMetadataPath is the protected resource metadata (RFC 9728) of /mcp,
// announced in the WWW-Authenticate header of every 401.
const ResourceMetadataPath = "/.well-known/oauth-protected-resource/mcp"

// Options are the dependencies of the MCP endpoint.
type Options struct {
	OAuthService    services.OAuthServiceInterface
	CardService     services.CardServiceInterface
	VoucherService  services.VoucherServiceInterface
	GiftCardService services.GiftCardServiceInterface
	AuthzService    services.AuthzServiceInterface
	// ShareService and UserService back the share tools, which are missing
	// without them.
	ShareService services.ShareServiceInterface
	UserService  services.UserServiceInterface
	// ToolCalls backs the rate limits of the tools. Without it a limited call fails.
	ToolCalls services.MCPToolCallServiceInterface
	// UserLimiter limits requests per token user (same budget as the user's
	// session API traffic). Nil disables the per-user limit.
	UserLimiter *middleware.UserRateLimiter
	// Each switch registers the tools of its resource.
	EnableCards     bool
	EnableVouchers  bool
	EnableGiftCards bool
	// Location is the timezone of the voucher status and of today; nil means UTC.
	Location *time.Location
	Version  string
}

// errVerifyUnavailable is the answer when the token could not be checked for
// an infrastructure reason. The SDK writes it as the 500 body, so it says nothing.
var errVerifyUnavailable = errors.New("token verification unavailable")

// NewHandler returns the /mcp HTTP handler: bearer token check, then the MCP
// server. Every request gets the same server; the user comes from the token.
func NewHandler(opts Options) http.Handler {
	server := newServer(opts)
	var handler http.Handler = sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server },
		&sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	if opts.UserLimiter != nil {
		handler = limitPerUser(opts.UserLimiter, handler)
	}
	return rejectBatches(auth.RequireBearerToken(tokenVerifier(opts.OAuthService), &auth.RequireBearerTokenOptions{
		ResourceMetadataURL: opts.OAuthService.Issuer() + ResourceMetadataPath,
	})(handler))
}

// MaxBodyBytes caps a POST to /mcp; one tool call needs a few hundred bytes.
const MaxBodyBytes = 64 << 10

// rejectBatches refuses JSON-RPC batches and oversized bodies. The SDK still
// accepts batches from protocol versions before 2025-06-18 (also when the
// MCP-Protocol-Version header is missing) and runs their calls concurrently,
// so one request would spend one rate-limit token on any number of calls.
func rejectBatches(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			next.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, MaxBodyBytes+1))
		if err != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		if len(body) > MaxBodyBytes {
			http.Error(w, http.StatusText(http.StatusRequestEntityTooLarge), http.StatusRequestEntityTooLarge)
			return
		}
		if trimmed := bytes.TrimLeft(body, " \t\r\n"); len(trimmed) > 0 && trimmed[0] == '[' {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		next.ServeHTTP(w, r)
	})
}

// limitPerUser rate-limits by the token's user. It runs after the bearer
// check, which puts the TokenInfo into the request context.
func limitPerUser(limiter *middleware.UserRateLimiter, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		info := auth.TokenInfoFromContext(r.Context())
		if info == nil {
			http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
			return
		}
		userID, err := uuid.Parse(info.UserID)
		if err != nil {
			http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
			return
		}
		if !limiter.GetLimiter(userID).Allow() {
			http.Error(w, http.StatusText(http.StatusTooManyRequests), http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func newServer(opts Options) *sdk.Server {
	server := sdk.NewServer(&sdk.Implementation{Name: "savvy", Version: opts.Version},
		// Tools capability even without tools: tools/list answers [] when all resources are off.
		&sdk.ServerOptions{Capabilities: &sdk.ServerCapabilities{Tools: &sdk.ToolCapabilities{}}})
	server.AddReceivingMiddleware(neutralArgumentErrors)
	if opts.EnableCards {
		registerCardTools(server, &cardTools{cards: opts.CardService, authz: opts.AuthzService, toolCalls: opts.ToolCalls})
	}
	if opts.EnableVouchers {
		location := opts.Location
		if location == nil {
			location = time.UTC
		}
		registerVoucherTools(server, &voucherTools{vouchers: opts.VoucherService, authz: opts.AuthzService, toolCalls: opts.ToolCalls, location: location})
	}
	if opts.EnableGiftCards {
		registerGiftCardTools(server, &giftCardTools{giftCards: opts.GiftCardService, authz: opts.AuthzService, toolCalls: opts.ToolCalls})
	}
	if shares := newShareTools(opts); shares != nil {
		registerShareTools(server, shares)
	}
	return server
}

// tokenVerifier checks the bearer token with the OAuth service. Rejected
// tokens become the SDK's invalid-token error (401 with WWW-Authenticate).
func tokenVerifier(oauthService services.OAuthServiceInterface) auth.TokenVerifier {
	return func(ctx context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
		info, err := oauthService.VerifyAccessToken(ctx, token)
		if err != nil {
			if errors.Is(err, services.ErrOAuthInvalidToken) {
				return nil, auth.ErrInvalidToken
			}
			slog.ErrorContext(ctx, "MCP token verification failed", "error", logsafe.Error(err))
			return nil, errVerifyUnavailable
		}
		return &auth.TokenInfo{
			UserID:     info.UserID.String(),
			Scopes:     info.Scopes,
			Expiration: info.Expiration,
		}, nil
	}
}

// neutralArgumentErrors replaces tool errors that did not come from a savvy
// tool, such as the SDK's schema validation of the arguments. Those messages
// quote the offending value, which may be a card number or voucher code.
func neutralArgumentErrors(next sdk.MethodHandler) sdk.MethodHandler {
	return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
		result, err := next(ctx, method, req)
		res, ok := result.(*sdk.CallToolResult)
		if err != nil || !ok || res == nil || !res.IsError {
			return result, err
		}
		var te *toolError
		if errors.As(res.GetError(), &te) {
			return result, err
		}
		res.Content = []sdk.Content{&sdk.TextContent{Text: msgInvalidArguments}}
		res.StructuredContent = nil
		if call, ok := req.(*sdk.CallToolRequest); ok && call.Params != nil {
			userID := ""
			if call.Extra != nil && call.Extra.TokenInfo != nil {
				userID = call.Extra.TokenInfo.UserID
			}
			slog.InfoContext(ctx, "MCP tool call", "tool", logsafe.String(call.Params.Name), "user_id", userID, "outcome", "invalid")
		}
		return res, nil
	}
}
