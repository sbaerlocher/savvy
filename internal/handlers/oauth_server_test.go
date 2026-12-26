package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"savvy/internal/middleware"
	"savvy/internal/mocks"
	"savvy/internal/models"
	"savvy/internal/services"
)

const oauthTestIssuer = "https://savvy.example"

func newOAuthServerTest(t *testing.T) (*OAuthServerHandler, *mocks.MockOAuthServiceInterface) {
	t.Helper()
	svc := mocks.NewMockOAuthServiceInterface(t)
	return NewOAuthServerHandler(svc), svc
}

func newOAuthRequest(method, target, contentType, body string) (*echo.Context, *httptest.ResponseRecorder) {
	e := echo.New()
	req := httptest.NewRequestWithContext(context.Background(), method, target, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set(echo.HeaderContentType, contentType)
	}
	rec := httptest.NewRecorder()
	return e.NewContext(req, rec), rec
}

func decodeJSON(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body), rec.Body.String())
	return body
}

// ==================== Metadata ====================

func TestOAuthServer_AuthorizationServerMetadata(t *testing.T) {
	h, svc := newOAuthServerTest(t)
	svc.EXPECT().Issuer().Return(oauthTestIssuer)
	c, rec := newOAuthRequest(http.MethodGet, "/.well-known/oauth-authorization-server", "", "")

	require.NoError(t, h.AuthorizationServerMetadata(c))

	assert.Equal(t, http.StatusOK, rec.Code)
	body := decodeJSON(t, rec)
	assert.Equal(t, oauthTestIssuer, body["issuer"])
	assert.Equal(t, oauthTestIssuer+"/oauth/authorize", body["authorization_endpoint"])
	assert.Equal(t, oauthTestIssuer+"/oauth/token", body["token_endpoint"])
	assert.Equal(t, oauthTestIssuer+"/oauth/register", body["registration_endpoint"])
	assert.Equal(t, []any{"code"}, body["response_types_supported"])
	assert.Equal(t, []any{"authorization_code", "refresh_token"}, body["grant_types_supported"])
	assert.Equal(t, []any{"S256"}, body["code_challenge_methods_supported"])
	assert.Equal(t, []any{"none"}, body["token_endpoint_auth_methods_supported"])
	assert.Equal(t, []any{"cards:read", "cards:write", "vouchers:read", "vouchers:write", "gift_cards:read", "gift_cards:write", "shares:write"}, body["scopes_supported"])
}

func TestOAuthServer_ProtectedResourceMetadata(t *testing.T) {
	for _, path := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp"} {
		t.Run(path, func(t *testing.T) {
			h, svc := newOAuthServerTest(t)
			svc.EXPECT().Issuer().Return(oauthTestIssuer)
			c, rec := newOAuthRequest(http.MethodGet, path, "", "")

			require.NoError(t, h.ProtectedResourceMetadata(c))

			assert.Equal(t, http.StatusOK, rec.Code)
			body := decodeJSON(t, rec)
			assert.Equal(t, oauthTestIssuer+"/mcp", body["resource"])
			assert.Equal(t, []any{oauthTestIssuer}, body["authorization_servers"])
			assert.Equal(t, []any{"cards:read", "cards:write", "vouchers:read", "vouchers:write", "gift_cards:read", "gift_cards:write", "shares:write"}, body["scopes_supported"])
			assert.Equal(t, []any{"header"}, body["bearer_methods_supported"])
		})
	}
}

// ==================== Register ====================

