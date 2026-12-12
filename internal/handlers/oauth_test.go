package handlers

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/gorilla/sessions"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"savvy/internal/config"
	"savvy/internal/middleware"
	"savvy/internal/mocks"
	"savvy/internal/models"
	"savvy/internal/services"
)

const (
	testIssuer  = "https://auth.example.com/application/o/savvy/"
	testSubject = "subject-1"
)

func strPtr(s string) *string { return &s }

// testIdentity is an ID token for testSubject at testIssuer.
func testIdentity(email string, emailVerified bool) oauthIdentity {
	return oauthIdentity{issuer: testIssuer, subject: testSubject, email: email, emailVerified: emailVerified}
}

// stubTOTPService answers IsEnabled only; any other call panics on the nil
// embedded interface, which is what a test that reaches it should do.
type stubTOTPService struct {
	services.TOTPServiceInterface
	enabled bool
	err     error
}

func (s *stubTOTPService) IsEnabled(context.Context, uuid.UUID) (bool, error) {
	return s.enabled, s.err
}

func useCookieSessionStore(t *testing.T) {
	t.Helper()
	previous := middleware.Store
	store := sessions.NewCookieStore([]byte("test-secret-key-32chars-minimum"))
	store.Options = &sessions.Options{Path: "/", MaxAge: 86400, HttpOnly: true}
	middleware.Store = store
	t.Cleanup(func() { middleware.Store = previous })
}

// sessionFromResponse decodes the session cookie the handler set.
func sessionFromResponse(t *testing.T, rec *httptest.ResponseRecorder) *sessions.Session {
	t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", http.NoBody)
	for _, cookie := range rec.Result().Cookies() {
		if cookie.MaxAge >= 0 {
			req.AddCookie(cookie)
		}
	}
	sess, err := middleware.Store.Get(req, "session")
	require.NoError(t, err)
	return sess
}

func newOAuthCallbackContext() (*echo.Context, *httptest.ResponseRecorder) {
	e := echo.New()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/auth/oauth/callback", http.NoBody)
	rec := httptest.NewRecorder()
	return e.NewContext(req, rec), rec
}

// An ID token without a verified email proves nothing about who controls the
// address, so it must not log into an account that was created locally.
func TestOAuthCreateOrUpdateUser_UnverifiedEmailDoesNotLinkLocalAccount(t *testing.T) {
	userService := mocks.NewMockUserServiceInterface(t)
	local := &models.User{Email: "admin@example.com", Role: roleAdmin, AuthProvider: "local"}
	userService.EXPECT().GetUserByOAuthSubject(mock.Anything, testIssuer, testSubject).Return(nil, services.ErrUserNotFound)
	userService.EXPECT().GetUserByEmail(mock.Anything, "admin@example.com").Return(local, nil)
	// No UpdateOAuthProfile expectation: the mock fails the test if the account is touched.

	h := NewOAuthHandler(userService, nil, &config.Config{})
	c, rec := newOAuthCallbackContext()

	identity := testIdentity("admin@example.com", false)
	identity.firstName = "Mallory"
	user, err := h.createOrUpdateUser(c, identity)

	require.ErrorIs(t, err, errRedirected)
	assert.Nil(t, user)
	assert.Equal(t, http.StatusSeeOther, rec.Code)
	assert.Equal(t, "/login?error=email_not_verified", rec.Header().Get("Location"))
	assert.Equal(t, "local", local.AuthProvider)
	assert.Nil(t, local.OAuthSubject, "a refused login must not bind the subject")
}

func TestOAuthCreateOrUpdateUser_VerifiedEmailLinksLocalAccount(t *testing.T) {
	userService := mocks.NewMockUserServiceInterface(t)
	local := &models.User{Email: "user@example.com", Role: roleUser, AuthProvider: "local"}
	userService.EXPECT().GetUserByOAuthSubject(mock.Anything, testIssuer, testSubject).Return(nil, services.ErrUserNotFound)
	userService.EXPECT().GetUserByEmail(mock.Anything, "user@example.com").Return(local, nil)
	userService.EXPECT().UpdateOAuthProfile(mock.Anything, local).Return(nil)

	h := NewOAuthHandler(userService, nil, &config.Config{})
	c, _ := newOAuthCallbackContext()

	user, err := h.createOrUpdateUser(c, testIdentity("user@example.com", true))

	require.NoError(t, err)
	assert.Equal(t, "oauth", user.AuthProvider)
	require.NotNil(t, user.OAuthSubject)
	assert.Equal(t, testSubject, *user.OAuthSubject)
	assert.Equal(t, testIssuer, *user.OAuthIssuer)
}

