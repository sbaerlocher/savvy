// Package handlers contains HTTP handlers.
package handlers

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/labstack/echo/v5"

	"savvy/internal/logsafe"
	"savvy/internal/middleware"
	"savvy/internal/models"
	"savvy/internal/services"
)

// OAuthServerHandler serves savvy's OAuth 2.1 authorization server for MCP
// clients: metadata, dynamic client registration, the authorization endpoint
// and the token endpoint. The consent decision itself is a session API
// endpoint (api.OAuthGrantsHandler).
type OAuthServerHandler struct {
	oauthService      services.OAuthServiceInterface
	requireFreshLogin bool
}

// NewOAuthServerHandler creates the OAuth authorization server handler.
func NewOAuthServerHandler(oauthService services.OAuthServiceInterface) *OAuthServerHandler {
	return &OAuthServerHandler{oauthService: oauthService}
}

// RequireFreshOAuthLogin makes the authorization endpoint send an account
// bound to the OIDC provider through the provider's login first, unless its
// OAuth login is at most services.OAuthConsentMaxLoginAge old.
func (h *OAuthServerHandler) RequireFreshOAuthLogin() {
	h.requireFreshLogin = true
}

// oauthErrorResponse is the error body of the token and registration endpoints
// (RFC 6749 §5.2, RFC 7591 §3.2.2).
type oauthErrorResponse struct {
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description,omitempty"`
}

// AuthorizationServerMetadata serves RFC 8414 metadata.
// GET /.well-known/oauth-authorization-server
func (h *OAuthServerHandler) AuthorizationServerMetadata(c *echo.Context) error {
	issuer := h.oauthService.Issuer()
	return c.JSON(http.StatusOK, map[string]any{
		"issuer":                                issuer,
		"authorization_endpoint":                issuer + "/oauth/authorize",
		"token_endpoint":                        issuer + "/oauth/token",
		"registration_endpoint":                 issuer + "/oauth/register",
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"none"},
		"scopes_supported":                      services.SupportedScopes(),
	})
}

// ProtectedResourceMetadata serves RFC 9728 metadata for the MCP endpoint.
// GET /.well-known/oauth-protected-resource and /.well-known/oauth-protected-resource/mcp
func (h *OAuthServerHandler) ProtectedResourceMetadata(c *echo.Context) error {
	issuer := h.oauthService.Issuer()
	return c.JSON(http.StatusOK, map[string]any{
		"resource":                 issuer + "/mcp",
		"authorization_servers":    []string{issuer},
		"scopes_supported":         services.SupportedScopes(),
		"bearer_methods_supported": []string{"header"},
	})
}

// registerRequest is the client metadata savvy reads from a registration request.
type registerRequest struct {
	RedirectURIs            []string `json:"redirect_uris"`
	ClientName              string   `json:"client_name"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
}

// registerResponse is the RFC 7591 client information response. Every client
// is public and may use both grant types, whatever subset it asked for.
type registerResponse struct {
	ClientID                string   `json:"client_id"`
	ClientIDIssuedAt        int64    `json:"client_id_issued_at"`
	ClientName              string   `json:"client_name,omitempty"`
	RedirectURIs            []string `json:"redirect_uris"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
}

// Register registers a public client (RFC 7591).
// POST /oauth/register
func (h *OAuthServerHandler) Register(c *echo.Context) error {
	var req registerRequest
	if err := json.NewDecoder(c.Request().Body).Decode(&req); err != nil {
		return c.JSON(http.StatusBadRequest, oauthErrorResponse{
			Error:            services.OAuthErrInvalidClientMetadata,
			ErrorDescription: "request body must be a JSON object",
		})
	}

	client, err := h.oauthService.RegisterClient(c.Request().Context(), services.ClientRegistration{
		RedirectURIs:            req.RedirectURIs,
		ClientName:              req.ClientName,
		TokenEndpointAuthMethod: req.TokenEndpointAuthMethod,
		GrantTypes:              req.GrantTypes,
		ResponseTypes:           req.ResponseTypes,
	})
	if err != nil {
		var oerr *services.OAuthError
		if errors.As(err, &oerr) {
			return c.JSON(http.StatusBadRequest, oauthErrorResponse{Error: oerr.Code, ErrorDescription: oerr.Description})
		}
		slog.ErrorContext(c.Request().Context(), "oauth client registration failed", "error", logsafe.Error(err))
		return c.JSON(http.StatusInternalServerError, oauthErrorResponse{Error: "server_error"})
	}

	slog.InfoContext(c.Request().Context(), "oauth client registered", "client_id", client.ClientID)
	return c.JSON(http.StatusCreated, registerResponse{
		ClientID:                client.ClientID,
		ClientIDIssuedAt:        client.CreatedAt.Unix(),
		ClientName:              client.ClientName,
		RedirectURIs:            client.RedirectURIs,
		GrantTypes:              []string{"authorization_code", "refresh_token"},
		ResponseTypes:           []string{"code"},
		TokenEndpointAuthMethod: "none",
	})
}