func TestOAuthServer_Register_Success(t *testing.T) {
	h, svc := newOAuthServerTest(t)
	createdAt := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	svc.EXPECT().RegisterClient(mock.Anything, services.ClientRegistration{
		RedirectURIs:            []string{"http://127.0.0.1:3456/callback"},
		ClientName:              "Claude Code",
		TokenEndpointAuthMethod: "none",
		GrantTypes:              []string{"authorization_code", "refresh_token"},
		ResponseTypes:           []string{"code"},
	}).Return(&models.OAuthClient{
		ClientID:     "client-123",
		ClientName:   "Claude Code",
		RedirectURIs: []string{"http://127.0.0.1:3456/callback"},
		CreatedAt:    createdAt,
	}, nil)

	c, rec := newOAuthRequest(http.MethodPost, "/oauth/register", echo.MIMEApplicationJSON,
		`{"redirect_uris":["http://127.0.0.1:3456/callback"],"client_name":"Claude Code",`+
			`"token_endpoint_auth_method":"none","grant_types":["authorization_code","refresh_token"],"response_types":["code"]}`)

	require.NoError(t, h.Register(c))

	assert.Equal(t, http.StatusCreated, rec.Code)
	body := decodeJSON(t, rec)
	assert.Equal(t, "client-123", body["client_id"])
	assert.InDelta(t, float64(createdAt.Unix()), body["client_id_issued_at"], 0)
	assert.Equal(t, "Claude Code", body["client_name"])
	assert.Equal(t, []any{"http://127.0.0.1:3456/callback"}, body["redirect_uris"])
	assert.Equal(t, []any{"authorization_code", "refresh_token"}, body["grant_types"])
	assert.Equal(t, []any{"code"}, body["response_types"])
	assert.Equal(t, "none", body["token_endpoint_auth_method"])
	assert.NotContains(t, body, "client_secret")
}

func TestOAuthServer_Register_WithoutClientNameOmitsIt(t *testing.T) {
	h, svc := newOAuthServerTest(t)
	svc.EXPECT().RegisterClient(mock.Anything, mock.Anything).Return(&models.OAuthClient{
		ClientID: "client-123", RedirectURIs: []string{"https://client.example/cb"},
	}, nil)
	c, rec := newOAuthRequest(http.MethodPost, "/oauth/register", echo.MIMEApplicationJSON,
		`{"redirect_uris":["https://client.example/cb"]}`)

	require.NoError(t, h.Register(c))

	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.NotContains(t, decodeJSON(t, rec), "client_name")
}

func TestOAuthServer_Register_InvalidJSON(t *testing.T) {
	h, _ := newOAuthServerTest(t)
	c, rec := newOAuthRequest(http.MethodPost, "/oauth/register", echo.MIMEApplicationJSON, `{"redirect_uris":`)

	require.NoError(t, h.Register(c))

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "invalid_client_metadata", decodeJSON(t, rec)["error"])
}

func TestOAuthServer_Register_MetadataError(t *testing.T) {
	h, svc := newOAuthServerTest(t)
	svc.EXPECT().RegisterClient(mock.Anything, mock.Anything).
		Return(nil, &services.OAuthError{Code: services.OAuthErrInvalidRedirectURI, Description: "bad redirect"})
	c, rec := newOAuthRequest(http.MethodPost, "/oauth/register", echo.MIMEApplicationJSON,
		`{"redirect_uris":["http://evil.example/cb"]}`)

	require.NoError(t, h.Register(c))

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	body := decodeJSON(t, rec)
	assert.Equal(t, "invalid_redirect_uri", body["error"])
	assert.Equal(t, "bad redirect", body["error_description"])
}

func TestOAuthServer_Register_InfraError(t *testing.T) {
	h, svc := newOAuthServerTest(t)
	svc.EXPECT().RegisterClient(mock.Anything, mock.Anything).Return(nil, errors.New("db down: secret detail"))
	c, rec := newOAuthRequest(http.MethodPost, "/oauth/register", echo.MIMEApplicationJSON,
		`{"redirect_uris":["https://client.example/cb"]}`)

	require.NoError(t, h.Register(c))

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Equal(t, "server_error", decodeJSON(t, rec)["error"])
	assert.NotContains(t, rec.Body.String(), "secret detail")
}

// ==================== Authorize ====================

const authorizeQuery = "response_type=code&client_id=client-123&redirect_uri=https%3A%2F%2Fclient.example%2Fcb%3Fx%3D1" +
	"&scope=cards%3Aread&state=xyz&code_challenge=abc&code_challenge_method=S256"

