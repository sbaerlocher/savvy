package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"savvy/internal/config"
	"savvy/internal/mocks"
	"savvy/internal/models"
)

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
	userService.EXPECT().GetUserByEmail(mock.Anything, "admin@example.com").Return(local, nil)
	// No UpdateUser expectation: the mock fails the test if the account is touched.

	h := NewOAuthHandler(userService, nil, &config.Config{})
	c, rec := newOAuthCallbackContext()

	user, err := h.createOrUpdateUser(c, "admin@example.com", "Mallory", "", nil, false)

	require.ErrorIs(t, err, errRedirected)
	assert.Nil(t, user)
	assert.Equal(t, http.StatusSeeOther, rec.Code)
	assert.Equal(t, "/login?error=email_not_verified", rec.Header().Get("Location"))
	assert.Equal(t, "local", local.AuthProvider)
}

func TestOAuthCreateOrUpdateUser_VerifiedEmailLinksLocalAccount(t *testing.T) {
	userService := mocks.NewMockUserServiceInterface(t)
	local := &models.User{Email: "user@example.com", Role: roleUser, AuthProvider: "local"}
	userService.EXPECT().GetUserByEmail(mock.Anything, "user@example.com").Return(local, nil)
	userService.EXPECT().UpdateUser(mock.Anything, local).Return(nil)

	h := NewOAuthHandler(userService, nil, &config.Config{})
	c, _ := newOAuthCallbackContext()

	user, err := h.createOrUpdateUser(c, "user@example.com", "", "", nil, true)

	require.NoError(t, err)
	assert.Equal(t, "oauth", user.AuthProvider)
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
