package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/sessions"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"savvy/internal/models"
)

// --- Typed Getter Tests ---

func TestGetSessionUserID_Present(t *testing.T) {
	session := sessions.NewSession(nil, "session")
	session.Values[SessionKeyUserID] = "abc-123"
	assert.Equal(t, "abc-123", GetSessionUserID(session))
}

func TestGetSessionUserID_Missing(t *testing.T) {
	session := sessions.NewSession(nil, "session")
	assert.Equal(t, "", GetSessionUserID(session))
}

func TestGetSessionUserID_WrongType(t *testing.T) {
	session := sessions.NewSession(nil, "session")
	session.Values[SessionKeyUserID] = 42
	assert.Equal(t, "", GetSessionUserID(session))
}

func TestGetSessionCreatedAt_Present(t *testing.T) {
	session := sessions.NewSession(nil, "session")
	session.Values[SessionKeySessionCreatedAt] = int64(1700000000)
	assert.Equal(t, int64(1700000000), GetSessionCreatedAt(session))
}

func TestGetSessionCreatedAt_Missing(t *testing.T) {
	session := sessions.NewSession(nil, "session")
	assert.Equal(t, int64(0), GetSessionCreatedAt(session))
}

func TestGetSession2FAPendingUserID_Present(t *testing.T) {
	session := sessions.NewSession(nil, "session")
	session.Values[SessionKey2FAPendingUserID] = "user-456"
	assert.Equal(t, "user-456", GetSession2FAPendingUserID(session))
}

func TestGetSession2FAPendingUserID_Missing(t *testing.T) {
	session := sessions.NewSession(nil, "session")
	assert.Equal(t, "", GetSession2FAPendingUserID(session))
}

func TestGetSession2FAPendingCreatedAt_Present(t *testing.T) {
	session := sessions.NewSession(nil, "session")
	session.Values[SessionKey2FAPendingCreatedAt] = int64(1700000000)
	assert.Equal(t, int64(1700000000), GetSession2FAPendingCreatedAt(session))
}

func TestGetSession2FAPendingCreatedAt_Missing(t *testing.T) {
	session := sessions.NewSession(nil, "session")
	assert.Equal(t, int64(0), GetSession2FAPendingCreatedAt(session))
}

func TestGetSessionOAuthState_Present(t *testing.T) {
	session := sessions.NewSession(nil, "session")
	session.Values[SessionKeyOAuthState] = "random-state-123"
	assert.Equal(t, "random-state-123", GetSessionOAuthState(session))
}

func TestGetSessionOAuthState_Missing(t *testing.T) {
	session := sessions.NewSession(nil, "session")
	assert.Equal(t, "", GetSessionOAuthState(session))
}

func TestGetSessionOriginalUserID_Present(t *testing.T) {
	session := sessions.NewSession(nil, "session")
	session.Values[SessionKeyOriginalUserID] = "admin-789"
	assert.Equal(t, "admin-789", GetSessionOriginalUserID(session))
}

func TestGetSessionOriginalUserID_Missing(t *testing.T) {
	session := sessions.NewSession(nil, "session")
	assert.Equal(t, "", GetSessionOriginalUserID(session))
}

func TestGetSessionImpersonatedBy_Present(t *testing.T) {
	session := sessions.NewSession(nil, "session")
	session.Values[SessionKeyImpersonatedBy] = "admin-789"
	assert.Equal(t, "admin-789", GetSessionImpersonatedBy(session))
}

func TestGetSessionImpersonatedBy_Missing(t *testing.T) {
	session := sessions.NewSession(nil, "session")
	assert.Equal(t, "", GetSessionImpersonatedBy(session))
}

// --- Composite Helper Tests ---

func TestCreateUserSession_SetsUserIDAndTimestamp(t *testing.T) {
	setupTestAuth()

	e := echo.New()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	before := time.Now()
	sess, err := CreateUserSession(c, "user-abc")
	after := time.Now()

	require.NoError(t, err)
	assert.Equal(t, "user-abc", GetSessionUserID(sess))

	createdAt, ok := SessionCreatedTime(sess)
	require.True(t, ok)
	assert.False(t, createdAt.Before(before))
	assert.False(t, createdAt.After(after))

	// Should not have 2FA or impersonation keys
	assert.Equal(t, "", GetSession2FAPendingUserID(sess))
	assert.Equal(t, "", GetSessionOriginalUserID(sess))
}

func TestCreate2FAPendingSession_SetsCorrectKeys(t *testing.T) {
	setupTestAuth()

	e := echo.New()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	before := currentUnix()
	sess, err := Create2FAPendingSession(c, "pending-user")
	after := currentUnix()

	require.NoError(t, err)
	assert.Equal(t, "pending-user", GetSession2FAPendingUserID(sess))

	ts := GetSession2FAPendingCreatedAt(sess)
	assert.GreaterOrEqual(t, ts, before)
	assert.LessOrEqual(t, ts, after)

	// Should NOT have user_id (not yet authenticated)
	assert.Equal(t, "", GetSessionUserID(sess))
}

func TestDestroySession_ClearsUserValues(t *testing.T) {
	setupTestAuth()

	e := echo.New()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	// Create a session with user data
	sess, err := GetSession(c)
	require.NoError(t, err)
	sess.Values[SessionKeyUserID] = "user-123"
	sess.Values[SessionKeySessionCreatedAt] = int64(1700000000)
	err = sess.Save(req, rec)
	require.NoError(t, err)

	// Destroy it
	err = DestroySession(c)
	require.NoError(t, err)

	// Verify session was marked for deletion
	sess2, err := GetSession(c)
	require.NoError(t, err)
	assert.Equal(t, -1, sess2.Options.MaxAge)
}

