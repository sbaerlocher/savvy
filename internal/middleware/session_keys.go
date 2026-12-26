// Package middleware contains Echo middleware for authentication, sessions, and observability.
package middleware

import (
	"fmt"
	"time"

	"github.com/gorilla/sessions"
	"github.com/labstack/echo/v5"

	"savvy/internal/models"
)

// Session key constants for user-facing session values.
// These replace magic strings scattered across handlers.
//
// Internal PGStore keys (__pgstore_*) are defined in pgstore.go
// and must never be used outside the middleware package.
const (
	// SessionKeyUserID stores the authenticated user's UUID (string).
	SessionKeyUserID = "user_id"

	// SessionKeySessionCreatedAt stores the session creation time (int64, Unix nanoseconds;
	// whole seconds in sessions stamped by older versions).
	// Used for stale session detection after password changes.
	SessionKeySessionCreatedAt = "session_created_at"

	// SessionKeyOAuthState stores the OAuth CSRF state parameter (string).
	SessionKeyOAuthState = "oauth_state"

	// SessionKeyOAuthNext stores the path to return to after the OAuth login (string).
	// Only values that passed IsSafeNext are stored.
	SessionKeyOAuthNext = "oauth_next"

	// SessionKeyOAuthLogin indicates this session was created via OAuth (bool).
	SessionKeyOAuthLogin = "oauth_login"

	// SessionKey2FAPendingUserID stores the user ID during 2FA challenge (string UUID).
	SessionKey2FAPendingUserID = "2fa_pending_user_id"

	// SessionKey2FAPendingCreatedAt stores when the 2FA challenge started (int64, Unix).
	SessionKey2FAPendingCreatedAt = "2fa_pending_created_at"

	// SessionKeyOriginalUserID stores the admin's real ID during impersonation (string UUID).
	SessionKeyOriginalUserID = "original_user_id"

	// SessionKeyImpersonatedBy stores who initiated the impersonation (string UUID).
	SessionKeyImpersonatedBy = "impersonated_by"

	// SessionKeyOriginalUserIsAdmin records that the original user is an admin (bool).
	// Set when creating an impersonation session to allow verification without a DB lookup.
	SessionKeyOriginalUserIsAdmin = "original_user_is_admin"

	// SessionKey2FAFailedAttempts counts failed 2FA challenge attempts for the pending session (int).
	// The pending session is destroyed after exceeding max2FAFailedAttempts.
	SessionKey2FAFailedAttempts = "2fa_failed_attempts"
)

// --- Typed Getters ---

// GetSessionUserID returns the user_id from the session, or empty string if not set.
func GetSessionUserID(session *sessions.Session) string {
	if s, ok := session.Values[SessionKeyUserID].(string); ok {
		return s
	}
	return ""
}

// GetSessionCreatedAt returns the raw session creation stamp, or 0 if not set.
// Use SessionCreatedTime to interpret it.
func GetSessionCreatedAt(session *sessions.Session) int64 {
	if ts, ok := session.Values[SessionKeySessionCreatedAt].(int64); ok {
		return ts
	}
	return 0
}

// legacySessionCreatedAtLimit separates the two encodings of the stamp: values
// below it are whole seconds (sessions stamped before nanosecond precision),
// values from it on are nanoseconds.
const legacySessionCreatedAtLimit = int64(1e12)

// StampSessionCreatedAt records t as the session creation time. Nanosecond
// precision lets the stale-session check compare exactly against
// users.password_changed_at.
func StampSessionCreatedAt(session *sessions.Session, t time.Time) {
	session.Values[SessionKeySessionCreatedAt] = t.UnixNano()
}

// FreshOAuthLogin reports whether the session was created by an OAuth login
// at most maxAge before now.
func FreshOAuthLogin(session *sessions.Session, now time.Time, maxAge time.Duration) bool {
	if oauthLogin, _ := session.Values[SessionKeyOAuthLogin].(bool); !oauthLogin {
		return false
	}
	created, ok := SessionCreatedTime(session)
	return ok && now.Sub(created) <= maxAge
}

// ConsentNeedsOAuthLogin reports whether user must sign in through the OIDC
// provider again before granting an MCP client access: an account bound to
// the provider consents only within maxAge of an OAuth login, so a still valid
// savvy session cannot renew the access of a user the provider has disabled.
// During impersonation it is false; the consent decision is refused there anyway.
func ConsentNeedsOAuthLogin(c *echo.Context, user *models.User, now time.Time, maxAge time.Duration) bool {
	if !user.ManagedByProvider() {
		return false
	}
	session, err := GetSession(c)
	if err != nil || session == nil {
		return true
	}
	if GetSessionOriginalUserID(session) != "" || GetSessionImpersonatedBy(session) != "" {
		return false
	}
	return !FreshOAuthLogin(session, now, maxAge)
}

// SessionCreatedTime returns the session creation time, or false if not set.
func SessionCreatedTime(session *sessions.Session) (time.Time, bool) {
	ts := GetSessionCreatedAt(session)
	switch {
	case ts == 0:
		return time.Time{}, false
	case ts < legacySessionCreatedAtLimit:
		return time.Unix(ts, 0), true
	default:
		return time.Unix(0, ts), true
	}
}

// GetSession2FAPendingUserID returns the 2FA pending user ID, or empty string if not set.
func GetSession2FAPendingUserID(session *sessions.Session) string {
	if s, ok := session.Values[SessionKey2FAPendingUserID].(string); ok {
		return s
	}
	return ""
}

