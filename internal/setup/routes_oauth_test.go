package setup

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"testing"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"savvy/internal/config"
	"savvy/internal/middleware"
	"savvy/internal/mocks"
	"savvy/internal/services"
)

func routeKeys(e *echo.Echo) []string {
	var keys []string
	for _, r := range e.Router().Routes() {
		keys = append(keys, r.Method+" "+r.Path)
	}
	sort.Strings(keys)
	return keys
}

// registerAllOAuthRoutes wires the three MCP route sets the way RegisterRoutes does.
func registerAllOAuthRoutes(e *echo.Echo, cfg *config.Config, svc services.OAuthServiceInterface) {
	rl := &RateLimiters{Auth: middleware.NewIPRateLimiter(100, 100)}
	registerOAuthServerRoutes(e, cfg, svc, nil, rl)
	registerOAuthAPIRoutes(e.Group("/api/v1"), cfg, svc, rl)
	registerConnectSPARoute(e.Group(""), cfg, svc, func(c *echo.Context) error { return c.NoContent(http.StatusOK) })
}

func TestOAuthRoutes_AbsentWhenMCPDisabled(t *testing.T) {
	e := echo.New()
	registerAllOAuthRoutes(e, &config.Config{EnableMCP: false}, mocks.NewMockOAuthServiceInterface(t))
	assert.Empty(t, routeKeys(e))

	// Enabled flag without a service (misconfiguration) registers nothing either.
	e = echo.New()
	registerAllOAuthRoutes(e, &config.Config{EnableMCP: true}, nil)
	assert.Empty(t, routeKeys(e))
}

func TestOAuthRoutes_PresentWhenMCPEnabled(t *testing.T) {
	e := echo.New()
	registerAllOAuthRoutes(e, &config.Config{EnableMCP: true}, mocks.NewMockOAuthServiceInterface(t))

	keys := routeKeys(e)
	for _, want := range []string{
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
	} {
		assert.Contains(t, keys, want)
	}
}

// The token endpoint is called by native clients without a session or CSRF
// token; the API CSRF middleware must not see it.
func TestOAuthRoutes_TokenEndpointWithoutCSRF(t *testing.T) {
	e := echo.New()
	apiV1 := e.Group("/api/v1")
	apiV1.Use(middleware.CSRFApiMiddleware)
	svc := mocks.NewMockOAuthServiceInterface(t)
	rl := &RateLimiters{Auth: middleware.NewIPRateLimiter(100, 100)}
	registerOAuthServerRoutes(e, &config.Config{EnableMCP: true}, svc, nil, rl)
	registerOAuthAPIRoutes(apiV1, &config.Config{EnableMCP: true}, svc, rl)

	svc.EXPECT().ExchangeCode(mock.Anything, "client-123", "c", "https://client.example/cb", "v").
		Return(&services.TokenResponse{AccessToken: "at", RefreshToken: "rt", TokenType: "Bearer", ExpiresIn: 3600, Scope: "cards:read"}, nil)
	form := url.Values{
		"grant_type": {"authorization_code"}, "code": {"c"}, "redirect_uri": {"https://client.example/cb"},
		"client_id": {"client-123"}, "code_verifier": {"v"},
	}
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
}