func TestDestroySession_NoExistingSession(t *testing.T) {
	setupTestAuth()

	e := echo.New()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	// Destroy with no prior session should not error
	err := DestroySession(c)
	assert.NoError(t, err)
}

func TestCreateImpersonationSession_SetsAllKeys(t *testing.T) {
	setupTestAuth()

	e := echo.New()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	sess, err := CreateImpersonationSession(c, "target-user", "admin-user", true)
	require.NoError(t, err)

	assert.Equal(t, "target-user", GetSessionUserID(sess))
	assert.Equal(t, "admin-user", GetSessionOriginalUserID(sess))
	assert.Equal(t, "admin-user", GetSessionImpersonatedBy(sess))
	// Needed by the stale-session check for users with PasswordChangedAt set
	assert.NotZero(t, GetSessionCreatedAt(sess))
}

func TestStopImpersonationSession_RestoresAdmin(t *testing.T) {
	setupTestAuth()

	e := echo.New()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	sess, err := StopImpersonationSession(c, "admin-user")
	require.NoError(t, err)

	assert.Equal(t, "admin-user", GetSessionUserID(sess))
	assert.Equal(t, "", GetSessionOriginalUserID(sess))
	assert.Equal(t, "", GetSessionImpersonatedBy(sess))
	assert.NotZero(t, GetSessionCreatedAt(sess))
}

// currentUnix returns the current Unix timestamp for time-window assertions.
func currentUnix() int64 {
	return time.Now().Unix()
}

func TestSessionCreatedTime_Encodings(t *testing.T) {
	sess := sessions.NewSession(nil, "session")

	_, ok := SessionCreatedTime(sess)
	assert.False(t, ok, "missing stamp")

	// Legacy sessions carry whole seconds
	sess.Values[SessionKeySessionCreatedAt] = int64(1700000000)
	got, ok := SessionCreatedTime(sess)
	require.True(t, ok)
	assert.True(t, got.Equal(time.Unix(1700000000, 0)))

	stamp := time.Unix(1700000000, 400_000_000)
	StampSessionCreatedAt(sess, stamp)
	got, ok = SessionCreatedTime(sess)
	require.True(t, ok)
	assert.True(t, got.Equal(stamp))
}

// --- FreshOAuthLogin / ConsentNeedsOAuthLogin ---

func oauthLoginSession(createdAt time.Time) *sessions.Session {
	session := sessions.NewSession(nil, "session")
	session.Values[SessionKeyOAuthLogin] = true
	StampSessionCreatedAt(session, createdAt)
	return session
}

func TestFreshOAuthLogin(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)

	assert.True(t, FreshOAuthLogin(oauthLoginSession(now.Add(-9*time.Minute)), now, 10*time.Minute))
	assert.False(t, FreshOAuthLogin(oauthLoginSession(now.Add(-11*time.Minute)), now, 10*time.Minute), "too old")

	local := sessions.NewSession(nil, "session")
	StampSessionCreatedAt(local, now)
	assert.False(t, FreshOAuthLogin(local, now, 10*time.Minute), "password login")

	unstamped := sessions.NewSession(nil, "session")
	unstamped.Values[SessionKeyOAuthLogin] = true
	assert.False(t, FreshOAuthLogin(unstamped, now, 10*time.Minute), "no creation time")
}

func TestConsentNeedsOAuthLogin(t *testing.T) {
	now := time.Now()
	subject := "sub"
	bound := &models.User{OAuthSubject: &subject}

	previous := Store
	store := sessions.NewCookieStore([]byte("test-secret-key-32chars-minimum"))
	Store = store
	t.Cleanup(func() { Store = previous })

	// ctxWith returns a request that carries values as its session cookie.
	ctxWith := func(values *sessions.Session) *echo.Context {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", http.NoBody)
		sess, err := store.New(req, "session")
		require.NoError(t, err)
		sess.Values = values.Values
		rec := httptest.NewRecorder()
		require.NoError(t, sess.Save(req, rec))
		for _, cookie := range rec.Result().Cookies() {
			req.AddCookie(cookie)
		}
		return echo.New().NewContext(req, httptest.NewRecorder())
	}

	assert.False(t, ConsentNeedsOAuthLogin(ctxWith(sessions.NewSession(nil, "s")), &models.User{}, now, time.Minute),
		"accounts without provider binding consent as before")
	assert.False(t, ConsentNeedsOAuthLogin(ctxWith(oauthLoginSession(now)), bound, now, time.Minute))
	assert.True(t, ConsentNeedsOAuthLogin(ctxWith(oauthLoginSession(now.Add(-time.Hour))), bound, now, time.Minute))
	assert.True(t, ConsentNeedsOAuthLogin(ctxWith(sessions.NewSession(nil, "s")), &models.User{AuthProvider: "oauth"}, now, time.Minute),
		"an OAuth account without subject binds at the OAuth login")

	impersonating := sessions.NewSession(nil, "s")
	impersonating.Values[SessionKeyOriginalUserID] = "admin"
	assert.False(t, ConsentNeedsOAuthLogin(ctxWith(impersonating), bound, now, time.Minute),
		"no re-login during impersonation, the decision is refused anyway")
}
