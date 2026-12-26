// Package handlers contains HTTP request handlers for the savvy system.
package handlers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"savvy/internal/config"
	"savvy/internal/middleware"
	"savvy/internal/models"
	"savvy/internal/oauth"
	"savvy/internal/services"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
	"golang.org/x/crypto/bcrypt"
)

// errRedirected is returned by helper functions after sending an HTTP redirect.
// Callers must check for this error to avoid continuing with nil values.
var errRedirected = errors.New("already redirected")

// OAuthHandler handles OAuth authentication operations.
// All OAuth state is held in struct fields (no package-level globals).
type OAuthHandler struct {
	userService    services.UserServiceInterface
	totpService    services.TOTPServiceInterface
	upstreamTokens upstreamTokenStore
	provider       *oauth.Provider
	cfg            *config.Config
}

// upstreamTokenStore keeps the provider's refresh token of a login; implemented
// by *services.UpstreamCheck.
type upstreamTokenStore interface {
	StoreLoginToken(ctx context.Context, userID uuid.UUID, refreshToken string) error
}

// oauthIdentity is what the verified ID token asserts about the caller.
type oauthIdentity struct {
	issuer        string
	subject       string
	email         string
	firstName     string
	lastName      string
	groups        []string
	emailVerified bool
}

// NewOAuthHandler creates a new OAuth handler with injected dependencies.
func NewOAuthHandler(userService services.UserServiceInterface, provider *oauth.Provider, cfg *config.Config) *OAuthHandler {
	return &OAuthHandler{
		userService: userService,
		provider:    provider,
		cfg:         cfg,
	}
}

// SetUpstreamTokens sets where the provider's refresh token of a login is kept
// (optional, only with the MCP endpoint on).
func (h *OAuthHandler) SetUpstreamTokens(store upstreamTokenStore) {
	h.upstreamTokens = store
}

// SetTOTPService sets the TOTP service (optional, only when TOTP is available).
// With it set, a local account that has TOTP enabled is not linked to OAuth.
func (h *OAuthHandler) SetTOTPService(totpService services.TOTPServiceInterface) {
	h.totpService = totpService
}

const (
	roleUser  = "user"
	roleAdmin = "admin"
)

// Login redirects to OAuth provider login page.
// GET /auth/oauth/login
func (h *OAuthHandler) Login(c *echo.Context) error {
	if h.provider == nil {
		return c.Redirect(http.StatusSeeOther, "/login?error=oauth_not_configured")
	}

	state, err := generateRandomString(32)
	if err != nil {
		slog.Error("Failed to generate state", "error", err)
		return c.Redirect(http.StatusSeeOther, "/login?error=state_generation_failed")
	}

	sess, err := middleware.GetSession(c)
	if err != nil {
		slog.Error("Failed to get session for OAuth login", "error", err)
		return c.Redirect(http.StatusSeeOther, "/login?error=session_error")
	}
	// Clear previous session data to prevent stale OAuth state from previous attempts
	// while preserving internal PGStore metadata needed for session persistence
	middleware.ClearSessionUserValues(sess)
	sess.Values[middleware.SessionKeyOAuthState] = state
	if next := c.QueryParam("next"); middleware.IsSafeNext(next) {
		sess.Values[middleware.SessionKeyOAuthNext] = next
	}
	if err := middleware.SaveSession(c, sess); err != nil {
		slog.Error("Failed to save OAuth session state", "error", err)
		return c.Redirect(http.StatusSeeOther, "/login?error=session_error")
	}

	url := h.provider.Config.AuthCodeURL(state)
	return c.Redirect(http.StatusSeeOther, url)
}