// The OAuth login does not ask for savvy's TOTP code, so binding a local
// account that has TOTP enabled would skip its second factor. Refuse the link.
func TestOAuthCreateOrUpdateUser_LocalAccountWithTOTPIsNotLinked(t *testing.T) {
	userService := mocks.NewMockUserServiceInterface(t)
	local := &models.User{ID: uuid.New(), Email: "user@example.com", Role: roleUser, AuthProvider: "local"}
	userService.EXPECT().GetUserByOAuthSubject(mock.Anything, testIssuer, testSubject).Return(nil, services.ErrUserNotFound)
	userService.EXPECT().GetUserByEmail(mock.Anything, "user@example.com").Return(local, nil)
	// No UpdateOAuthProfile expectation: the mock fails the test if the account is touched.

	h := NewOAuthHandler(userService, nil, &config.Config{})
	h.SetTOTPService(&stubTOTPService{enabled: true})
	c, rec := newOAuthCallbackContext()

	user, err := h.createOrUpdateUser(c, testIdentity("user@example.com", true))

	require.ErrorIs(t, err, errRedirected)
	assert.Nil(t, user)
	assert.Equal(t, "/login?error=totp_enabled", rec.Header().Get("Location"))
	assert.Equal(t, "local", local.AuthProvider)
	assert.Nil(t, local.OAuthSubject, "a refused login must not bind the subject")
}

func TestOAuthCreateOrUpdateUser_TOTPStatusErrorDoesNotLink(t *testing.T) {
	userService := mocks.NewMockUserServiceInterface(t)
	local := &models.User{ID: uuid.New(), Email: "user@example.com", Role: roleUser, AuthProvider: "local"}
	userService.EXPECT().GetUserByOAuthSubject(mock.Anything, testIssuer, testSubject).Return(nil, services.ErrUserNotFound)
	userService.EXPECT().GetUserByEmail(mock.Anything, "user@example.com").Return(local, nil)

	h := NewOAuthHandler(userService, nil, &config.Config{})
	h.SetTOTPService(&stubTOTPService{err: errors.New("database unavailable")})
	c, rec := newOAuthCallbackContext()

	user, err := h.createOrUpdateUser(c, testIdentity("user@example.com", true))

	require.ErrorIs(t, err, errRedirected)
	assert.Nil(t, user)
	assert.Equal(t, "/login?error=authentication_failed", rec.Header().Get("Location"))
	assert.Nil(t, local.OAuthSubject)
}

// The subject identifies the account. A changed email claim must neither pick
// another account nor create a new one; it is followed when it is verified and free.
func TestOAuthCreateOrUpdateUser_SubjectWinsOverChangedEmail(t *testing.T) {
	userService := mocks.NewMockUserServiceInterface(t)
	bound := &models.User{
		ID: uuid.New(), Email: "old@example.com", Role: roleUser, AuthProvider: "oauth",
		OAuthSubject: strPtr(testSubject), OAuthIssuer: strPtr(testIssuer),
	}
	userService.EXPECT().GetUserByOAuthSubject(mock.Anything, testIssuer, testSubject).Return(bound, nil)
	userService.EXPECT().GetUserByEmail(mock.Anything, "new@example.com").Return(nil, services.ErrUserNotFound)
	userService.EXPECT().UpdateOAuthProfile(mock.Anything, bound).Return(nil)

	h := NewOAuthHandler(userService, nil, &config.Config{})
	c, _ := newOAuthCallbackContext()

	user, err := h.createOrUpdateUser(c, testIdentity("new@example.com", true))

	require.NoError(t, err)
	assert.Equal(t, bound.ID, user.ID)
	assert.Equal(t, "new@example.com", user.Email)
}