var authorizeParams = services.AuthorizeParams{
	ResponseType:        "code",
	ClientID:            "client-123",
	RedirectURI:         "https://client.example/cb?x=1",
	Scope:               "cards:read",
	State:               "xyz",
	CodeChallenge:       "abc",
	CodeChallengeMethod: "S256",
}

func TestOAuthServer_Authorize_NoSessionRedirectsToLogin(t *testing.T) {
	h, _ := newOAuthServerTest(t)
	c, rec := newOAuthRequest(http.MethodGet, "/oauth/authorize?"+authorizeQuery, "", "")

	require.NoError(t, h.Authorize(c))

	assert.Equal(t, http.StatusFound, rec.Code)
	loc, err := url.Parse(rec.Header().Get(echo.HeaderLocation))
	require.NoError(t, err)
	assert.Equal(t, "/login", loc.Path)
	assert.Equal(t, "/oauth/authorize?"+authorizeQuery, loc.Query().Get("next"))
}

func TestOAuthServer_Authorize_NotRedirectSafeError(t *testing.T) {
	h, svc := newOAuthServerTest(t)
	svc.EXPECT().ValidateAuthorize(mock.Anything, authorizeParams).
		Return(nil, &services.AuthorizeError{Code: services.OAuthErrInvalidRequest, Description: "redirect_uri is not registered for this client"})
	c, rec := newOAuthRequest(http.MethodGet, "/oauth/authorize?"+authorizeQuery, "", "")
	c.Set("current_user", &models.User{})

	require.NoError(t, h.Authorize(c))

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Empty(t, rec.Header().Get(echo.HeaderLocation))
	assert.Contains(t, rec.Body.String(), "redirect_uri is not registered")
}

// A redirect-safe error (verified client and redirect_uri) still gets the
// error page: /oauth/authorize never redirects an error.
func TestOAuthServer_Authorize_RedirectSafeErrorIsNotRedirected(t *testing.T) {
	h, svc := newOAuthServerTest(t)
	svc.EXPECT().ValidateAuthorize(mock.Anything, authorizeParams).
		Return(nil, &services.AuthorizeError{Code: services.OAuthErrInvalidRequest, Description: "code_challenge is malformed", RedirectSafe: true})
	c, rec := newOAuthRequest(http.MethodGet, "/oauth/authorize?"+authorizeQuery, "", "")
	c.Set("current_user", &models.User{})

	require.NoError(t, h.Authorize(c))

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Empty(t, rec.Header().Get(echo.HeaderLocation))
	assert.Contains(t, rec.Body.String(), "code_challenge is malformed")
}

// Open redirect (RFC 9700 §4.11.2): registration is open, so an attacker
// registers https://evil.example and sends a savvy link with a broken
// parameter. savvy must answer with its own error page instead of sending the
// victim to evil.example without a click.
func TestOAuthServer_Authorize_OpenRedirectViaAttackerRegisteredClient(t *testing.T) {
	h, svc := newOAuthServerTest(t)
	attack := services.AuthorizeParams{
		ResponseType:        "x",
		ClientID:            "attacker-client",
		RedirectURI:         "https://evil.example",
		CodeChallenge:       "abc",
		CodeChallengeMethod: "S256",
	}
	svc.EXPECT().ValidateAuthorize(mock.Anything, attack).
		Return(nil, &services.AuthorizeError{Code: services.OAuthErrUnsupportedResponseType, Description: "response_type must be code", RedirectSafe: true})
	query := url.Values{
		"response_type": {attack.ResponseType}, "client_id": {attack.ClientID}, "redirect_uri": {attack.RedirectURI},
		"code_challenge": {attack.CodeChallenge}, "code_challenge_method": {attack.CodeChallengeMethod},
	}
	c, rec := newOAuthRequest(http.MethodGet, "/oauth/authorize?"+query.Encode(), "", "")
	c.Set("current_user", &models.User{})

	require.NoError(t, h.Authorize(c))

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Empty(t, rec.Header().Get(echo.HeaderLocation))
	assert.NotContains(t, rec.Body.String(), "evil.example")
}