// Callback handles the OAuth callback from the provider.
// GET /auth/oauth/callback
func (h *OAuthHandler) Callback(c *echo.Context) error {
	if h.provider == nil {
		return c.Redirect(http.StatusSeeOther, "/login?error=oauth_not_configured")
	}

	// Validate OAuth state
	code, next, err := h.validateOAuthState(c)
	if err != nil {
		return err // Already redirected in helper
	}

	// Exchange code for token and get user info
	userInfo, refreshToken, err := h.exchangeCodeForToken(c, code)
	if err != nil {
		return err // Already redirected in helper
	}

	// Extract and validate user info
	email, firstName, lastName, err := h.extractUserInfo(c, userInfo)
	if err != nil {
		return err // Already redirected in helper
	}

	// Create or update user
	user, err := h.createOrUpdateUser(c, oauthIdentity{
		issuer:        userInfo.Issuer,
		subject:       userInfo.Subject,
		email:         email,
		firstName:     firstName,
		lastName:      lastName,
		groups:        userInfo.Groups,
		emailVerified: userInfo.EmailVerified,
	})
	if err != nil {
		return err // Already redirected in helper
	}

	h.storeUpstreamToken(c, user, refreshToken)

	// Save user session
	if err := h.saveUserSession(c, user); err != nil {
		return err // Already redirected in helper
	}

	slog.Info("OAuth login successful", "email", maskEmail(user.Email))

	// Redirect to frontend
	return h.redirectToFrontend(c, next)
}

// validateOAuthState validates the OAuth state parameter and returns the
// authorization code and the stored post-login path. Both are consumed here: the
// login regenerates the session.
func (h *OAuthHandler) validateOAuthState(c *echo.Context) (code, next string, err error) {
	sess, _ := middleware.GetSession(c)
	savedState := middleware.GetSessionOAuthState(sess)
	if savedState == "" {
		slog.Warn("OAuth authentication failed: state not found in session")
		_ = c.Redirect(http.StatusSeeOther, "/login?error=authentication_failed")
		return "", "", errRedirected
	}

	state := c.QueryParam("state")
	if state != savedState {
		slog.Warn("OAuth authentication failed: state mismatch")
		_ = c.Redirect(http.StatusSeeOther, "/login?error=authentication_failed")
		return "", "", errRedirected
	}

	next = middleware.GetSessionOAuthNext(sess)
	delete(sess.Values, middleware.SessionKeyOAuthState)
	delete(sess.Values, middleware.SessionKeyOAuthNext)
	// Persist state deletion immediately to prevent replay attacks
	if err := middleware.SaveSession(c, sess); err != nil {
		slog.Warn("Failed to save session after state deletion", "error", err)
	}

	code = c.QueryParam("code")
	if code == "" {
		slog.Warn("OAuth callback missing code")
		_ = c.Redirect(http.StatusSeeOther, "/login?error=missing_code")
		return "", "", errRedirected
	}

	return code, next, nil
}

// exchangeCodeForToken exchanges the authorization code for tokens and returns
// the user info and the provider's refresh token ("" if it issued none).
func (h *OAuthHandler) exchangeCodeForToken(c *echo.Context, code string) (*oauth.UserInfo, string, error) {
	// Use request context for proper timeout and trace propagation
	ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
	defer cancel()

	oauth2Token, err := h.provider.Config.Exchange(ctx, code)
	if err != nil {
		slog.Error("Failed to exchange code", "error", err)
		_ = c.Redirect(http.StatusSeeOther, "/login?error=token_exchange_failed")
		return nil, "", errRedirected
	}

	rawIDToken, ok := oauth2Token.Extra("id_token").(string)
	if !ok {
		slog.Error("OAuth authentication failed: no id_token in response")
		_ = c.Redirect(http.StatusSeeOther, "/login?error=authentication_failed")
		return nil, "", errRedirected
	}

	idToken, err := h.provider.Verifier.Verify(ctx, rawIDToken)
	if err != nil {
		slog.Error("OAuth authentication failed: ID token verification failed", "error", err)
		_ = c.Redirect(http.StatusSeeOther, "/login?error=authentication_failed")
		return nil, "", errRedirected
	}

	var userInfo oauth.UserInfo
	if err := idToken.Claims(&userInfo); err != nil {
		slog.Error("OAuth authentication failed: claims parsing failed", "error", err)
		_ = c.Redirect(http.StatusSeeOther, "/login?error=authentication_failed")
		return nil, "", errRedirected
	}

	slog.Info("OAuth claims received", "email", maskEmail(userInfo.Email), "groups_count", len(userInfo.Groups))

	refreshToken := oauth.OfflineRefreshToken(oauth2Token)
	if refreshToken == "" && oauth2Token.RefreshToken != "" {
		slog.Warn("OIDC provider did not grant offline_access; its refresh token is not kept")
	}
	return &userInfo, refreshToken, nil
}