// An unverified email claim, or one that another account holds, never changes
// the stored email and never grants that address's admin entry.
func TestOAuthCreateOrUpdateUser_SubjectKeepsEmailWhenClaimUnusable(t *testing.T) {
	cfg := &config.Config{OAuthAdminEmails: []string{"admin@example.com"}}

	t.Run("unverified", func(t *testing.T) {
		userService := mocks.NewMockUserServiceInterface(t)
		bound := &models.User{
			Email: "old@example.com", Role: roleUser, AuthProvider: "oauth",
			OAuthSubject: strPtr(testSubject), OAuthIssuer: strPtr(testIssuer),
		}
		userService.EXPECT().GetUserByOAuthSubject(mock.Anything, testIssuer, testSubject).Return(bound, nil)
		// No GetUserByEmail and no UpdateOAuthProfile expectation: nothing may change.

		c, _ := newOAuthCallbackContext()
		user, err := NewOAuthHandler(userService, nil, cfg).createOrUpdateUser(c, testIdentity("admin@example.com", false))

		require.NoError(t, err)
		assert.Equal(t, "old@example.com", user.Email)
		assert.Equal(t, roleUser, user.Role)
	})

	t.Run("held by another account", func(t *testing.T) {
		userService := mocks.NewMockUserServiceInterface(t)
		bound := &models.User{
			Email: "old@example.com", Role: roleUser, AuthProvider: "oauth",
			OAuthSubject: strPtr(testSubject), OAuthIssuer: strPtr(testIssuer),
		}
		other := &models.User{Email: "admin@example.com", Role: roleAdmin, AuthProvider: "local"}
		userService.EXPECT().GetUserByOAuthSubject(mock.Anything, testIssuer, testSubject).Return(bound, nil)
		userService.EXPECT().GetUserByEmail(mock.Anything, "admin@example.com").Return(other, nil)

		c, _ := newOAuthCallbackContext()
		user, err := NewOAuthHandler(userService, nil, cfg).createOrUpdateUser(c, testIdentity("admin@example.com", true))

		require.NoError(t, err)
		assert.Same(t, bound, user)
		assert.Equal(t, "old@example.com", user.Email)
		assert.Equal(t, roleUser, user.Role)
	})
}

// Accounts created through OAuth before subjects were stored are bound on
// their next login, even when the provider does not mark the email verified
// (Authentik's default).
func TestOAuthCreateOrUpdateUser_UnboundOAuthAccountIsBoundWithUnverifiedEmail(t *testing.T) {
	userService := mocks.NewMockUserServiceInterface(t)
	existing := &models.User{Email: "user@example.com", Role: roleUser, AuthProvider: "oauth"}
	userService.EXPECT().GetUserByOAuthSubject(mock.Anything, testIssuer, testSubject).Return(nil, services.ErrUserNotFound)
	userService.EXPECT().GetUserByEmail(mock.Anything, "user@example.com").Return(existing, nil)
	userService.EXPECT().UpdateOAuthProfile(mock.Anything, mock.MatchedBy(func(u *models.User) bool {
		return u == existing && u.OAuthSubject != nil && *u.OAuthSubject == testSubject &&
			u.OAuthIssuer != nil && *u.OAuthIssuer == testIssuer
	})).Return(nil)

	h := NewOAuthHandler(userService, nil, &config.Config{})
	c, _ := newOAuthCallbackContext()

	user, err := h.createOrUpdateUser(c, testIdentity("user@example.com", false))

	require.NoError(t, err)
	assert.Same(t, existing, user)
}

// A login must not proceed on a binding that was not stored.
func TestOAuthCreateOrUpdateUser_BindingThatCannotBeStoredIsRefused(t *testing.T) {
	userService := mocks.NewMockUserServiceInterface(t)
	existing := &models.User{Email: "user@example.com", Role: roleUser, AuthProvider: "oauth"}
	userService.EXPECT().GetUserByOAuthSubject(mock.Anything, testIssuer, testSubject).Return(nil, services.ErrUserNotFound)
	userService.EXPECT().GetUserByEmail(mock.Anything, "user@example.com").Return(existing, nil)
	userService.EXPECT().UpdateOAuthProfile(mock.Anything, existing).Return(errors.New("unique violation"))

	h := NewOAuthHandler(userService, nil, &config.Config{})
	c, rec := newOAuthCallbackContext()

	user, err := h.createOrUpdateUser(c, testIdentity("user@example.com", true))

	require.ErrorIs(t, err, errRedirected)
	assert.Nil(t, user)
	assert.Equal(t, "/login?error=authentication_failed", rec.Header().Get("Location"))
}