func TestOAuthServer_Authorize_ValidRedirectsToConsent(t *testing.T) {
	h, svc := newOAuthServerTest(t)
	svc.EXPECT().ValidateAuthorize(mock.Anything, authorizeParams).
		Return(&services.AuthorizeRequest{ClientID: "client-123"}, nil)
	c, rec := newOAuthRequest(http.MethodGet, "/oauth/authorize?"+authorizeQuery, "", "")
	c.Set("current_user", &models.User{})

	require.NoError(t, h.Authorize(c))

	assert.Equal(t, http.StatusFound, rec.Code)
	assert.Equal(t, "/connect?"+authorizeQuery, rec.Header().Get(echo.HeaderLocation))
}

func TestOAuthServer_Authorize_RepeatedParameter(t *testing.T) {
	h, _ := newOAuthServerTest(t)
	c, rec := newOAuthRequest(http.MethodGet, "/oauth/authorize?"+authorizeQuery+"&client_id=other", "", "")
	c.Set("current_user", &models.User{})

	require.NoError(t, h.Authorize(c))

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Empty(t, rec.Header().Get(echo.HeaderLocation))
}

func TestOAuthServer_Authorize_InfraError(t *testing.T) {
	h, svc := newOAuthServerTest(t)
	svc.EXPECT().ValidateAuthorize(mock.Anything, authorizeParams).Return(nil, errors.New("db down"))
	c, rec := newOAuthRequest(http.MethodGet, "/oauth/authorize?"+authorizeQuery, "", "")
	c.Set("current_user", &models.User{})

	require.NoError(t, h.Authorize(c))

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Empty(t, rec.Header().Get(echo.HeaderLocation))
	assert.NotContains(t, rec.Body.String(), "db down")
}

// ==================== Token ====================

func assertNoStore(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	assert.Equal(t, "no-cache", rec.Header().Get("Pragma"))
}

func TestOAuthServer_Token_AuthorizationCode(t *testing.T) {
	h, svc := newOAuthServerTest(t)
	svc.EXPECT().ExchangeCode(mock.Anything, "client-123", "the-code", "https://client.example/cb", "the-verifier").
		Return(&services.TokenResponse{
			AccessToken: "at", RefreshToken: "rt", TokenType: "Bearer", ExpiresIn: 3600, Scope: "cards:read",
		}, nil)
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {"the-code"},
		"redirect_uri":  {"https://client.example/cb"},
		"client_id":     {"client-123"},
		"code_verifier": {"the-verifier"},
	}
	c, rec := newOAuthRequest(http.MethodPost, "/oauth/token", echo.MIMEApplicationForm, form.Encode())

	require.NoError(t, h.Token(c))

	assert.Equal(t, http.StatusOK, rec.Code)
	assertNoStore(t, rec)
	body := decodeJSON(t, rec)
	assert.Equal(t, "at", body["access_token"])
	assert.Equal(t, "rt", body["refresh_token"])
	assert.Equal(t, "Bearer", body["token_type"])
	assert.InDelta(t, 3600, body["expires_in"], 0)
	assert.Equal(t, "cards:read", body["scope"])
}

func TestOAuthServer_Token_RefreshToken(t *testing.T) {
	h, svc := newOAuthServerTest(t)
	svc.EXPECT().Refresh(mock.Anything, "client-123", "old-rt", "cards:read").
		Return(&services.TokenResponse{
			AccessToken: "at2", RefreshToken: "rt2", TokenType: "Bearer", ExpiresIn: 3600, Scope: "cards:read cards:write",
		}, nil)
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {"old-rt"},
		"client_id":     {"client-123"},
		"scope":         {"cards:read"},
	}
	c, rec := newOAuthRequest(http.MethodPost, "/oauth/token", echo.MIMEApplicationForm, form.Encode())

	require.NoError(t, h.Token(c))

	assert.Equal(t, http.StatusOK, rec.Code)
	assertNoStore(t, rec)
	body := decodeJSON(t, rec)
	assert.Equal(t, "at2", body["access_token"])
	assert.Equal(t, "cards:read cards:write", body["scope"])
}

