package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"savvy/internal/models"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/sessions"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// MockUserService is a mock implementation of UserService
type MockUserService struct {
	mock.Mock
}

func (m *MockUserService) GetUserByID(ctx context.Context, id uuid.UUID) (*models.User, error) {
	args := m.Called(ctx, id)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*models.User), args.Error(1)
}

func setupTestAuth() {
	// Initialize test session store using CookieStore (no DB needed in tests)
	cookieStore := sessions.NewCookieStore([]byte("test-secret-key"))
	cookieStore.Options = &sessions.Options{
		Path:     "/",
		MaxAge:   3600,
		HttpOnly: true,
		Secure:   false,
		SameSite: 2,
	}
	Store = cookieStore
}

func TestSetCurrentUserWithService_ValidSession(t *testing.T) {
	setupTestAuth()

	// Create mock user service
	mockUserService := new(MockUserService)
	testUserID := uuid.New()
	testUser := &models.User{
		ID:        testUserID,
		Email:     "test@example.com",
		FirstName: "Test",
		LastName:  "User",
		Role:      "user",
	}

	mockUserService.On("GetUserByID", mock.Anything, testUserID).Return(testUser, nil)

	// Create Echo instance
	e := echo.New()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	// Create session with user_id
	session, _ := Store.Get(req, "session")
	session.Values["user_id"] = testUserID.String()
	_ = session.Save(req, rec)

	// Update request with session cookie
	req.Header.Set("Cookie", rec.Header().Get("Set-Cookie"))

	// Create middleware
	handler := SetCurrentUserWithService(mockUserService)(func(c *echo.Context) error {
		return c.String(http.StatusOK, "OK")
	})

	// Execute
	err := handler(c)
	assert.NoError(t, err)

	// Verify user was set
	currentUser := c.Get("current_user")
	assert.NotNil(t, currentUser)
	assert.Equal(t, testUser, currentUser)

	// Verify user in context
	ctxUser := c.Request().Context().Value(UserContextKey)
	assert.Equal(t, testUser, ctxUser)

	mockUserService.AssertExpectations(t)
}

// The session that changed the password is stamped with the change time and
// must stay valid; any session stamped earlier must not, even within the same
// second, and neither must a legacy whole-second stamp of that second.
func TestSetCurrentUserWithService_PasswordChangedSameSecond(t *testing.T) {
	setupTestAuth()

	changedAt := time.Unix(1700000000, 400_000_000) // 0.4s into the second
	testUserID := uuid.New()
	testUser := &models.User{ID: testUserID, PasswordChangedAt: &changedAt}

	mockUserService := new(MockUserService)
	mockUserService.On("GetUserByID", mock.Anything, testUserID).Return(testUser, nil)

	run := func(sessionCreatedAt int64) any {
		e := echo.New()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)

		session, _ := Store.Get(req, "session")
		session.Values[SessionKeyUserID] = testUserID.String()
		session.Values[SessionKeySessionCreatedAt] = sessionCreatedAt
		_ = session.Save(req, rec)

		handler := SetCurrentUserWithService(mockUserService)(func(c *echo.Context) error {
			return c.String(http.StatusOK, "OK")
		})
		assert.NoError(t, handler(c))
		return c.Get("current_user")
	}

	assert.Equal(t, testUser, run(changedAt.UnixNano()), "session stamped with the change time must stay valid")
	assert.Equal(t, testUser, run(changedAt.UnixNano()+1), "session created after the change must stay valid")
	assert.Nil(t, run(changedAt.UnixNano()-1), "session created just before the change must be invalidated")
	assert.Nil(t, run(changedAt.Unix()), "legacy whole-second stamp of the same second must be invalidated")
}

func TestSetCurrentUserWithService_NoSession(t *testing.T) {
	setupTestAuth()

	mockUserService := new(MockUserService)

	e := echo.New()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	handler := SetCurrentUserWithService(mockUserService)(func(c *echo.Context) error {
		return c.String(http.StatusOK, "OK")
	})

	err := handler(c)
	assert.NoError(t, err)

	// User should not be set
	currentUser := c.Get("current_user")
	assert.Nil(t, currentUser)

	// UserService should not be called
	mockUserService.AssertNotCalled(t, "GetUserByID")
}