// Authorize is the authorization endpoint. Without a session it sends the user
// to the login page and back here afterwards; with RequireFreshOAuthLogin, an
// account bound to the OIDC provider without a recent OAuth login goes through
// the provider's login. A valid request continues on the SPA consent page
// /connect with the same query.
//
// An invalid request is never redirected to the client, not even with a
// verified redirect_uri: registration is open, so anyone can register a
// redirect_uri and turn an error redirect into an open redirect without a
// user click (RFC 9700 §4.11.2). Only the consent decision, after the user
// acted, sends the browser to the client.
// GET /oauth/authorize
func (h *OAuthServerHandler) Authorize(c *echo.Context) error {
	user, ok := c.Get("current_user").(*models.User)
	if !ok || user == nil {
		return c.Redirect(http.StatusFound, "/login?next="+url.QueryEscape(c.Request().URL.RequestURI()))
	}

	query := c.Request().URL.Query()
	if name := services.RepeatedAuthorizeParam(query); name != "" {
		return c.String(http.StatusBadRequest, "Invalid authorization request: parameter "+name+" is repeated")
	}
	params := services.AuthorizeParams{
		ResponseType:        query.Get("response_type"),
		ClientID:            query.Get("client_id"),
		RedirectURI:         query.Get("redirect_uri"),
		Scope:               query.Get("scope"),
		State:               query.Get("state"),
		CodeChallenge:       query.Get("code_challenge"),
		CodeChallengeMethod: query.Get("code_challenge_method"),
	}

	if _, err := h.oauthService.ValidateAuthorize(c.Request().Context(), params); err != nil {
		var aerr *services.AuthorizeError
		if !errors.As(err, &aerr) {
			slog.ErrorContext(c.Request().Context(), "oauth authorize validation failed",
				"client_id", logsafe.String(params.ClientID), "error", logsafe.Error(err))
			return c.String(http.StatusInternalServerError, "Internal server error")
		}
		return c.String(http.StatusBadRequest, "Invalid authorization request: "+aerr.Description)
	}

	if h.requireFreshLogin && middleware.ConsentNeedsOAuthLogin(c, user, time.Now(), services.OAuthConsentMaxLoginAge) {
		return c.Redirect(http.StatusFound, "/auth/oauth/login?next="+url.QueryEscape(c.Request().URL.RequestURI()))
	}

	return c.Redirect(http.StatusFound, "/connect?"+c.Request().URL.RawQuery)
}

// Token is the token endpoint for public clients: grant types
// authorization_code and refresh_token, parameters form-encoded in the body.
// POST /oauth/token
func (h *OAuthServerHandler) Token(c *echo.Context) error {
	header := c.Response().Header()
	header.Set("Cache-Control", "no-store")
	header.Set("Pragma", "no-cache")

	r := c.Request()
	if err := r.ParseForm(); err != nil {
		return tokenError(c, &services.OAuthError{Code: services.OAuthErrInvalidRequest, Description: "malformed request body"})
	}
	// PostForm holds only the body: RFC 6749 §3.2 keeps credentials out of the URL.
	form := r.PostForm
	if name := services.RepeatedTokenParam(form); name != "" {
		return tokenError(c, &services.OAuthError{Code: services.OAuthErrInvalidRequest, Description: "parameter " + name + " is repeated"})
	}

	ctx := r.Context()
	var (
		resp *services.TokenResponse
		err  error
	)
	switch grantType := form.Get("grant_type"); grantType {
	case "authorization_code":
		resp, err = h.oauthService.ExchangeCode(ctx, form.Get("client_id"), form.Get("code"),
			form.Get("redirect_uri"), form.Get("code_verifier"))
	case "refresh_token":
		resp, err = h.oauthService.Refresh(ctx, form.Get("client_id"), form.Get("refresh_token"), form.Get("scope"))
	case "":
		return tokenError(c, &services.OAuthError{Code: services.OAuthErrInvalidRequest, Description: "grant_type is required"})
	default:
		return tokenError(c, &services.OAuthError{
			Code:        services.OAuthErrUnsupportedGrantType,
			Description: "grant_type must be authorization_code or refresh_token",
		})
	}
	if err != nil {
		var oerr *services.OAuthError
		if errors.As(err, &oerr) {
			return tokenError(c, oerr)
		}
		slog.ErrorContext(ctx, "oauth token request failed",
			"client_id", logsafe.String(form.Get("client_id")), "error", logsafe.Error(err))
		return c.JSON(http.StatusInternalServerError, oauthErrorResponse{Error: "server_error"})
	}

	return c.JSON(http.StatusOK, map[string]any{
		"access_token":  resp.AccessToken,
		"token_type":    resp.TokenType,
		"expires_in":    resp.ExpiresIn,
		"refresh_token": resp.RefreshToken,
		"scope":         resp.Scope,
	})
}

// tokenError writes an RFC 6749 §5.2 error: 401 for invalid_client, else 400.
func tokenError(c *echo.Context, oerr *services.OAuthError) error {
	status := http.StatusBadRequest
	if oerr.Code == services.OAuthErrInvalidClient {
		status = http.StatusUnauthorized
	}
	return c.JSON(status, oauthErrorResponse{Error: oerr.Code, ErrorDescription: oerr.Description})
}
