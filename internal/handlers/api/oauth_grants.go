// Package api contains JSON API handlers for the SvelteKit frontend.
package api //nolint:revive // "api" is a meaningful package name for API handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	"savvy/internal/i18n"
	"savvy/internal/logsafe"
	"savvy/internal/middleware"
	"savvy/internal/models"
	"savvy/internal/services"
)

// unnamedClientKey is the i18n key of the name shown for a client that
// registered without client_name.
const unnamedClientKey = "oauth.unnamed_client"

// OAuth access levels the user chooses on the consent page.
const (
	oauthAccessRead  = "read"
	oauthAccessWrite = "write"
)

// OAuthGrantsHandler serves the session side of savvy's OAuth server: the
// consent page data, the consent decision and the user's connected clients.
type OAuthGrantsHandler struct {
	oauthService      services.OAuthServiceInterface
	requireFreshLogin bool
}

// NewOAuthGrantsHandler creates the OAuth consent and grants API handler.
func NewOAuthGrantsHandler(oauthService services.OAuthServiceInterface) *OAuthGrantsHandler {
	return &OAuthGrantsHandler{oauthService: oauthService}
}

// RequireFreshOAuthLogin makes the consent endpoints answer 401
// login_required for an account bound to the OIDC provider whose OAuth login
// is older than services.OAuthConsentMaxLoginAge. The consent page then
// restarts at /oauth/authorize, which leads through the provider's login.
func (h *OAuthGrantsHandler) RequireFreshOAuthLogin() {
	h.requireFreshLogin = true
}

// OAuthAuthorizeInfoResponse describes an authorization request for the consent page.
type OAuthAuthorizeInfoResponse struct {
	ClientName      string   `json:"client_name"`
	RedirectURIHost string   `json:"redirect_uri_host"`
	Scopes          []string `json:"scopes"`
	// Access lists the choices the user may grant: ["read"] or ["read", "write"].
	Access []string `json:"access"`
	// AccountID and AccountEmail name the account that would grant access.
	// The decision must send AccountID back unchanged.
	AccountID    string `json:"account_id"`
	AccountEmail string `json:"account_email"`
}

// OAuthDecisionRequest is the consent decision: the original authorization
// request parameters plus the user's choice.
type OAuthDecisionRequest struct {
	ResponseType        string `json:"response_type"`
	ClientID            string `json:"client_id"`
	RedirectURI         string `json:"redirect_uri"`
	Scope               string `json:"scope"`
	State               string `json:"state"`
	CodeChallenge       string `json:"code_challenge"`
	CodeChallengeMethod string `json:"code_challenge_method"`
	Approve             bool   `json:"approve"`
	// Access is "read" or "write"; only read when approve is false.
	Access string `json:"access"`
	// AccountID is the account the consent page was shown for. A decision
	// from another account (login switched in a second tab) is refused.
	AccountID string `json:"account_id"`
}

// OAuthRedirectResponse tells the SPA where to send the browser.
type OAuthRedirectResponse struct {
	RedirectTo string `json:"redirect_to"`
}