// An email that now arrives with a different subject belongs to someone else
// at the provider (reassigned address); the bound account is never rebound.
func TestOAuthCreateOrUpdateUser_AccountBoundToAnotherSubjectIsRefused(t *testing.T) {
	userService := mocks.NewMockUserServiceInterface(t)
	bound := &models.User{
		Email: "user@example.com", Role: roleUser, AuthProvider: "oauth",
		OAuthSubject: strPtr("subject-of-previous-owner"), OAuthIssuer: strPtr(testIssuer),
	}
	userService.EXPECT().GetUserByOAuthSubject(mock.Anything, testIssuer, testSubject).Return(nil, services.ErrUserNotFound)
	userService.EXPECT().GetUserByEmail(mock.Anything, "user@example.com").Return(bound, nil)
	// No UpdateOAuthProfile expectation: the mock fails the test if the account is touched.

	h := NewOAuthHandler(userService, nil, &config.Config{})
	c, rec := newOAuthCallbackContext()

	user, err := h.createOrUpdateUser(c, testIdentity("user@example.com", true))

	require.ErrorIs(t, err, errRedirected)
	assert.Nil(t, user)
	assert.Equal(t, "/login?error=account_conflict", rec.Header().Get("Location"))
	assert.Equal(t, "subject-of-previous-owner", *bound.OAuthSubject)
}

// A changed issuer string locks every bound user out. It is never rebound
// automatically, but the log must name both issuers and the way out.
func TestOAuthCreateOrUpdateUser_ChangedIssuerIsRefusedAndLogged(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	const storedIssuer = "https://old.example.com/application/o/savvy/"
	userService := mocks.NewMockUserServiceInterface(t)
	bound := &models.User{
		Email: "user@example.com", Role: roleUser, AuthProvider: "oauth",
		OAuthSubject: strPtr(testSubject), OAuthIssuer: strPtr(storedIssuer),
	}
	userService.EXPECT().GetUserByOAuthSubject(mock.Anything, testIssuer, testSubject).Return(nil, services.ErrUserNotFound)
	userService.EXPECT().GetUserByEmail(mock.Anything, "user@example.com").Return(bound, nil)
	// No UpdateOAuthProfile expectation: the binding must stay as it is.

	h := NewOAuthHandler(userService, nil, &config.Config{})
	c, rec := newOAuthCallbackContext()

	user, err := h.createOrUpdateUser(c, testIdentity("user@example.com", true))

	require.ErrorIs(t, err, errRedirected)
	assert.Nil(t, user)
	assert.Equal(t, "/login?error=account_conflict", rec.Header().Get("Location"))
	assert.Equal(t, storedIssuer, *bound.OAuthIssuer)
	assert.Contains(t, logs.String(), "level=ERROR")
	assert.Contains(t, logs.String(), "stored_issuer="+storedIssuer)
	assert.Contains(t, logs.String(), "presented_issuer="+testIssuer)
	assert.NotContains(t, logs.String(), "user@example.com", "the email is logged masked only")
}