// maskEmail masks an email address for logging (e.g., "te***@example.com")
func maskEmail(email string) string {
	parts := strings.SplitN(email, "@", 2)
	if len(parts) != 2 {
		return "***"
	}
	local := parts[0]
	if len(local) <= 2 {
		return local + "***@" + parts[1]
	}
	return local[:2] + "***@" + parts[1]
}

// extractUserInfo extracts and validates user information from OAuth claims
func (h *OAuthHandler) extractUserInfo(c *echo.Context, userInfo *oauth.UserInfo) (email, firstName, lastName string, err error) {
	email = strings.ToLower(strings.TrimSpace(userInfo.Email))
	if email == "" {
		slog.Error("Email not found in OAuth claims")
		_ = c.Redirect(http.StatusSeeOther, "/login?error=no_email")
		return "", "", "", errRedirected
	}

	firstName = userInfo.FirstName
	lastName = userInfo.LastName
	if lastName == "" && firstName != "" && strings.Contains(firstName, " ") {
		nameParts := strings.SplitN(firstName, " ", 2)
		firstName = nameParts[0]
		lastName = nameParts[1]
		slog.Debug("Split name from OAuth claims", "first_name", firstName, "last_name", lastName)
	}

	return email, firstName, lastName, nil
}

// isAdminEmail reports whether email is listed in OAUTH_ADMIN_EMAILS.
func (h *OAuthHandler) isAdminEmail(email string) bool {
	if h.cfg == nil {
		return false
	}
	normalizedEmail := strings.ToLower(strings.TrimSpace(email))
	for _, adminEmail := range h.cfg.OAuthAdminEmails {
		if strings.ToLower(strings.TrimSpace(adminEmail)) == normalizedEmail {
			return true
		}
	}
	return false
}

// shouldBeAdmin checks if a user should have admin privileges based on email or group membership.
// The email list only counts when the provider vouches for the address: an
// unverified email claim is user-controlled at many providers, so matching it
// against OAUTH_ADMIN_EMAILS would let anyone claim an admin address.
func (h *OAuthHandler) shouldBeAdmin(email string, groups []string, emailVerified bool) bool {
	if h.cfg == nil {
		return false
	}

	if emailVerified && h.isAdminEmail(email) {
		return true
	}

	if h.cfg.OAuthAdminGroup != "" {
		normalizedConfigGroup := strings.ToLower(strings.TrimSpace(h.cfg.OAuthAdminGroup))
		slog.Debug("OAuth admin group check",
			"config_group", normalizedConfigGroup,
			"user_groups_count", len(groups))

		for i, group := range groups {
			normalizedGroup := strings.ToLower(strings.TrimSpace(group))
			slog.Debug("OAuth admin group matching",
				"group_index", i,
				"group", normalizedGroup,
				"config_group", normalizedConfigGroup)

			// Exact case-insensitive match only (no automatic normalization)
			if normalizedGroup == normalizedConfigGroup {
				slog.Info("OAuth admin access granted via group match",
					"email", email,
					"group", normalizedGroup)
				return true
			}
		}
		slog.Debug("OAuth admin group check completed - no match found",
			"email", email,
			"groups_checked", len(groups))
	}

	return false
}