// OAuthGrantResponse is a connected client on the security page.
type OAuthGrantResponse struct {
	ID         string     `json:"id"`
	ClientName string     `json:"client_name"`
	Access     string     `json:"access"`
	Scopes     []string   `json:"scopes"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

// AuthorizeInfo validates an authorization request again and describes it
// for the consent page.
// GET /api/v1/oauth/authorize/info?<authorization request parameters>
func (h *OAuthGrantsHandler) AuthorizeInfo(c *echo.Context) error {
	user, ok := c.Get("current_user").(*models.User)
	if !ok || user == nil {
		return oauthUnauthorized(c)
	}
	if h.needsLogin(c, user) {
		return oauthLoginRequired(c)
	}

	query := c.Request().URL.Query()
	if name := services.RepeatedAuthorizeParam(query); name != "" {
		return c.JSON(http.StatusBadRequest, ErrorResponse{
			Error: services.OAuthErrInvalidRequest, Message: "parameter " + name + " is repeated",
		})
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
	req, err := h.oauthService.ValidateAuthorize(c.Request().Context(), params)
	if err != nil {
		var aerr *services.AuthorizeError
		if errors.As(err, &aerr) {
			return c.JSON(http.StatusBadRequest, ErrorResponse{Error: aerr.Code, Message: aerr.Description})
		}
		slog.ErrorContext(c.Request().Context(), "oauth authorize info failed",
			"client_id", logsafe.String(params.ClientID), "error", logsafe.Error(err))
		return oauthServerError(c, "Failed to load the authorization request")
	}

	host := ""
	if u, perr := url.Parse(req.RedirectURI); perr == nil {
		host = u.Host
	}
	access := []string{oauthAccessRead}
	if services.HasWriteScope(req.Scopes) {
		access = append(access, oauthAccessWrite)
	}

	return c.JSON(http.StatusOK, OAuthAuthorizeInfoResponse{
		ClientName:      oauthClientDisplayName(c, req.ClientName),
		RedirectURIHost: host,
		Scopes:          req.Scopes,
		Access:          access,
		AccountID:       user.ID.String(),
		AccountEmail:    user.Email,
	})
}

// Decision records the user's consent. Deny sends the client access_denied;
// approve issues a code for the chosen access, which may not exceed what the
// client requested. During impersonation no consent is possible (403).
// POST /api/v1/oauth/authorize/decision
func (h *OAuthGrantsHandler) Decision(c *echo.Context) error {
	user, ok := c.Get("current_user").(*models.User)
	if !ok || user == nil {
		return oauthUnauthorized(c)
	}
	if oauthIsImpersonating(c) {
		slog.WarnContext(c.Request().Context(), "oauth consent refused during impersonation", "user_id", user.ID)
		return c.JSON(http.StatusForbidden, ErrorResponse{
			Error:   "forbidden",
			Message: "Access cannot be granted while impersonating a user",
		})
	}
	if h.needsLogin(c, user) {
		return oauthLoginRequired(c)
	}

	body, err := decodeOAuthDecision(c.Request().Body)
	if err != nil {
		return c.JSON(http.StatusBadRequest, ErrorResponse{Error: "invalid_request", Message: "Invalid request body"})
	}
	// The session cookie decides who grants; the page must have shown this
	// same account, or the user would grant access to an account they did
	// not see. The SPA reloads and asks again.
	if body.AccountID != user.ID.String() {
		slog.InfoContext(c.Request().Context(), "oauth consent refused after account switch", "user_id", user.ID)
		return c.JSON(http.StatusConflict, ErrorResponse{
			Error:   "account_changed",
			Message: "The signed-in account changed; review the request again",
		})
	}
	params := services.AuthorizeParams{
		ResponseType:        body.ResponseType,
		ClientID:            body.ClientID,
		RedirectURI:         body.RedirectURI,
		Scope:               body.Scope,
		State:               body.State,
		CodeChallenge:       body.CodeChallenge,
		CodeChallengeMethod: body.CodeChallengeMethod,
	}

	ctx := c.Request().Context()
	// Validate before answering even a denial: only a verified redirect_uri
	// may be handed to the browser.
	req, err := h.oauthService.ValidateAuthorize(ctx, params)
	if err != nil {
		return h.decisionError(c, params, err)
	}

	if !body.Approve {
		slog.InfoContext(ctx, "oauth consent denied", "user_id", user.ID, "client_id", req.ClientID)
		return oauthRedirectTo(c, req.RedirectURI, map[string]string{
			"error":             services.OAuthErrAccessDenied,
			"error_description": "The user denied access",
			"state":             req.State,
		})
	}

	var scope string
	switch body.Access {
	case oauthAccessRead:
		scope = strings.Join(services.ReadScopes(req.Scopes), " ")
	case oauthAccessWrite:
		if !services.HasWriteScope(req.Scopes) {
			return c.JSON(http.StatusBadRequest, ErrorResponse{
				Error:   services.OAuthErrInvalidScope,
				Message: "The client did not request write access",
			})
		}
		scope = strings.Join(req.Scopes, " ")
	default:
		return c.JSON(http.StatusBadRequest, ErrorResponse{Error: "invalid_access", Message: "access must be read or write"})
	}

	code, err := h.oauthService.IssueCode(ctx, user.ID, params, scope)
	if err != nil {
		return h.decisionError(c, params, err)
	}
	slog.InfoContext(ctx, "oauth consent granted", "user_id", user.ID, "client_id", req.ClientID, "scope", scope)
	return oauthRedirectTo(c, req.RedirectURI, map[string]string{"code": code, "state": req.State})
}

// oauthDecisionKeys are the JSON keys of OAuthDecisionRequest.
var oauthDecisionKeys = []string{
	"response_type", "client_id", "redirect_uri", "scope", "state", "code_challenge", "code_challenge_method",
	"approve", "access", "account_id",
}

// decodeOAuthDecision accepts exactly the known keys. encoding/json matches
// field names case-insensitively, so a "Client_ID" beside "client_id" would
// otherwise replace the client the user was shown.
func decodeOAuthDecision(r io.Reader) (OAuthDecisionRequest, error) {
	var body OAuthDecisionRequest
	raw, err := io.ReadAll(r)
	if err != nil {
		return body, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return body, err
	}
	for key := range fields {
		if !slices.Contains(oauthDecisionKeys, key) {
			return body, errors.New("unknown field")
		}
	}
	err = json.Unmarshal(raw, &body)
	return body, err
}

// decisionError answers a failed validation or code issue: redirect-safe
// errors go back to the client, the others stay with the user.
func (h *OAuthGrantsHandler) decisionError(c *echo.Context, params services.AuthorizeParams, err error) error {
	var aerr *services.AuthorizeError
	if !errors.As(err, &aerr) {
		slog.ErrorContext(c.Request().Context(), "oauth consent decision failed",
			"client_id", logsafe.String(params.ClientID), "error", logsafe.Error(err))
		return oauthServerError(c, "Failed to process the authorization")
	}
	if !aerr.RedirectSafe {
		return c.JSON(http.StatusBadRequest, ErrorResponse{Error: aerr.Code, Message: aerr.Description})
	}
	return oauthRedirectTo(c, params.RedirectURI, map[string]string{
		"error":             aerr.Code,
		"error_description": aerr.Description,
		"state":             params.State,
	})
}

// ListGrants lists the user's connected OAuth clients.
// GET /api/v1/oauth/grants
func (h *OAuthGrantsHandler) ListGrants(c *echo.Context) error {
	user, ok := c.Get("current_user").(*models.User)
	if !ok || user == nil {
		return oauthUnauthorized(c)
	}

	grants, err := h.oauthService.ListGrants(c.Request().Context(), user.ID)
	if err != nil {
		slog.ErrorContext(c.Request().Context(), "failed to list oauth grants", "user_id", user.ID, "error", logsafe.Error(err))
		return oauthServerError(c, "Failed to load connected clients")
	}

	out := make([]OAuthGrantResponse, 0, len(grants))
	for _, g := range grants {
		access := oauthAccessRead
		scopes := strings.Fields(g.Scope)
		if services.HasWriteScope(scopes) {
			access = oauthAccessWrite
		}
		out = append(out, OAuthGrantResponse{
			ID:         g.ID.String(),
			ClientName: oauthClientDisplayName(c, g.ClientName),
			Access:     access,
			Scopes:     scopes,
			CreatedAt:  g.CreatedAt,
			LastUsedAt: g.LastUsedAt,
		})
	}
	return c.JSON(http.StatusOK, map[string]any{"grants": out})
}

// RevokeGrant disconnects one of the user's OAuth clients.
// DELETE /api/v1/oauth/grants/:id
func (h *OAuthGrantsHandler) RevokeGrant(c *echo.Context) error {
	user, ok := c.Get("current_user").(*models.User)
	if !ok || user == nil {
		return oauthUnauthorized(c)
	}
	grantID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, ErrorResponse{Error: "invalid_id", Message: "Invalid grant ID"})
	}

	err = h.oauthService.RevokeGrant(c.Request().Context(), user.ID, grantID)
	if errors.Is(err, services.ErrOAuthGrantNotFound) {
		return c.JSON(http.StatusNotFound, ErrorResponse{Error: "not_found", Message: "Connected client not found"})
	}
	if err != nil {
		slog.ErrorContext(c.Request().Context(), "failed to revoke oauth grant",
			"user_id", user.ID, "grant_id", grantID, "error", logsafe.Error(err))
		return oauthServerError(c, "Failed to disconnect the client")
	}
	slog.InfoContext(c.Request().Context(), "oauth grant revoked", "user_id", user.ID, "grant_id", grantID)
	return c.JSON(http.StatusOK, MessageResponse{Message: "Client disconnected"})
}

// oauthIsImpersonating reports an admin impersonation, from the flag the session
// middleware sets or from the session itself.
func oauthIsImpersonating(c *echo.Context) bool {
	if v, ok := c.Get("is_impersonating").(bool); ok && v {
		return true
	}
	sess, err := middleware.GetSession(c)
	if err != nil || sess == nil {
		return false
	}
	return middleware.GetSessionImpersonatedBy(sess) != "" || middleware.GetSessionOriginalUserID(sess) != ""
}

// oauthClientDisplayName falls back to a localized generic name for clients
// registered without client_name.
func oauthClientDisplayName(c *echo.Context, name string) string {
	if name != "" {
		return name
	}
	return i18n.T(c.Request().Context(), unnamedClientKey)
}

// oauthRedirectTo answers with the client's redirect_uri plus the response parameters.
func oauthRedirectTo(c *echo.Context, redirectURI string, params map[string]string) error {
	target, err := services.AuthorizeResponseURL(redirectURI, params)
	if err != nil {
		return c.JSON(http.StatusBadRequest, ErrorResponse{Error: "invalid_request", Message: "redirect_uri is malformed"})
	}
	return c.JSON(http.StatusOK, OAuthRedirectResponse{RedirectTo: target})
}

func oauthUnauthorized(c *echo.Context) error {
	return c.JSON(http.StatusUnauthorized, ErrorResponse{Error: "unauthorized", Message: "Not authenticated"})
}

// needsLogin reports whether user must sign in through the OIDC provider again
// before consenting (see RequireFreshOAuthLogin).
func (h *OAuthGrantsHandler) needsLogin(c *echo.Context, user *models.User) bool {
	return h.requireFreshLogin &&
		middleware.ConsentNeedsOAuthLogin(c, user, time.Now(), services.OAuthConsentMaxLoginAge)
}

func oauthLoginRequired(c *echo.Context) error {
	return c.JSON(http.StatusUnauthorized, ErrorResponse{
		Error:   "login_required",
		Message: "Sign in again to grant access",
	})
}

func oauthServerError(c *echo.Context, message string) error {
	return c.JSON(http.StatusInternalServerError, ErrorResponse{Error: "server_error", Message: message})
}

// revokeOAuthGrants revokes the user's OAuth grants after a password change or
// reset. A failure does not fail the request: token verification rejects grants
// authorized before PasswordChangedAt anyway. oauthService is nil without MCP.
func revokeOAuthGrants(ctx context.Context, oauthService services.OAuthServiceInterface, userID uuid.UUID) {
	if oauthService == nil {
		return
	}
	if err := oauthService.RevokeAllForUser(ctx, userID); err != nil {
		slog.WarnContext(ctx, "failed to revoke oauth grants after password change or reset",
			"user_id", userID, "error", logsafe.Error(err))
	}
}
