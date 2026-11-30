package setup

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"

	"savvy/internal/config"
)

// The SPA routes /reset-password, /verify-email and /unsubscribe are served by
// this server in production and carry a one-time token in the query string.
// The request log must record the path only.
func TestRequestLogger_OmitsQueryString(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	e := echo.New()
	configureMiddleware(e, &ServerConfig{Config: &config.Config{Environment: "development"}})

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/reset-password?token=RESETSECRET", nil)
	e.ServeHTTP(httptest.NewRecorder(), req)

	out := buf.String()
	assert.Contains(t, out, `"uri":"/reset-password"`)
	assert.NotContains(t, out, "RESETSECRET")
}