func TestOAuthServer_Token_ServiceErrors(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantError  string
	}{
		{"invalid_grant", &services.OAuthError{Code: services.OAuthErrInvalidGrant, Description: "code is invalid"}, http.StatusBadRequest, "invalid_grant"},
		{"invalid_request", &services.OAuthError{Code: services.OAuthErrInvalidRequest, Description: "missing"}, http.StatusBadRequest, "invalid_request"},
		{"invalid_scope", &services.OAuthError{Code: services.OAuthErrInvalidScope, Description: "wider"}, http.StatusBadRequest, "invalid_scope"},
		{"invalid_client", &services.OAuthError{Code: services.OAuthErrInvalidClient, Description: "unknown client"}, http.StatusUnauthorized, "invalid_client"},
		{"infrastructure", errors.New("db down: detail"), http.StatusInternalServerError, "server_error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, svc := newOAuthServerTest(t)
			svc.EXPECT().ExchangeCode(mock.Anything, "client-123", "c", "https://client.example/cb", "v").Return(nil, tt.err)
			form := url.Values{
				"grant_type": {"authorization_code"}, "code": {"c"}, "redirect_uri": {"https://client.example/cb"},
				"client_id": {"client-123"}, "code_verifier": {"v"},
			}
			c, rec := newOAuthRequest(http.MethodPost, "/oauth/token", echo.MIMEApplicationForm, form.Encode())

			require.NoError(t, h.Token(c))

			assert.Equal(t, tt.wantStatus, rec.Code)
			assertNoStore(t, rec)
			body := decodeJSON(t, rec)
			assert.Equal(t, tt.wantError, body["error"])
			var oerr *services.OAuthError
			if errors.As(tt.err, &oerr) {
				assert.Equal(t, oerr.Description, body["error_description"])
			} else {
				assert.NotContains(t, rec.Body.String(), "detail")
				assert.NotContains(t, body, "error_description")
			}
		})
	}
}

func TestOAuthServer_Token_RequestErrors(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		body        string
		wantError   string
	}{
		{"missing grant_type", echo.MIMEApplicationForm, "code=c", "invalid_request"},
		{"unsupported grant_type", echo.MIMEApplicationForm, "grant_type=password&username=a", "unsupported_grant_type"},
		{"client_credentials", echo.MIMEApplicationForm, "grant_type=client_credentials", "unsupported_grant_type"},
		{"repeated parameter", echo.MIMEApplicationForm, "grant_type=refresh_token&refresh_token=a&refresh_token=b&client_id=x", "invalid_request"},
		{"json body", echo.MIMEApplicationJSON, `{"grant_type":"authorization_code"}`, "invalid_request"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, _ := newOAuthServerTest(t)
			c, rec := newOAuthRequest(http.MethodPost, "/oauth/token", tt.contentType, tt.body)

			require.NoError(t, h.Token(c))

			assert.Equal(t, http.StatusBadRequest, rec.Code)
			assertNoStore(t, rec)
			assert.Equal(t, tt.wantError, decodeJSON(t, rec)["error"])
		})
	}
}

// RFC 8707 §2: a client may send several resource values.
func TestOAuthServer_Token_AllowsRepeatedResource(t *testing.T) {
	h, svc := newOAuthServerTest(t)
	svc.EXPECT().Refresh(mock.Anything, "x", "a", "").Return(&services.TokenResponse{AccessToken: "at", TokenType: "Bearer"}, nil).Once()
	c, rec := newOAuthRequest(http.MethodPost, "/oauth/token", echo.MIMEApplicationForm,
		"grant_type=refresh_token&refresh_token=a&client_id=x&resource=https%3A%2F%2Fa&resource=https%3A%2F%2Fb")

	require.NoError(t, h.Token(c))

	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestOAuthServer_Token_IgnoresQueryParameters(t *testing.T) {
	h, _ := newOAuthServerTest(t)
	c, rec := newOAuthRequest(http.MethodPost, "/oauth/token?grant_type=authorization_code&code=c", echo.MIMEApplicationForm, "")

	require.NoError(t, h.Token(c))

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "invalid_request", decodeJSON(t, rec)["error"])
}