// GetSession2FAPendingCreatedAt returns the 2FA pending creation Unix timestamp, or 0 if not set.
func GetSession2FAPendingCreatedAt(session *sessions.Session) int64 {
	if ts, ok := session.Values[SessionKey2FAPendingCreatedAt].(int64); ok {
		return ts
	}
	return 0
}

// GetSessionOAuthState returns the OAuth state string, or empty string if not set.
func GetSessionOAuthState(session *sessions.Session) string {
	if s, ok := session.Values[SessionKeyOAuthState].(string); ok {
		return s
	}
	return ""
}

// GetSessionOAuthNext returns the post-login path, or empty string if not set.
func GetSessionOAuthNext(session *sessions.Session) string {
	if s, ok := session.Values[SessionKeyOAuthNext].(string); ok {
		return s
	}
	return ""
}

// GetSessionOriginalUserID returns the original admin user ID during impersonation.
func GetSessionOriginalUserID(session *sessions.Session) string {
	if s, ok := session.Values[SessionKeyOriginalUserID].(string); ok {
		return s
	}
	return ""
}

// GetSessionImpersonatedBy returns who initiated the impersonation.
func GetSessionImpersonatedBy(session *sessions.Session) string {
	if s, ok := session.Values[SessionKeyImpersonatedBy].(string); ok {
		return s
	}
	return ""
}

// GetSessionOriginalUserIsAdmin returns whether the original (pre-impersonation) user is an admin.
func GetSessionOriginalUserIsAdmin(session *sessions.Session) bool {
	if b, ok := session.Values[SessionKeyOriginalUserIsAdmin].(bool); ok {
		return b
	}
	return false
}

// GetSession2FAFailedAttempts returns the number of failed 2FA challenge attempts.
func GetSession2FAFailedAttempts(session *sessions.Session) int {
	if n, ok := session.Values[SessionKey2FAFailedAttempts].(int); ok {
		return n
	}
	return 0
}

// --- Composite Helpers ---

// CreateUserSession regenerates the session (for session fixation prevention),
// sets user_id and session_created_at, and saves. This is the single place
// where an authenticated user session is established.
//
// Used after: successful login, successful registration, successful 2FA challenge,
// successful OAuth callback.
func CreateUserSession(c *echo.Context, userID string) (*sessions.Session, error) {
	newSession, err := RegenerateSession(c)
	if err != nil {
		return nil, fmt.Errorf("regenerate session: %w", err)
	}
	newSession.Values[SessionKeyUserID] = userID
	StampSessionCreatedAt(newSession, time.Now())
	if err := SaveSession(c, newSession); err != nil {
		return nil, fmt.Errorf("save session: %w", err)
	}
	return newSession, nil
}

// Create2FAPendingSession regenerates the session and sets the 2FA pending state.
// Used when login succeeds but 2FA verification is still required.
func Create2FAPendingSession(c *echo.Context, userID string) (*sessions.Session, error) {
	newSession, err := RegenerateSession(c)
	if err != nil {
		return nil, fmt.Errorf("regenerate session: %w", err)
	}
	newSession.Values[SessionKey2FAPendingUserID] = userID
	newSession.Values[SessionKey2FAPendingCreatedAt] = time.Now().Unix()
	if err := SaveSession(c, newSession); err != nil {
		return nil, fmt.Errorf("save session: %w", err)
	}
	return newSession, nil
}

// DestroySession safely invalidates the current session.
// It preserves PGStore internal metadata so the DB row can be properly deleted,
// then sets MaxAge = -1 to expire the cookie and trigger DB deletion.
//
// This replaces the unsafe pattern: session.Values = make(map[interface{}]interface{})
func DestroySession(c *echo.Context) error {
	session, err := GetSession(c)
	if err != nil {
		return nil // No session to destroy
	}
	ClearSessionUserValues(session)
	session.Options.MaxAge = -1
	return SaveSession(c, session)
}

// CreateImpersonationSession regenerates the session and sets up impersonation state.
// The target user becomes the active user, the admin's ID is preserved for restoration.
// adminIsAdmin must be true — callers must verify the original user is actually an admin before calling this.
func CreateImpersonationSession(c *echo.Context, targetUserID, adminUserID string, adminIsAdmin bool) (*sessions.Session, error) {
	newSession, err := RegenerateSession(c)
	if err != nil {
		return nil, fmt.Errorf("regenerate session: %w", err)
	}
	newSession.Values[SessionKeyUserID] = targetUserID
	newSession.Values[SessionKeyOriginalUserID] = adminUserID
	newSession.Values[SessionKeyImpersonatedBy] = adminUserID
	newSession.Values[SessionKeyOriginalUserIsAdmin] = adminIsAdmin
	// Without a creation time the stale-session check drops the session for
	// every user who ever changed their password.
	StampSessionCreatedAt(newSession, time.Now())
	if err := SaveSession(c, newSession); err != nil {
		return nil, fmt.Errorf("save session: %w", err)
	}
	return newSession, nil
}

// StopImpersonationSession regenerates the session and restores the admin's own session.
func StopImpersonationSession(c *echo.Context, adminUserID string) (*sessions.Session, error) {
	newSession, err := RegenerateSession(c)
	if err != nil {
		return nil, fmt.Errorf("regenerate session: %w", err)
	}
	newSession.Values[SessionKeyUserID] = adminUserID
	StampSessionCreatedAt(newSession, time.Now())
	if err := SaveSession(c, newSession); err != nil {
		return nil, fmt.Errorf("save session: %w", err)
	}
	return newSession, nil
}
