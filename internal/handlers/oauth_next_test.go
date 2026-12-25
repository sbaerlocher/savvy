package handlers

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"

	"savvy/internal/config"
	"savvy/internal/mocks"
	"savvy/internal/models"
	"savvy/internal/oauth"
)

// fakeOAuthProvider serves a token endpoint that returns a signed ID token for
// testSubject at testIssuer.
func fakeOAuthProvider(t *testing.T) *oauth.Provider {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	claims, err := json.Marshal(map[string]any{
		"iss": testIssuer, "sub": testSubject, "aud": "savvy",
		"exp":   time.Now().Add(time.Hour).Unix(),
		"email": "user@example.com", "email_verified": true,
	})
	require.NoError(t, err)
	enc := base64.RawURLEncoding.EncodeToString
	signed := enc([]byte(`{"alg":"RS256"}`)) + "." + enc(claims)
	digest := sha256.Sum256([]byte(signed))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	require.NoError(t, err)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"access_token": "access", "token_type": "Bearer", "id_token": signed + "." + enc(signature),
		})
	}))
	t.Cleanup(server.Close)

	return &oauth.Provider{
		Verifier: oidc.NewVerifier(testIssuer, &oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{key.Public()}},
			&oidc.Config{ClientID: "savvy"}),
		Config: &oauth2.Config{
			ClientID: "savvy",
			Endpoint: oauth2.Endpoint{AuthURL: server.URL + "/authorize", TokenURL: server.URL},
		},
	}
}

// Login keeps a safe next in the session and the callback returns there; an
// unsafe one never leaves the site (open redirect).
func TestOAuthLoginCallback_ReturnsToSafeNext(t *testing.T) {
	const authorize = "/oauth/authorize?response_type=code&client_id=abc&state=x%20y"

	const base = "https://savvy.example.com"

	for name, tc := range map[string]struct{ frontendURL, next, want string }{
		"safe path":         {base, authorize, base + authorize},
		"trailing slash":    {base + "/", authorize, base + authorize},
		"none":              {base, "", base + "/"},
		"protocol relative": {base, "//evil.com", base + "/"},
		"backslash":         {base, `/\evil.com`, base + "/"},
		"absolute":          {base, "https://evil.com", base + "/"},
	} {
		t.Run(name, func(t *testing.T) {
			useCookieSessionStore(t)
			userService := mocks.NewMockUserServiceInterface(t)
			userService.EXPECT().GetUserByOAuthSubject(mock.Anything, testIssuer, testSubject).Return(&models.User{
				ID: uuid.New(), Email: "user@example.com", Role: roleUser, AuthProvider: "oauth",
				OAuthSubject: strPtr(testSubject), OAuthIssuer: strPtr(testIssuer),
			}, nil)
			h := NewOAuthHandler(userService, fakeOAuthProvider(t), &config.Config{FrontendURL: tc.frontendURL})

			e := echo.New()
			req := httptest.NewRequestWithContext(context.Background(), http.MethodGet,
				"/auth/oauth/login?next="+url.QueryEscape(tc.next), http.NoBody)
			rec := httptest.NewRecorder()
			require.NoError(t, h.Login(e.NewContext(req, rec)))

			location, err := url.Parse(rec.Header().Get("Location"))
			require.NoError(t, err)
			callback := httptest.NewRequestWithContext(context.Background(), http.MethodGet,
				"/auth/oauth/callback?code=c&state="+location.Query().Get("state"), http.NoBody)
			for _, cookie := range rec.Result().Cookies() {
				callback.AddCookie(cookie)
			}
			rec = httptest.NewRecorder()
			require.NoError(t, h.Callback(e.NewContext(callback, rec)))

			assert.Equal(t, http.StatusSeeOther, rec.Code)
			assert.Equal(t, tc.want, rec.Header().Get("Location"))
		})
	}
}