// createOrUpdateUser resolves the account for a verified ID token.
// The issuer + subject pair is the only stable identifier (OpenID Connect Core
// 5.7): the email claim can change or be reassigned at the provider, so it is
// used only to find an account that has no subject bound yet.
func (h *OAuthHandler) createOrUpdateUser(c *echo.Context, id oauthIdentity) (*models.User, error) {
	ctx := c.Request().Context()

	if strings.TrimSpace(id.subject) == "" || strings.TrimSpace(id.issuer) == "" {
		slog.Error("OAuth authentication failed: sub or iss claim missing")
		_ = c.Redirect(http.StatusSeeOther, "/login?error=authentication_failed")
		return nil, errRedirected
	}

	user, err := h.userService.GetUserByOAuthSubject(ctx, id.issuer, id.subject)
	if err == nil {
		return h.updateExistingOAuthUser(c, user, id)
	}
	if !errors.Is(err, services.ErrUserNotFound) {
		slog.Error("OAuth authentication failed: subject lookup failed", "error", err)
		_ = c.Redirect(http.StatusSeeOther, "/login?error=authentication_failed")
		return nil, errRedirected
	}

	user, err = h.userService.GetUserByEmail(ctx, id.email)
	if errors.Is(err, services.ErrUserNotFound) {
		return h.createNewOAuthUser(c, id)
	}
	if err != nil {
		slog.Error("OAuth authentication failed: email lookup failed", "error", err)
		_ = c.Redirect(http.StatusSeeOther, "/login?error=authentication_failed")
		return nil, errRedirected
	}

	// The account already belongs to another identity. Whoever presents this
	// email now is someone else at the provider; never rebind.
	if user.OAuthSubject != nil {
		// A changed issuer string (host migration, trailing slash, renamed
		// provider application) lands here for every user. It is not rebound
		// automatically: another issuer may give the same subject to someone else.
		if user.OAuthIssuer != nil && *user.OAuthIssuer != id.issuer {
			slog.Error("OAuth login rejected: account is bound to a different issuer. "+
				"If the provider's issuer URL changed, either restore the previous OAUTH_ISSUER, "+
				"or set oauth_subject and oauth_issuer to NULL for the users bound to the stored issuer "+
				"so that they are bound again on their next login",
				"stored_issuer", *user.OAuthIssuer,
				"presented_issuer", id.issuer,
				"email", maskEmail(id.email))
		}
		slog.Warn("OAuth login rejected: email belongs to an account bound to another subject", "email", maskEmail(id.email))
		_ = c.Redirect(http.StatusSeeOther, "/login?error=account_conflict")
		return nil, errRedirected
	}

	// An unverified (or absent) email_verified claim proves nothing about who
	// controls the address, so it must not take over an account that was not
	// created through OAuth. Accounts created through OAuth before subjects
	// were stored are bound here on their next login whatever the claim says:
	// they were matched by email all along.
	if !id.emailVerified && user.AuthProvider != "oauth" {
		slog.Warn("OAuth login rejected: unverified email matches an existing local account", "email", maskEmail(id.email))
		_ = c.Redirect(http.StatusSeeOther, "/login?error=email_not_verified")
		return nil, errRedirected
	}

	// The OAuth login does not ask for savvy's TOTP code, so linking an account
	// that has TOTP enabled would skip its second factor. The user turns 2FA off
	// after a password login first.
	if h.totpService != nil {
		totpEnabled, totpErr := h.totpService.IsEnabled(ctx, user.ID)
		if totpErr != nil {
			// Fail closed: without the status the link could skip the second factor.
			slog.Error("OAuth authentication failed: 2FA status lookup failed", "user_id", user.ID, "error", totpErr)
			_ = c.Redirect(http.StatusSeeOther, "/login?error=authentication_failed")
			return nil, errRedirected
		}
		if totpEnabled {
			slog.Warn("OAuth login rejected: account has 2FA enabled and is not linked to OAuth", "email", maskEmail(id.email))
			_ = c.Redirect(http.StatusSeeOther, "/login?error=totp_enabled")
			return nil, errRedirected
		}
	}

	return h.updateExistingOAuthUser(c, user, id)
}