func TestSetCurrentUserWithService_InvalidUserID(t *testing.T) {
	setupTestAuth()

	mockUserService := new(MockUserService)

	e := echo.New()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	// Create session with invalid user_id
	session, _ := Store.Get(req, "session")
	session.Values["user_id"] = "not-a-uuid"
	_ = session.Save(req, rec)

	req.Header.Set("Cookie", rec.Header().Get("Set-Cookie"))

	handler := SetCurrentUserWithService(mockUserService)(func(c *echo.Context) error {
		return c.String(http.StatusOK, "OK")
	})

	err := handler(c)
	assert.NoError(t, err)

	// User should not be set
	currentUser := c.Get("current_user")
	assert.Nil(t, currentUser)

	mockUserService.AssertNotCalled(t, "GetUserByID")
}

func TestSetCurrentUserWithService_UserNotFound(t *testing.T) {
	setupTestAuth()

	mockUserService := new(MockUserService)
	testUserID := uuid.New()

	mockUserService.On("GetUserByID", mock.Anything, testUserID).Return(nil, assert.AnError)

	e := echo.New()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	session, _ := Store.Get(req, "session")
	session.Values["user_id"] = testUserID.String()
	_ = session.Save(req, rec)

	req.Header.Set("Cookie", rec.Header().Get("Set-Cookie"))

	handler := SetCurrentUserWithService(mockUserService)(func(c *echo.Context) error {
		return c.String(http.StatusOK, "OK")
	})

	err := handler(c)
	assert.NoError(t, err)

	// User should not be set when GetUserByID fails
	currentUser := c.Get("current_user")
	assert.Nil(t, currentUser)

	mockUserService.AssertExpectations(t)
}

func TestSetCurrentUserWithService_Impersonation(t *testing.T) {
	setupTestAuth()

	mockUserService := new(MockUserService)
	testUserID := uuid.New()
	adminUserID := uuid.New()

	testUser := &models.User{
		ID:        testUserID,
		Email:     "test@example.com",
		FirstName: "Test",
		LastName:  "User",
		Role:      "user",
	}

	mockUserService.On("GetUserByID", mock.Anything, testUserID).Return(testUser, nil)

	e := echo.New()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	// Create session with impersonation
	session, _ := Store.Get(req, "session")
	session.Values["user_id"] = testUserID.String()
	session.Values["impersonated_by"] = adminUserID.String()
	_ = session.Save(req, rec)

	req.Header.Set("Cookie", rec.Header().Get("Set-Cookie"))

	handler := SetCurrentUserWithService(mockUserService)(func(c *echo.Context) error {
		return c.String(http.StatusOK, "OK")
	})

	err := handler(c)
	assert.NoError(t, err)

	// Verify impersonation flag is set
	isImpersonating := c.Get("is_impersonating")
	assert.Equal(t, true, isImpersonating)

	mockUserService.AssertExpectations(t)
}

func TestRequireAuth_Authenticated(t *testing.T) {
	e := echo.New()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/protected", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	// Set current user
	user := &models.User{
		ID:        uuid.New(),
		Email:     "test@example.com",
		FirstName: "Test",
		LastName:  "User",
		Role:      "user",
	}
	c.Set("current_user", user)

	handler := RequireAuth(func(c *echo.Context) error {
		return c.String(http.StatusOK, "Protected content")
	})

	err := handler(c)
	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestRequireAuth_NotAuthenticatedHTMLRoute(t *testing.T) {
	setupTestAuth()

	e := echo.New()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/protected", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	handler := RequireAuth(func(c *echo.Context) error {
		return c.String(http.StatusOK, "Protected content")
	})

	err := handler(c)

	// Should redirect to login
	assert.NoError(t, err)
	assert.Equal(t, http.StatusSeeOther, rec.Code)
	assert.Equal(t, "/login?next=%2Fprotected", rec.Header().Get("Location"))
}

// The next parameter only carries safe relative paths of GET requests.
func TestRequireAuth_LoginRedirectNext(t *testing.T) {
	setupTestAuth()

	for _, tc := range []struct {
		method, target, want string
	}{
		{http.MethodGet, "/connect?client_id=abc&state=x%20y", "/login?next=%2Fconnect%3Fclient_id%3Dabc%26state%3Dx%2520y"},
		{http.MethodGet, "//evil.com", "/login"},
		{http.MethodGet, "/\\evil.com", "/login?next=%2F%255Cevil.com"},
		{http.MethodPost, "/connect", "/login"},
	} {
		req := httptest.NewRequestWithContext(t.Context(), tc.method, "/", http.NoBody)
		u, err := url.ParseRequestURI(tc.target)
		require.NoError(t, err)
		req.URL = u
		rec := httptest.NewRecorder()

		err = RequireAuth(func(c *echo.Context) error {
			return c.NoContent(http.StatusOK)
		})(echo.New().NewContext(req, rec))

		require.NoError(t, err)
		assert.Equal(t, http.StatusSeeOther, rec.Code)
		assert.Equal(t, tc.want, rec.Header().Get("Location"), "%s %s", tc.method, tc.target)
	}
}