// Providers that omit email_verified (Entra ID) or send false (Authentik's
// default) must not cost an OAUTH_ADMIN_EMAILS admin the role on every login.
func TestOAuthCreateOrUpdateUser_UnverifiedEmailKeepsListedAdmin(t *testing.T) {
	newBound := func(email, role string) *models.User {
		return &models.User{
			Email: email, Role: role, AuthProvider: "oauth",
			OAuthSubject: strPtr(testSubject), OAuthIssuer: strPtr(testIssuer),
		}
	}

	t.Run("listed admin keeps the role", func(t *testing.T) {
		userService := mocks.NewMockUserServiceInterface(t)
		bound := newBound("admin@example.com", roleAdmin)
		userService.EXPECT().GetUserByOAuthSubject(mock.Anything, testIssuer, testSubject).Return(bound, nil)
		// No UpdateOAuthProfile expectation: nothing changes.

		cfg := &config.Config{OAuthAdminEmails: []string{"admin@example.com"}}
		c, _ := newOAuthCallbackContext()
		user, err := NewOAuthHandler(userService, nil, cfg).createOrUpdateUser(c, testIdentity("admin@example.com", false))

		require.NoError(t, err)
		assert.Equal(t, roleAdmin, user.Role)
	})

	t.Run("listed user is not promoted", func(t *testing.T) {
		userService := mocks.NewMockUserServiceInterface(t)
		bound := newBound("admin@example.com", roleUser)
		userService.EXPECT().GetUserByOAuthSubject(mock.Anything, testIssuer, testSubject).Return(bound, nil)

		cfg := &config.Config{OAuthAdminEmails: []string{"admin@example.com"}}
		c, _ := newOAuthCallbackContext()
		user, err := NewOAuthHandler(userService, nil, cfg).createOrUpdateUser(c, testIdentity("admin@example.com", false))

		require.NoError(t, err)
		assert.Equal(t, roleUser, user.Role)
	})

	t.Run("admin removed from the list is demoted", func(t *testing.T) {
		userService := mocks.NewMockUserServiceInterface(t)
		bound := newBound("admin@example.com", roleAdmin)
		userService.EXPECT().GetUserByOAuthSubject(mock.Anything, testIssuer, testSubject).Return(bound, nil)
		userService.EXPECT().UpdateOAuthProfile(mock.Anything, bound).Return(nil)

		cfg := &config.Config{OAuthAdminEmails: []string{"someone-else@example.com"}}
		c, _ := newOAuthCallbackContext()
		user, err := NewOAuthHandler(userService, nil, cfg).createOrUpdateUser(c, testIdentity("admin@example.com", false))

		require.NoError(t, err)
		assert.Equal(t, roleUser, user.Role)
	})

	t.Run("group admin who left the group is demoted", func(t *testing.T) {
		userService := mocks.NewMockUserServiceInterface(t)
		bound := newBound("member@example.com", roleAdmin)
		userService.EXPECT().GetUserByOAuthSubject(mock.Anything, testIssuer, testSubject).Return(bound, nil)
		userService.EXPECT().UpdateOAuthProfile(mock.Anything, bound).Return(nil)

		cfg := &config.Config{OAuthAdminEmails: []string{"admin@example.com"}, OAuthAdminGroup: "savvy-admins"}
		c, _ := newOAuthCallbackContext()
		user, err := NewOAuthHandler(userService, nil, cfg).createOrUpdateUser(c, testIdentity("member@example.com", false))

		require.NoError(t, err)
		assert.Equal(t, roleUser, user.Role)
	})

	// The first binding by an unverified email match proves no ownership of
	// the address, so it must not carry the admin role over.
	t.Run("listed admin bound for the first time is demoted", func(t *testing.T) {
		userService := mocks.NewMockUserServiceInterface(t)
		unbound := &models.User{Email: "admin@example.com", Role: roleAdmin, AuthProvider: "oauth"}
		userService.EXPECT().GetUserByOAuthSubject(mock.Anything, testIssuer, testSubject).Return(nil, services.ErrUserNotFound)
		userService.EXPECT().GetUserByEmail(mock.Anything, "admin@example.com").Return(unbound, nil)
		userService.EXPECT().UpdateOAuthProfile(mock.Anything, unbound).Return(nil)

		cfg := &config.Config{OAuthAdminEmails: []string{"admin@example.com"}}
		c, _ := newOAuthCallbackContext()
		user, err := NewOAuthHandler(userService, nil, cfg).createOrUpdateUser(c, testIdentity("admin@example.com", false))

		require.NoError(t, err)
		assert.Equal(t, roleUser, user.Role)
		require.NotNil(t, user.OAuthSubject)
		assert.Equal(t, testSubject, *user.OAuthSubject)
	})
}