// createNewOAuthUser creates a new user from OAuth login
func (h *OAuthHandler) createNewOAuthUser(c *echo.Context, id oauthIdentity) (*models.User, error) {
	email, groups := id.email, id.groups
	slog.Info("Creating new user from OAuth", "email", maskEmail(email))

	randomPassword, err := generateRandomString(32)
	if err != nil {
		slog.Error("Failed to generate random password", "error", err)
		_ = c.Redirect(http.StatusSeeOther, "/login?error=user_creation_failed")
		return nil, errRedirected
	}

	// Hash password with cost 12 for enhanced security
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(randomPassword), 12)
	if err != nil {
		slog.Error("Failed to hash password", "error", err)
		_ = c.Redirect(http.StatusSeeOther, "/login?error=user_creation_failed")
		return nil, errRedirected
	}

	isAdmin := h.shouldBeAdmin(email, groups, id.emailVerified)
	role := roleUser
	if isAdmin {
		role = roleAdmin
	}

	newUser := models.User{
		Email:        email,
		PasswordHash: string(hashedPassword),
		FirstName:    id.firstName,
		LastName:     id.lastName,
		Role:         role,
		AuthProvider: "oauth",
		OAuthSubject: &id.subject,
		OAuthIssuer:  &id.issuer,
	}

	if err := h.userService.CreateUser(c.Request().Context(), &newUser); err != nil {
		slog.Error("Failed to create user", "error", err)
		_ = c.Redirect(http.StatusSeeOther, "/login?error=user_creation_failed")
		return nil, errRedirected
	}

	if isAdmin {
		slog.Info("Created admin user from OAuth", "email", maskEmail(email), "groups_count", len(groups))
	}

	return &newUser, nil
}

// updateExistingOAuthUser updates an existing user with OAuth data.
// The caller has already decided that the identity may use this account; if it
// has no subject yet, the identity is bound to it here.
func (h *OAuthHandler) updateExistingOAuthUser(c *echo.Context, user *models.User, id oauthIdentity) (*models.User, error) {
	firstName, lastName, groups := id.firstName, id.lastName, id.groups
	slog.Info("OAuth login for existing user", "email", maskEmail(user.Email))
	slog.Debug("Checking admin status", "groups_count", len(groups))

	// The subject decides who this is, so a changed email claim is followed
	// only when the provider vouches for it and no other account holds it.
	emailChanged := false
	if !strings.EqualFold(user.Email, id.email) && id.emailVerified {
		_, lookupErr := h.userService.GetUserByEmail(c.Request().Context(), id.email)
		switch {
		case errors.Is(lookupErr, services.ErrUserNotFound):
			slog.Info("Updating email from OAuth claims", "old_email", maskEmail(user.Email), "new_email", maskEmail(id.email))
			user.Email = id.email
			emailChanged = true
		case lookupErr == nil:
			slog.Warn("OAuth email claim not applied: address belongs to another account", "email", maskEmail(id.email))
		default:
			slog.Error("OAuth email claim not applied: lookup failed", "error", lookupErr)
		}
	}

	// email_verified speaks about the claimed address, not about a stored one
	// that differs from it.
	emailVerified := id.emailVerified && strings.EqualFold(user.Email, id.email)

	isAdmin := h.shouldBeAdmin(user.Email, groups, emailVerified)
	// Without a verified claim the email list is not evaluated at all: it must
	// not grant admin, and it must not revoke it either (Entra ID never sends
	// email_verified, Authentik sends false by default). The role is kept only
	// while the stored email is still listed, so removing an address from
	// OAUTH_ADMIN_EMAILS demotes the user on the next login.
	//
	// Only an account whose subject was bound before this login qualifies. The
	// login that first binds a subject by an unverified email match proves no
	// ownership of the address and must not carry the admin role over.
	if !isAdmin && !emailVerified && user.Role == roleAdmin && h.isAdminEmail(user.Email) {
		if user.OAuthSubject != nil {
			isAdmin = true
		} else {
			slog.Warn("Admin role not kept: account is bound for the first time and the provider did not verify the email. "+
				"Use OAUTH_ADMIN_GROUP or make the provider send email_verified=true",
				"email", maskEmail(user.Email))
		}
	}
	slog.Debug("Admin check result", "is_admin", isAdmin)

	expectedRole := roleUser
	if isAdmin {
		expectedRole = roleAdmin
		slog.Debug("Setting expected role", "role", "admin")
	} else {
		slog.Debug("Setting expected role", "role", "user", "current_role", user.Role)
	}

	updated := emailChanged
	if user.OAuthSubject == nil {
		user.OAuthSubject = &id.subject
		user.OAuthIssuer = &id.issuer
		updated = true
		slog.Info("Bound OAuth subject to existing account", "email", maskEmail(user.Email))
	}
	if firstName != "" && user.FirstName != firstName {
		user.FirstName = firstName
		updated = true
	}
	if lastName != "" && user.LastName != lastName {
		user.LastName = lastName
		updated = true
	}
	if user.Role != expectedRole {
		user.Role = expectedRole
		updated = true
		slog.Info("Updated admin status", "email", maskEmail(user.Email), "is_admin", isAdmin, "groups_count", len(groups))
	}
	if user.AuthProvider != "oauth" {
		user.AuthProvider = "oauth"
		updated = true
	}

	if updated {
		// Column-scoped write: a full-row save would put back the lockout and
		// password columns as read at the start of the callback.
		if err := h.userService.UpdateOAuthProfile(c.Request().Context(), user); err != nil {
			// Fail closed: the update may carry the subject binding, a role
			// change or a new email, and none of them may be skipped silently.
			slog.Error("Failed to update user profile", "error", err)
			_ = c.Redirect(http.StatusSeeOther, "/login?error=authentication_failed")
			return nil, errRedirected
		}
	}

	return user, nil
}