func TestRequireAuth_NotAuthenticatedAPIRoute(t *testing.T) {
	e := echo.New()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/protected", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	handler := RequireAuth(func(c *echo.Context) error {
		return c.String(http.StatusOK, "Protected content")
	})

	err := handler(c)

	// Should return JSON 401
	assert.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Contains(t, rec.Body.String(), "unauthorized")
	assert.Contains(t, rec.Body.String(), "Not authenticated")
}

func TestRequireAdmin_AdminUser(t *testing.T) {
	setupTestAuth()

	e := echo.New()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/admin", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	// Set admin user
	admin := &models.User{
		ID:        uuid.New(),
		Email:     "admin@example.com",
		FirstName: "Admin",
		LastName:  "User",
		Role:      "admin",
	}
	c.Set("current_user", admin)

	handler := RequireAdmin(func(c *echo.Context) error {
		return c.String(http.StatusOK, "Admin content")
	})

	err := handler(c)
	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestRequireAdmin_RegularUser(t *testing.T) {
	setupTestAuth()

	e := echo.New()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/admin", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	// Set regular user
	user := &models.User{
		ID:        uuid.New(),
		Email:     "user@example.com",
		FirstName: "Regular",
		LastName:  "User",
		Role:      "user",
	}
	c.Set("current_user", user)

	handler := RequireAdmin(func(c *echo.Context) error {
		return c.String(http.StatusOK, "Admin content")
	})

	err := handler(c)

	// Should redirect to home
	assert.NoError(t, err)
	assert.Equal(t, http.StatusSeeOther, rec.Code)
	assert.Equal(t, "/", rec.Header().Get("Location"))
}

func TestRequireAdmin_NotAuthenticated(t *testing.T) {
	setupTestAuth()

	e := echo.New()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/admin", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	handler := RequireAdmin(func(c *echo.Context) error {
		return c.String(http.StatusOK, "Admin content")
	})

	err := handler(c)

	// Should redirect to login
	assert.NoError(t, err)
	assert.Equal(t, http.StatusSeeOther, rec.Code)
	assert.Equal(t, "/login", rec.Header().Get("Location"))
}

func TestRequireAdmin_InvalidUserType(t *testing.T) {
	setupTestAuth()

	e := echo.New()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/admin", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	// Set invalid user type
	c.Set("current_user", "not-a-user")

	handler := RequireAdmin(func(c *echo.Context) error {
		return c.String(http.StatusOK, "Admin content")
	})

	err := handler(c)

	// Should redirect to home
	assert.NoError(t, err)
	assert.Equal(t, http.StatusSeeOther, rec.Code)
	assert.Equal(t, "/", rec.Header().Get("Location"))
}

func TestRequireAuth_SessionSaveError(t *testing.T) {
	setupTestAuth()

	e := echo.New()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/protected", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	// No user set, should redirect
	handler := RequireAuth(func(c *echo.Context) error {
		return c.String(http.StatusOK, "Protected")
	})

	err := handler(c)
	assert.NoError(t, err)
	assert.Equal(t, http.StatusSeeOther, rec.Code)
}

func TestRequireAuth_APIRouteVariations(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		isAPI    bool
		wantCode int
	}{
		{
			name:     "API route /api/v1/cards",
			path:     "/api/v1/cards",
			isAPI:    true,
			wantCode: http.StatusUnauthorized,
		},
		{
			name:     "API route /api/users",
			path:     "/api/users",
			isAPI:    true,
			wantCode: http.StatusUnauthorized,
		},
		{
			name:     "HTML route /cards",
			path:     "/cards",
			isAPI:    false,
			wantCode: http.StatusSeeOther,
		},
		{
			name:     "HTML route /about",
			path:     "/about",
			isAPI:    false,
			wantCode: http.StatusSeeOther,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupTestAuth()

			e := echo.New()
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, tt.path, nil)
			rec := httptest.NewRecorder()
			c := e.NewContext(req, rec)

			handler := RequireAuth(func(c *echo.Context) error {
				return c.String(http.StatusOK, "OK")
			})

			err := handler(c)
			assert.NoError(t, err)
			assert.Equal(t, tt.wantCode, rec.Code)
		})
	}
}