func TestOAuthCreateOrUpdateUser_NewUserIsCreatedWithSubject(t *testing.T) {
	userService := mocks.NewMockUserServiceInterface(t)
	userService.EXPECT().GetUserByOAuthSubject(mock.Anything, testIssuer, testSubject).Return(nil, services.ErrUserNotFound)
	userService.EXPECT().GetUserByEmail(mock.Anything, "new@example.com").Return(nil, services.ErrUserNotFound)
	userService.EXPECT().CreateUser(mock.Anything, mock.MatchedBy(func(u *models.User) bool {
		return u.Email == "new@example.com" && u.AuthProvider == "oauth" &&
			u.OAuthSubject != nil && *u.OAuthSubject == testSubject &&
			u.OAuthIssuer != nil && *u.OAuthIssuer == testIssuer
	})).Return(nil)

	h := NewOAuthHandler(userService, nil, &config.Config{})
	c, _ := newOAuthCallbackContext()

	_, err := h.createOrUpdateUser(c, testIdentity("new@example.com", false))

	require.NoError(t, err)
}

func TestOAuthCreateOrUpdateUser_MissingSubjectOrIssuerIsRefused(t *testing.T) {
	for name, identity := range map[string]oauthIdentity{
		"no sub":    {issuer: testIssuer, email: "user@example.com", emailVerified: true},
		"blank sub": {issuer: testIssuer, subject: "  ", email: "user@example.com", emailVerified: true},
		"no iss":    {subject: testSubject, email: "user@example.com", emailVerified: true},
	} {
		t.Run(name, func(t *testing.T) {
			// No expectations: the account lookup must not even start.
			userService := mocks.NewMockUserServiceInterface(t)
			h := NewOAuthHandler(userService, nil, &config.Config{})
			c, rec := newOAuthCallbackContext()

			user, err := h.createOrUpdateUser(c, identity)

			require.ErrorIs(t, err, errRedirected)
			assert.Nil(t, user)
			assert.Equal(t, "/login?error=authentication_failed", rec.Header().Get("Location"))
		})
	}
}

// A lookup that fails for any reason other than "not found" must not fall
// through to creating a second account.
func TestOAuthCreateOrUpdateUser_LookupErrorIsRefused(t *testing.T) {
	userService := mocks.NewMockUserServiceInterface(t)
	userService.EXPECT().GetUserByOAuthSubject(mock.Anything, testIssuer, testSubject).Return(nil, services.ErrUserNotFound)
	userService.EXPECT().GetUserByEmail(mock.Anything, "user@example.com").Return(nil, errors.New("connection reset"))

	h := NewOAuthHandler(userService, nil, &config.Config{})
	c, rec := newOAuthCallbackContext()

	user, err := h.createOrUpdateUser(c, testIdentity("user@example.com", true))

	require.ErrorIs(t, err, errRedirected)
	assert.Nil(t, user)
	assert.Equal(t, "/login?error=authentication_failed", rec.Header().Get("Location"))
}

// TOTP is only for accounts without an upstream provider: the provider owns
// the second factor, so the callback always creates a full session and never
// a 2FA-pending one, whatever user_totps still holds for a linked account.
func TestOAuthSaveUserSession_CreatesFullSession(t *testing.T) {
	useCookieSessionStore(t)
	user := &models.User{ID: uuid.New(), Email: "user@example.com", AuthProvider: "oauth"}

	h := NewOAuthHandler(nil, nil, &config.Config{})
	c, rec := newOAuthCallbackContext()

	err := h.saveUserSession(c, user)

	require.NoError(t, err)
	sess := sessionFromResponse(t, rec)
	assert.Equal(t, user.ID.String(), middleware.GetSessionUserID(sess))
	assert.Empty(t, middleware.GetSession2FAPendingUserID(sess))
}

func TestOAuthShouldBeAdmin_EmailListRequiresVerifiedEmail(t *testing.T) {
	h := NewOAuthHandler(nil, nil, &config.Config{
		OAuthAdminEmails: []string{"admin@example.com"},
		OAuthAdminGroup:  "savvy-admins",
	})

	assert.False(t, h.shouldBeAdmin("admin@example.com", nil, false), "unverified email must not match OAUTH_ADMIN_EMAILS")
	assert.True(t, h.shouldBeAdmin("admin@example.com", nil, true))
	// Group membership is asserted by the provider itself and does not depend on the email.
	assert.True(t, h.shouldBeAdmin("someone@example.com", []string{"savvy-admins"}, false))
}