// ==================== Fresh OAuth login for consent ====================

// withSessionValues attaches a session cookie with values to the request of c.
func withSessionValues(t *testing.T, c *echo.Context, values map[any]any) {
	t.Helper()
	sess, err := middleware.Store.New(c.Request(), "session")
	require.NoError(t, err)
	for k, v := range values {
		sess.Values[k] = v
	}
	rec := httptest.NewRecorder()
	require.NoError(t, sess.Save(c.Request(), rec))
	for _, cookie := range rec.Result().Cookies() {
		c.Request().AddCookie(cookie)
	}
}

func boundUser() *models.User {
	subject := testSubject
	return &models.User{OAuthSubject: &subject}
}

func TestOAuthServer_Authorize_StaleLoginOfBoundUserRedirectsToOAuthLogin(t *testing.T) {
	useCookieSessionStore(t)
	h, svc := newOAuthServerTest(t)
	h.RequireFreshOAuthLogin()
	svc.EXPECT().ValidateAuthorize(mock.Anything, authorizeParams).Return(&services.AuthorizeRequest{ClientID: "client-123"}, nil)
	c, rec := newOAuthRequest(http.MethodGet, "/oauth/authorize?"+authorizeQuery, "", "")
	c.Set("current_user", boundUser())
	withSessionValues(t, c, map[any]any{
		middleware.SessionKeyOAuthLogin:       true,
		middleware.SessionKeySessionCreatedAt: time.Now().Add(-services.OAuthConsentMaxLoginAge - time.Minute).UnixNano(),
	})

	require.NoError(t, h.Authorize(c))

	assert.Equal(t, http.StatusFound, rec.Code)
	loc, err := url.Parse(rec.Header().Get(echo.HeaderLocation))
	require.NoError(t, err)
	assert.Equal(t, "/auth/oauth/login", loc.Path)
	assert.Equal(t, "/oauth/authorize?"+authorizeQuery, loc.Query().Get("next"))
}

func TestOAuthServer_Authorize_FreshLoginContinuesToConsent(t *testing.T) {
	useCookieSessionStore(t)
	h, svc := newOAuthServerTest(t)
	h.RequireFreshOAuthLogin()
	svc.EXPECT().ValidateAuthorize(mock.Anything, authorizeParams).Return(&services.AuthorizeRequest{ClientID: "client-123"}, nil)
	c, rec := newOAuthRequest(http.MethodGet, "/oauth/authorize?"+authorizeQuery, "", "")
	c.Set("current_user", boundUser())
	withSessionValues(t, c, map[any]any{
		middleware.SessionKeyOAuthLogin:       true,
		middleware.SessionKeySessionCreatedAt: time.Now().Add(-time.Minute).UnixNano(),
	})

	require.NoError(t, h.Authorize(c))

	assert.Equal(t, http.StatusFound, rec.Code)
	assert.Equal(t, "/connect?"+authorizeQuery, rec.Header().Get(echo.HeaderLocation))
}

func TestOAuthServer_Authorize_LocalAccountNeedsNoOAuthLogin(t *testing.T) {
	useCookieSessionStore(t)
	h, svc := newOAuthServerTest(t)
	h.RequireFreshOAuthLogin()
	svc.EXPECT().ValidateAuthorize(mock.Anything, authorizeParams).Return(&services.AuthorizeRequest{ClientID: "client-123"}, nil)
	c, rec := newOAuthRequest(http.MethodGet, "/oauth/authorize?"+authorizeQuery, "", "")
	c.Set("current_user", &models.User{})

	require.NoError(t, h.Authorize(c))

	assert.Equal(t, "/connect?"+authorizeQuery, rec.Header().Get(echo.HeaderLocation))
}
