package setup

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/gorilla/sessions"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"golang.org/x/time/rate"

	"savvy/internal/config"
	"savvy/internal/middleware"
	"savvy/internal/mocks"
	"savvy/internal/services"
)

// mcpRoutes are all routes that exist only with ENABLE_MCP.
var mcpRoutes = []string{
	"GET /.well-known/oauth-authorization-server",
	"GET /.well-known/oauth-protected-resource",
	"GET /.well-known/oauth-protected-resource/mcp",
	"POST /oauth/register",
	"GET /oauth/authorize",
	"POST /oauth/token",
	"GET /api/v1/oauth/authorize/info",
	"POST /api/v1/oauth/authorize/decision",
	"GET /api/v1/oauth/grants",
	"DELETE /api/v1/oauth/grants/:id",
	"GET /connect",
	"POST /mcp",
	"GET /mcp",
	"DELETE /mcp",
}

// newRoutedServer runs the production RegisterRoutes on an empty service
// container, so the tests fail when the real wiring drifts. Production mode
// registers the SPA routes (/connect); dev builds serve a dummy frontend FS.
func newRoutedServer(t *testing.T, enableMCP bool, oauthService services.OAuthServiceInterface) *echo.Echo {
	t.Helper()
	return newRoutedServerWithLimits(t, enableMCP, oauthService, &RateLimiters{Auth: middleware.NewIPRateLimiter(100, 100)})
}

func newRoutedServerWithLimits(t *testing.T, enableMCP bool, oauthService services.OAuthServiceInterface, limiters *RateLimiters) *echo.Echo {
	t.Helper()
	previous := middleware.Store
	store := sessions.NewCookieStore([]byte("test-secret-key-32chars-minimum"))
	store.Options = &sessions.Options{Path: "/", MaxAge: 86400, HttpOnly: true}
	middleware.Store = store
	t.Cleanup(func() { middleware.Store = previous })

	// The MCP handler reads the issuer for its 401 header.
	if svc, ok := oauthService.(*mocks.MockOAuthServiceInterface); ok && svc != nil {
		svc.EXPECT().Issuer().Return("https://savvy.test").Maybe()
	}

	e := echo.New()
	RegisterRoutes(&RouteConfig{
		Echo:             e,
		Config:           &config.Config{Environment: "production", EnableMCP: enableMCP},
		ServiceContainer: &services.Container{OAuthService: oauthService},
		RateLimiters:     limiters,
	})
	return e
}

func routeSet(e *echo.Echo) map[string]bool {
	set := map[string]bool{}
	for _, r := range e.Router().Routes() {
		set[r.Method+" "+r.Path] = true
	}
	return set
}

func serve(e *echo.Echo, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

func TestOAuthRoutes_AbsentWhenMCPDisabled(t *testing.T) {
	routes := routeSet(newRoutedServer(t, false, mocks.NewMockOAuthServiceInterface(t)))
	for _, r := range mcpRoutes {
		assert.False(t, routes[r], "%s registered with ENABLE_MCP=false", r)
	}

	// Enabled flag without a wired service registers nothing either.
	routes = routeSet(newRoutedServer(t, true, nil))
	for _, r := range mcpRoutes {
		assert.False(t, routes[r], "%s registered without OAuthService", r)
	}
}

func TestOAuthRoutes_PresentWhenMCPEnabled(t *testing.T) {
	routes := routeSet(newRoutedServer(t, true, mocks.NewMockOAuthServiceInterface(t)))
	for _, r := range mcpRoutes {
		assert.True(t, routes[r], "%s missing with ENABLE_MCP=true", r)
	}
}

// The token endpoint is called by native clients without a session or CSRF
// token; the API CSRF middleware must not see it.
func TestOAuthRoutes_TokenEndpointWithoutCSRF(t *testing.T) {
	svc := mocks.NewMockOAuthServiceInterface(t)
	e := newRoutedServer(t, true, svc)
	svc.EXPECT().ExchangeCode(mock.Anything, "client-123", "c", "https://client.example/cb", "v").
		Return(&services.TokenResponse{AccessToken: "at", RefreshToken: "rt", TokenType: "Bearer", ExpiresIn: 3600, Scope: "cards:read"}, nil)
	form := url.Values{
		"grant_type": {"authorization_code"}, "code": {"c"}, "redirect_uri": {"https://client.example/cb"},
		"client_id": {"client-123"}, "code_verifier": {"v"},
	}
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)

	rec := serve(e, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
}

// Session endpoints that change state require the CSRF header.
func TestOAuthRoutes_SessionMutationsRequireCSRF(t *testing.T) {
	tests := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/v1/oauth/authorize/decision", `{"approve":true,"access":"read"}`},
		{http.MethodDelete, "/api/v1/oauth/grants/" + uuid.NewString(), ""},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			e := newRoutedServer(t, true, mocks.NewMockOAuthServiceInterface(t)) // no service call expected
			req := httptest.NewRequestWithContext(context.Background(), tt.method, tt.path, strings.NewReader(tt.body))
			req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)

			rec := serve(e, req)

			assert.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
			assert.Contains(t, rec.Body.String(), "csrf_token_mismatch")
		})
	}
}

// Through the real wiring, a logged-out user is sent to the login page.
func TestOAuthRoutes_AuthorizeWithoutSessionRedirectsToLogin(t *testing.T) {
	e := newRoutedServer(t, true, mocks.NewMockOAuthServiceInterface(t))
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/oauth/authorize?client_id=c&state=s", http.NoBody)

	rec := serve(e, req)

	assert.Equal(t, http.StatusFound, rec.Code)
	assert.Equal(t, "/login?next="+url.QueryEscape("/oauth/authorize?client_id=c&state=s"), rec.Header().Get(echo.HeaderLocation))
}

// Open client registration has its own per-IP limit, stricter than the other
// OAuth endpoints, so one address cannot fill oauth_clients.
func TestOAuthRoutes_RegisterHasOwnRateLimit(t *testing.T) {
	e := newRoutedServerWithLimits(t, true, mocks.NewMockOAuthServiceInterface(t), &RateLimiters{
		Auth:          middleware.NewIPRateLimiter(100, 100),
		OAuthRegister: middleware.NewIPRateLimiter(rate.Limit(0.0001), 2),
	})
	post := func(path, contentType, body string) int {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, path, strings.NewReader(body))
		req.Header.Set(echo.HeaderContentType, contentType)
		return serve(e, req).Code
	}

	// An invalid body is rejected before the service, but still counts.
	assert.Equal(t, http.StatusBadRequest, post("/oauth/register", echo.MIMEApplicationJSON, "x"))
	assert.Equal(t, http.StatusBadRequest, post("/oauth/register", echo.MIMEApplicationJSON, "x"))
	assert.Equal(t, http.StatusTooManyRequests, post("/oauth/register", echo.MIMEApplicationJSON, "x"))

	assert.NotEqual(t, http.StatusTooManyRequests, post("/oauth/token", echo.MIMEApplicationForm, "grant_type=unknown"),
		"the token endpoint keeps the auth limit")
}