// storeUpstreamToken keeps the provider's refresh token, with which the MCP
// token endpoint later checks that the user is still active. A failure only
// costs the user's agents their access at the next check, so the login goes on.
func (h *OAuthHandler) storeUpstreamToken(c *echo.Context, user *models.User, refreshToken string) {
	if h.upstreamTokens == nil {
		return
	}
	ctx := c.Request().Context()
	if err := h.upstreamTokens.StoreLoginToken(ctx, user.ID, refreshToken); err != nil {
		slog.ErrorContext(ctx, "Failed to store upstream refresh token", "user_id", user.ID, "error", err)
	}
}

// saveUserSession regenerates the session and saves user information.
// There is no TOTP challenge here: TOTP is for accounts without an upstream
// provider, and the provider owns the second factor for OAuth logins. A local
// account with TOTP enabled is never linked (see createOrUpdateUser).
func (h *OAuthHandler) saveUserSession(c *echo.Context, user *models.User) error {
	// Create authenticated session (regenerates to prevent session fixation)
	newSess, err := middleware.CreateUserSession(c, user.ID.String())
	if err != nil {
		slog.Error("Failed to create user session", "error", err)
		_ = c.Redirect(http.StatusSeeOther, "/login?error=session_error")
		return errRedirected
	}

	// Mark this session as OAuth-originated
	newSess.Values[middleware.SessionKeyOAuthLogin] = true
	if err := middleware.SaveSession(c, newSess); err != nil {
		slog.Error("Failed to save OAuth session flag", "error", err)
		// Session already created by CreateUserSession, this is best-effort
	}

	return nil
}

// frontendURL prefixes a path with the configured frontend URL, if any.
func (h *OAuthHandler) frontendURL(path string) string {
	if h.cfg != nil && h.cfg.FrontendURL != "" {
		return strings.TrimSuffix(h.cfg.FrontendURL, "/") + path
	}
	return path
}

// redirectToFrontend redirects to the frontend after successful OAuth login,
// to the path the login started from if there is one.
func (h *OAuthHandler) redirectToFrontend(c *echo.Context, next string) error {
	if next == "" {
		next = "/"
	}
	return c.Redirect(http.StatusSeeOther, h.frontendURL(next))
}

// generateRandomString generates a cryptographically secure random string of the specified length.
// Uses hex encoding (2 chars per byte) for simplicity and full entropy preservation.
func generateRandomString(length int) (string, error) {
	// Hex encoding produces 2 characters per byte
	numBytes := (length + 1) / 2

	bytes := make([]byte, numBytes)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}

	// Encode to hex and truncate to exact length
	encoded := hex.EncodeToString(bytes)
	if len(encoded) > length {
		encoded = encoded[:length]
	}

	return encoded, nil
}
