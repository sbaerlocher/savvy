package oauth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"savvy/internal/config"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

// tokenServer answers every token request with status and body and records the last form.
func tokenServer(t *testing.T, status int, body string) (*Provider, *http.Request) {
	t.Helper()
	last := &http.Request{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		*last = *r
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return &Provider{Config: &oauth2.Config{
		ClientID:     "savvy",
		ClientSecret: "secret",
		Endpoint:     oauth2.Endpoint{TokenURL: srv.URL, AuthStyle: oauth2.AuthStyleInParams},
	}}, last
}

func TestRefreshUpstream_ReturnsRotatedToken(t *testing.T) {
	p, last := tokenServer(t, http.StatusOK,
		`{"access_token":"at","token_type":"Bearer","expires_in":300,"refresh_token":"rt-2"}`)

	rt, err := p.RefreshUpstream(context.Background(), "rt-1")

	require.NoError(t, err)
	assert.Equal(t, "rt-2", rt)
	assert.Equal(t, "refresh_token", last.PostForm.Get("grant_type"))
	assert.Equal(t, "rt-1", last.PostForm.Get("refresh_token"))
	_, hasScope := last.PostForm["scope"]
	assert.False(t, hasScope, "a refresh keeps the scope of the login")
}

func TestRefreshUpstream_KeepsTokenThatWasNotRotated(t *testing.T) {
	p, _ := tokenServer(t, http.StatusOK, `{"access_token":"at","token_type":"Bearer","expires_in":300}`)

	rt, err := p.RefreshUpstream(context.Background(), "rt-1")

	require.NoError(t, err)
	assert.Equal(t, "rt-1", rt)
}

func TestRefreshUpstream_InvalidGrant(t *testing.T) {
	p, _ := tokenServer(t, http.StatusBadRequest, `{"error":"invalid_grant","error_description":"user inactive"}`)

	_, err := p.RefreshUpstream(context.Background(), "rt-1")

	assert.ErrorIs(t, err, ErrUpstreamInvalidGrant)
}

func TestRefreshUpstream_ServerErrorIsNotInvalidGrant(t *testing.T) {
	p, _ := tokenServer(t, http.StatusInternalServerError, `{"error":"server_error"}`)

	_, err := p.RefreshUpstream(context.Background(), "rt-1")

	require.Error(t, err)
	assert.False(t, errors.Is(err, ErrUpstreamInvalidGrant))
}

// oidcServer serves a discovery document and a token endpoint; discovery
// fails until up is set.
func oidcServer(t *testing.T, up *bool) *config.Config {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			if !*up {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write([]byte(`{"issuer":"` + srv.URL + `","authorization_endpoint":"` + srv.URL + `/auth",` +
				`"token_endpoint":"` + srv.URL + `/token","jwks_uri":"` + srv.URL + `/jwks"}`))
		case "/token":
			_, _ = w.Write([]byte(`{"access_token":"at","token_type":"Bearer","refresh_token":"rt-2"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return &config.Config{OAuthClientID: "savvy", OAuthClientSecret: "secret-secret-secret", OAuthIssuer: srv.URL}
}

func TestLazyRefresher_DiscoversProviderOnceItIsUp(t *testing.T) {
	up := false
	l := NewLazyRefresher(oidcServer(t, &up), nil)

	_, err := l.RefreshUpstream(context.Background(), "rt-1")
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrUpstreamInvalidGrant, "an unreachable provider says nothing about the user")

	up = true
	rt, err := l.RefreshUpstream(context.Background(), "rt-1")
	require.NoError(t, err)
	assert.Equal(t, "rt-2", rt)
}

func TestNewProvider_RequestsOfflineAccessOnlyWithMCP(t *testing.T) {
	up := true
	cfg := oidcServer(t, &up)

	p, err := NewProvider(cfg)
	require.NoError(t, err)
	assert.NotContains(t, p.Config.Scopes, "offline_access")

	cfg.EnableMCP = true
	p, err = NewProvider(cfg)
	require.NoError(t, err)
	assert.Contains(t, p.Config.Scopes, "offline_access")
}

func TestOfflineRefreshToken(t *testing.T) {
	tok := func(scope any) *oauth2.Token {
		t := &oauth2.Token{RefreshToken: "rt"}
		if scope == nil {
			return t
		}
		return t.WithExtra(map[string]any{"scope": scope})
	}
	assert.Equal(t, "rt", OfflineRefreshToken(tok(nil)), "no scope in the response means the requested scopes")
	assert.Equal(t, "rt", OfflineRefreshToken(tok("openid offline_access email")))
	assert.Empty(t, OfflineRefreshToken(tok("openid email")), "a session-bound refresh token is not kept")
}
