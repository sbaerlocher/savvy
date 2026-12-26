package services_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"savvy/internal/mocks"
	"savvy/internal/models"
	"savvy/internal/repository"
	"savvy/internal/services"
)

const (
	testIssuer      = "https://savvy.example"
	testRedirectURI = "http://127.0.0.1:33418/callback"
	// testVerifier is a valid RFC 7636 code_verifier (43+ unreserved characters).
	testVerifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
)

type oauthFixture struct {
	repo   *mocks.MockOAuthRepository
	users  *mocks.MockUserRepository
	svc    services.OAuthServiceInterface
	now    time.Time
	client *models.OAuthClient
}

func newOAuthFixture(t *testing.T) *oauthFixture {
	t.Helper()
	f := &oauthFixture{
		repo:  mocks.NewMockOAuthRepository(t),
		users: mocks.NewMockUserRepository(t),
		now:   time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC),
		client: &models.OAuthClient{
			ID:           uuid.New(),
			ClientID:     "client-abc",
			ClientName:   "Hermes",
			RedirectURIs: []string{testRedirectURI, "https://agent.example/cb"},
		},
	}
	f.svc = services.NewOAuthService(f.repo, f.users, testIssuer+"/")
	services.SetOAuthClock(f.svc, func() time.Time { return f.now })
	return f
}

func (f *oauthFixture) expectClient() {
	f.repo.On("GetClientByClientID", mock.Anything, f.client.ClientID).Return(f.client, nil)
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// testChallenge is the S256 code_challenge of testVerifier.
func testChallenge() string {
	sum := sha256.Sum256([]byte(testVerifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func oauthCode(t *testing.T, err error) string {
	t.Helper()
	var oe *services.OAuthError
	require.ErrorAs(t, err, &oe)
	return oe.Code
}

func authorizeErr(t *testing.T, err error) *services.AuthorizeError {
	t.Helper()
	var ae *services.AuthorizeError
	require.ErrorAs(t, err, &ae)
	return ae
}

func validParams(f *oauthFixture) services.AuthorizeParams {
	return services.AuthorizeParams{
		ResponseType:        "code",
		ClientID:            f.client.ClientID,
		RedirectURI:         testRedirectURI,
		Scope:               "cards:read cards:write",
		State:               "xyz",
		CodeChallenge:       testChallenge(),
		CodeChallengeMethod: "S256",
	}
}

func TestOAuthService_Issuer(t *testing.T) {
	f := newOAuthFixture(t)
	assert.Equal(t, testIssuer, f.svc.Issuer(), "trailing slash is trimmed")
}

// --- RegisterClient ---

func TestOAuthService_RegisterClient_AcceptsAllowedRedirects(t *testing.T) {
	uris := []string{
		"https://agent.example/callback",
		"http://127.0.0.1/callback",
		"http://127.0.0.1:8080/callback",
		"http://localhost:3000/cb",
		"http://[::1]:9000/cb",
	}
	f := newOAuthFixture(t)
	f.repo.On("CreateClient", mock.Anything, mock.MatchedBy(func(c *models.OAuthClient) bool {
		return c.ClientName == "Claude Code" && len(c.ClientID) >= 32 && assert.ObjectsAreEqual(uris, c.RedirectURIs)
	})).Return(nil).Once()

	client, err := f.svc.RegisterClient(context.Background(), services.ClientRegistration{
		RedirectURIs:            uris,
		ClientName:              "  Claude Code ",
		TokenEndpointAuthMethod: "none",
		GrantTypes:              []string{"authorization_code", "refresh_token"},
		ResponseTypes:           []string{"code"},
	})
	require.NoError(t, err)
	assert.NotEmpty(t, client.ClientID)
	assert.Equal(t, "Claude Code", client.ClientName)
}

func TestOAuthService_RegisterClient_AuthMethodAbsentIsPublic(t *testing.T) {
	f := newOAuthFixture(t)
	f.repo.On("CreateClient", mock.Anything, mock.Anything).Return(nil).Once()
	_, err := f.svc.RegisterClient(context.Background(), services.ClientRegistration{
		RedirectURIs: []string{"https://agent.example/cb"},
	})
	require.NoError(t, err)
}

func TestOAuthService_RegisterClient_RejectsBadRedirects(t *testing.T) {
	cases := map[string][]string{
		"none":                    nil,
		"plain http":              {"http://agent.example/cb"},
		"loopback lookalike host": {"http://127.0.0.1.evil.example/cb"},
		"localhost subdomain":     {"http://localhost.evil.example/cb"},
		"fragment":                {"https://agent.example/cb#frag"},
		"empty fragment":          {"https://agent.example/cb#"},
		"custom scheme":           {"myapp://callback"},
		"javascript":              {"javascript:alert(1)"},
		"relative":                {"/callback"},
		"userinfo":                {"https://user@agent.example/cb"},
		"no host":                 {"https:///cb"},
		"cyrillic look-alike":     {"https://\u0441laude.ai/cb"},
		"encoded look-alike":      {"https://%D1%81laude.ai/cb"},
		"empty entry":             {""},
		"one bad among good":      {"https://agent.example/cb", "http://agent.example/cb"},
	}
	for name, uris := range cases {
		t.Run(name, func(t *testing.T) {
			f := newOAuthFixture(t)
			_, err := f.svc.RegisterClient(context.Background(), services.ClientRegistration{RedirectURIs: uris})
			assert.Equal(t, services.OAuthErrInvalidRedirectURI, oauthCode(t, err))
			f.repo.AssertNotCalled(t, "CreateClient", mock.Anything, mock.Anything)
		})
	}
}

func TestOAuthService_RegisterClient_RejectsBadMetadata(t *testing.T) {
	good := []string{"https://agent.example/cb"}
	cases := map[string]services.ClientRegistration{
		"confidential client":    {RedirectURIs: good, TokenEndpointAuthMethod: "client_secret_basic"},
		"client_secret_post":     {RedirectURIs: good, TokenEndpointAuthMethod: "client_secret_post"},
		"name too long":          {RedirectURIs: good, ClientName: strings.Repeat("x", 101)},
		"name control character": {RedirectURIs: good, ClientName: "evil\nname"},
		"name bidi override":     {RedirectURIs: good, ClientName: "Hermes\u202eai.edualc"},
		"name zero-width space":  {RedirectURIs: good, ClientName: "Cla\u200bude"},
		"client credentials":     {RedirectURIs: good, GrantTypes: []string{"client_credentials"}},
		"implicit response type": {RedirectURIs: good, ResponseTypes: []string{"token"}},
	}
	for name, reg := range cases {
		t.Run(name, func(t *testing.T) {
			f := newOAuthFixture(t)
			_, err := f.svc.RegisterClient(context.Background(), reg)
			assert.Equal(t, services.OAuthErrInvalidClientMetadata, oauthCode(t, err))
		})
	}
}

// --- ValidateAuthorize ---

func TestOAuthService_ValidateAuthorize_Success(t *testing.T) {
	f := newOAuthFixture(t)
	f.expectClient()

	req, err := f.svc.ValidateAuthorize(context.Background(), validParams(f))
	require.NoError(t, err)
	assert.Equal(t, f.client.ClientID, req.ClientID)
	assert.Equal(t, "Hermes", req.ClientName)
	assert.Equal(t, testRedirectURI, req.RedirectURI)
	assert.Equal(t, "xyz", req.State)
	assert.Equal(t, "cards:read cards:write", req.Scope)
	assert.Equal(t, []string{services.ScopeCardsRead, services.ScopeCardsWrite}, req.Scopes)
}

func TestOAuthService_ValidateAuthorize_NotRedirectSafe(t *testing.T) {
	cases := map[string]func(p *services.AuthorizeParams){
		"missing client_id":    func(p *services.AuthorizeParams) { p.ClientID = "" },
		"unknown client_id":    func(p *services.AuthorizeParams) { p.ClientID = "unknown" },
		"missing redirect_uri": func(p *services.AuthorizeParams) { p.RedirectURI = "" },
		"unregistered":         func(p *services.AuthorizeParams) { p.RedirectURI = "https://evil.example/cb" },
		"prefix match":         func(p *services.AuthorizeParams) { p.RedirectURI = testRedirectURI + "/x" },
		"loopback other path":  func(p *services.AuthorizeParams) { p.RedirectURI = "http://127.0.0.1:1/other" },
		"loopback other query": func(p *services.AuthorizeParams) { p.RedirectURI = "http://127.0.0.1:1/callback?x=1" },
		"loopback other host":  func(p *services.AuthorizeParams) { p.RedirectURI = "http://127.0.0.2:33418/callback" },
		"localhost for IP":     func(p *services.AuthorizeParams) { p.RedirectURI = "http://localhost:33418/callback" },
		"loopback https":       func(p *services.AuthorizeParams) { p.RedirectURI = "https://127.0.0.1:1/callback" },
		"loopback userinfo":    func(p *services.AuthorizeParams) { p.RedirectURI = "http://u@127.0.0.1:1/callback" },
		"loopback fragment":    func(p *services.AuthorizeParams) { p.RedirectURI = "http://127.0.0.1:1/callback#f" },
		"https other port":     func(p *services.AuthorizeParams) { p.RedirectURI = "https://agent.example:8443/cb" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			f := newOAuthFixture(t)
			f.repo.On("GetClientByClientID", mock.Anything, f.client.ClientID).Return(f.client, nil).Maybe()
			f.repo.On("GetClientByClientID", mock.Anything, "unknown").Return(nil, gorm.ErrRecordNotFound).Maybe()
			p := validParams(f)
			mutate(&p)
			_, err := f.svc.ValidateAuthorize(context.Background(), p)
			ae := authorizeErr(t, err)
			assert.False(t, ae.RedirectSafe, "must not redirect to an unverified redirect_uri")
		})
	}
}

// Native clients bind an ephemeral port per request, so an http redirect_uri
// on a loopback IP matches with any port (RFC 8252 §7.3). localhost and every
// other URI keep the exact match.
func TestOAuthService_ValidateAuthorize_LoopbackAnyPort(t *testing.T) {
	cases := map[string]struct {
		registered, requested string
		ok                    bool
	}{
		"127.0.0.1 other port":  {"http://127.0.0.1:33418/callback", "http://127.0.0.1:50123/callback", true},
		"127.0.0.1 added port":  {"http://127.0.0.1/callback", "http://127.0.0.1:50123/callback", true},
		"[::1] other port":      {"http://[::1]:33418/callback?a=b", "http://[::1]:50123/callback?a=b", true},
		"[::1] for 127.0.0.1":   {"http://127.0.0.1:33418/callback", "http://[::1]:33418/callback", false},
		"localhost other port":  {"http://localhost:33418/callback", "http://localhost:50123/callback", false},
		"localhost exact":       {"http://localhost:33418/callback", "http://localhost:33418/callback", true},
		"https other port":      {"https://agent.example/cb", "https://agent.example:8443/cb", false},
		"https loopback port":   {"https://127.0.0.1:33418/callback", "https://127.0.0.1:50123/callback", false},
		"127.0.0.1 other path":  {"http://127.0.0.1:33418/callback", "http://127.0.0.1:50123/other", false},
		"127.0.0.1 other query": {"http://127.0.0.1:33418/callback?a=b", "http://127.0.0.1:50123/callback?a=c", false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newOAuthFixture(t)
			f.client.RedirectURIs = []string{tc.registered}
			f.expectClient()
			p := validParams(f)
			p.RedirectURI = tc.requested

			req, err := f.svc.ValidateAuthorize(context.Background(), p)
			if !tc.ok {
				assert.False(t, authorizeErr(t, err).RedirectSafe)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.requested, req.RedirectURI, "the code is bound to the requested URI")
		})
	}
}

func TestOAuthService_ValidateAuthorize_RedirectSafeErrors(t *testing.T) {
	cases := map[string]struct {
		mutate func(p *services.AuthorizeParams)
		code   string
	}{
		"response_type token": {func(p *services.AuthorizeParams) { p.ResponseType = "token" }, services.OAuthErrUnsupportedResponseType},
		"missing challenge":   {func(p *services.AuthorizeParams) { p.CodeChallenge = "" }, services.OAuthErrInvalidRequest},
		"missing method":      {func(p *services.AuthorizeParams) { p.CodeChallengeMethod = "" }, services.OAuthErrInvalidRequest},
		"plain method": {func(p *services.AuthorizeParams) {
			p.CodeChallengeMethod = "plain"
			p.CodeChallenge = testVerifier
		}, services.OAuthErrInvalidRequest},
		"malformed challenge": {func(p *services.AuthorizeParams) { p.CodeChallenge = "short" }, services.OAuthErrInvalidRequest},
		"sharing alone":       {func(p *services.AuthorizeParams) { p.Scope = "shares:write" }, services.OAuthErrInvalidScope},
		"sharing with read":   {func(p *services.AuthorizeParams) { p.Scope = "cards:read shares:write" }, services.OAuthErrInvalidScope},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newOAuthFixture(t)
			f.expectClient()
			p := validParams(f)
			tc.mutate(&p)
			_, err := f.svc.ValidateAuthorize(context.Background(), p)
			ae := authorizeErr(t, err)
			assert.True(t, ae.RedirectSafe)
			assert.Equal(t, tc.code, ae.Code)
		})
	}
}

func TestOAuthService_ValidateAuthorize_Scopes(t *testing.T) {
	all := "cards:read cards:write vouchers:read vouchers:write gift_cards:read gift_cards:write shares:write"
	cases := map[string]string{
		"":                             all,
		"offline_access":               all,
		"admin openid":                 all,
		"cards:read":                   "cards:read",
		"cards:write":                  "cards:read cards:write",
		"cards:read cards:write":       "cards:read cards:write",
		"cards:read offline_access":    "cards:read",
		"cards:read  admin":            "cards:read",
		"offline_access cards:write ":  "cards:read cards:write",
		"vouchers:read":                "vouchers:read",
		"gift_cards:write cards:read":  "cards:read gift_cards:read gift_cards:write",
		"vouchers:write gift_cards:rd": "vouchers:read vouchers:write",
		"shares:write cards:write":     "cards:read cards:write shares:write",
		"shares:read cards:read":       "cards:read",
	}
	for raw, want := range cases {
		t.Run(raw, func(t *testing.T) {
			f := newOAuthFixture(t)
			f.expectClient()
			p := validParams(f)
			p.Scope = raw
			req, err := f.svc.ValidateAuthorize(context.Background(), p)
			require.NoError(t, err)
			assert.Equal(t, want, req.Scope)
		})
	}
}

// --- IssueCode ---

func TestOAuthService_IssueCode(t *testing.T) {
	f := newOAuthFixture(t)
	f.expectClient()
	userID := uuid.New()

	var stored *models.OAuthAuthorizationCode
	f.repo.On("CreateCode", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		stored = args.Get(1).(*models.OAuthAuthorizationCode)
	}).Return(nil).Once()

	code, err := f.svc.IssueCode(context.Background(), userID, validParams(f), "cards:read")
	require.NoError(t, err)

	require.NotNil(t, stored)
	assert.Len(t, code, 43, "32 random bytes, base64url without padding")
	assert.Equal(t, sha256Hex(code), stored.CodeHash, "only the hash is stored")
	assert.NotContains(t, stored.CodeHash, code)
	assert.Equal(t, f.client.ID, stored.OAuthClientID)
	assert.Equal(t, userID, stored.UserID)
	assert.Equal(t, testRedirectURI, stored.RedirectURI)
	assert.Equal(t, testChallenge(), stored.CodeChallenge)
	assert.Equal(t, "cards:read", stored.Scope)
	assert.Equal(t, f.now, stored.CreatedAt)
	assert.Equal(t, f.now.Add(10*time.Minute), stored.ExpiresAt)
}

func TestOAuthService_IssueCode_WriteGrantIsCanonical(t *testing.T) {
	f := newOAuthFixture(t)
	f.expectClient()
	f.repo.On("CreateCode", mock.Anything, mock.MatchedBy(func(c *models.OAuthAuthorizationCode) bool {
		return c.Scope == "cards:read cards:write"
	})).Return(nil).Once()

	_, err := f.svc.IssueCode(context.Background(), uuid.New(), validParams(f), "cards:write")
	require.NoError(t, err)
}

func TestOAuthService_IssueCode_RejectsWiderOrEmptyGrant(t *testing.T) {
	cases := map[string]struct{ requested, granted string }{
		"write when only read requested":  {"cards:read", "cards:write"},
		"resource that was not requested": {"cards:read cards:write", "cards:read vouchers:read"},
		"read+write when read requested":  {"cards:read offline_access", "cards:read cards:write"},
		"no known scope granted":          {"", "offline_access"},
		"empty grant":                     {"", ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newOAuthFixture(t)
			f.expectClient()
			p := validParams(f)
			p.Scope = tc.requested
			_, err := f.svc.IssueCode(context.Background(), uuid.New(), p, tc.granted)
			ae := authorizeErr(t, err)
			assert.Equal(t, services.OAuthErrInvalidScope, ae.Code)
			f.repo.AssertNotCalled(t, "CreateCode", mock.Anything, mock.Anything)
		})
	}
}

func TestOAuthService_IssueCode_RevalidatesParams(t *testing.T) {
	f := newOAuthFixture(t)
	f.expectClient()
	p := validParams(f)
	p.RedirectURI = "https://evil.example/cb"
	_, err := f.svc.IssueCode(context.Background(), uuid.New(), p, "cards:read")
	assert.False(t, authorizeErr(t, err).RedirectSafe)
	f.repo.AssertNotCalled(t, "CreateCode", mock.Anything, mock.Anything)
}

// --- ExchangeCode ---

type exchangeBuild = func(*models.OAuthAuthorizationCode) (*models.OAuthGrant, error)

// expectExchange makes the repository hand code to the service's builder, the
// way the real transaction does after consuming it.
func (f *oauthFixture) expectExchange(code *models.OAuthAuthorizationCode, built **models.OAuthGrant) {
	f.repo.On("ExchangeCodeForGrant", mock.Anything, code.CodeHash, f.now, mock.Anything).
		Return(func(_ context.Context, _ string, _ time.Time, build exchangeBuild) (*models.OAuthGrant, error) {
			g, err := build(code)
			if built != nil {
				*built = g
			}
			return g, err
		}).Once()
}

func (f *oauthFixture) storedCode(plain string) *models.OAuthAuthorizationCode {
	used := f.now
	return &models.OAuthAuthorizationCode{
		CodeHash:      sha256Hex(plain),
		OAuthClientID: f.client.ID,
		UserID:        uuid.New(),
		RedirectURI:   testRedirectURI,
		CodeChallenge: testChallenge(),
		Scope:         "cards:read",
		ExpiresAt:     f.now.Add(5 * time.Minute),
		UsedAt:        &used,
		CreatedAt:     f.now.Add(-5 * time.Minute),
	}
}

func TestOAuthService_ExchangeCode_Success(t *testing.T) {
	f := newOAuthFixture(t)
	f.expectClient()
	code := f.storedCode("the-code")
	var grant *models.OAuthGrant
	f.expectExchange(code, &grant)

	tok, err := f.svc.ExchangeCode(context.Background(), f.client.ClientID, "the-code", testRedirectURI, testVerifier)
	require.NoError(t, err)

	assert.Equal(t, "Bearer", tok.TokenType)
	assert.Equal(t, 3600, tok.ExpiresIn)
	assert.Equal(t, "cards:read", tok.Scope)
	assert.Len(t, tok.AccessToken, 43)
	assert.Len(t, tok.RefreshToken, 43)
	assert.NotEqual(t, tok.AccessToken, tok.RefreshToken)

	require.NotNil(t, grant)
	assert.Equal(t, sha256Hex(tok.AccessToken), grant.AccessTokenHash)
	assert.Equal(t, sha256Hex(tok.RefreshToken), grant.RefreshTokenHash)
	assert.Equal(t, f.now.Add(time.Hour), grant.AccessExpiresAt)
	assert.Equal(t, f.now.Add(30*24*time.Hour), grant.RefreshExpiresAt)
	assert.Equal(t, code.CreatedAt, grant.AuthorizedAt, "authorized_at is the consent time")
	require.NotNil(t, grant.AuthorizationCodeHash)
	assert.Equal(t, code.CodeHash, *grant.AuthorizationCodeHash)
	assert.Equal(t, code.UserID, grant.UserID)
	assert.Equal(t, f.client.ID, grant.OAuthClientID)
	assert.Equal(t, "cards:read", grant.Scope)
}

func TestOAuthService_ExchangeCode_RejectedAfterConsuming(t *testing.T) {
	otherClient := uuid.New()
	cases := map[string]struct {
		verifier, redirect string
		mutate             func(c *models.OAuthAuthorizationCode)
	}{
		"wrong verifier":               {"wrong-verifier-wrong-verifier-wrong-verifier", testRedirectURI, nil},
		"verifier equals challenge":    {testChallenge(), testRedirectURI, nil},
		"verifier too short":           {"short", testRedirectURI, nil},
		"redirect differs":             {testVerifier, "https://agent.example/cb", nil},
		"redirect other loopback port": {testVerifier, "http://127.0.0.1:1/callback", nil},
		"code of another client":       {testVerifier, testRedirectURI, func(c *models.OAuthAuthorizationCode) { c.OAuthClientID = otherClient }},
		"plain challenge registered":   {testVerifier, testRedirectURI, func(c *models.OAuthAuthorizationCode) { c.CodeChallenge = testVerifier }},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newOAuthFixture(t)
			f.expectClient()
			code := f.storedCode("the-code")
			if tc.mutate != nil {
				tc.mutate(code)
			}
			var grant *models.OAuthGrant
			f.expectExchange(code, &grant)

			_, err := f.svc.ExchangeCode(context.Background(), f.client.ClientID, "the-code", tc.redirect, tc.verifier)
			assert.Equal(t, services.OAuthErrInvalidGrant, oauthCode(t, err))
			assert.Nil(t, grant, "no grant is built")
		})
	}
}

func TestOAuthService_ExchangeCode_ReplayRevokesGrant(t *testing.T) {
	f := newOAuthFixture(t)
	f.expectClient()
	hash := sha256Hex("the-code")
	f.repo.On("ExchangeCodeForGrant", mock.Anything, hash, f.now, mock.Anything).
		Return(nil, repository.ErrOAuthCodeUsed).Once()
	f.repo.On("RevokeGrantByCodeHash", mock.Anything, hash, f.now).Return(nil).Once()

	_, err := f.svc.ExchangeCode(context.Background(), f.client.ClientID, "the-code", testRedirectURI, testVerifier)
	assert.Equal(t, services.OAuthErrInvalidGrant, oauthCode(t, err))
}

func TestOAuthService_ExchangeCode_UnknownCodeRevokesByHash(t *testing.T) {
	// After cleanup a replayed code reads as unknown; revoking by hash still
	// catches a grant that was issued from it.
	f := newOAuthFixture(t)
	f.expectClient()
	hash := sha256Hex("gone")
	f.repo.On("ExchangeCodeForGrant", mock.Anything, hash, f.now, mock.Anything).
		Return(nil, gorm.ErrRecordNotFound).Once()
	f.repo.On("RevokeGrantByCodeHash", mock.Anything, hash, f.now).Return(nil).Once()

	_, err := f.svc.ExchangeCode(context.Background(), f.client.ClientID, "gone", testRedirectURI, testVerifier)
	assert.Equal(t, services.OAuthErrInvalidGrant, oauthCode(t, err))
}

func TestOAuthService_ExchangeCode_RequestErrors(t *testing.T) {
	t.Run("unknown client", func(t *testing.T) {
		f := newOAuthFixture(t)
		f.repo.On("GetClientByClientID", mock.Anything, "nope").Return(nil, gorm.ErrRecordNotFound).Once()
		_, err := f.svc.ExchangeCode(context.Background(), "nope", "c", testRedirectURI, testVerifier)
		assert.Equal(t, services.OAuthErrInvalidClient, oauthCode(t, err))
	})
	for name, args := range map[string][4]string{
		"missing client_id":     {"", "c", testRedirectURI, testVerifier},
		"missing code":          {"client-abc", "", testRedirectURI, testVerifier},
		"missing redirect_uri":  {"client-abc", "c", "", testVerifier},
		"missing code_verifier": {"client-abc", "c", testRedirectURI, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := newOAuthFixture(t)
			_, err := f.svc.ExchangeCode(context.Background(), args[0], args[1], args[2], args[3])
			assert.Equal(t, services.OAuthErrInvalidRequest, oauthCode(t, err))
		})
	}
}

func TestOAuthService_ExchangeCode_RepositoryFailureIsNotOAuthError(t *testing.T) {
	f := newOAuthFixture(t)
	f.expectClient()
	f.repo.On("ExchangeCodeForGrant", mock.Anything, mock.Anything, f.now, mock.Anything).
		Return(nil, errors.New("connection reset")).Once()

	_, err := f.svc.ExchangeCode(context.Background(), f.client.ClientID, "c", testRedirectURI, testVerifier)
	require.Error(t, err)
	var oe *services.OAuthError
	assert.False(t, errors.As(err, &oe), "infrastructure errors map to 500, not to an OAuth error")
}

// --- Refresh ---

func (f *oauthFixture) grant(scope string) *models.OAuthGrant {
	return &models.OAuthGrant{
		ID:               uuid.New(),
		OAuthClientID:    f.client.ID,
		UserID:           uuid.New(),
		Scope:            scope,
		AuthorizedAt:     f.now.Add(-48 * time.Hour),
		AccessTokenHash:  sha256Hex("old-access"),
		AccessExpiresAt:  f.now.Add(-time.Hour),
		RefreshTokenHash: sha256Hex("old-refresh"),
		RefreshExpiresAt: f.now.Add(24 * time.Hour),
	}
}

func (f *oauthFixture) expectUser(id uuid.UUID, passwordChangedAt *time.Time) {
	f.users.On("GetByID", mock.Anything, id).Return(&models.User{ID: id, PasswordChangedAt: passwordChangedAt}, nil).Once()
}

func TestOAuthService_Refresh_RotatesWithSlidingExpiry(t *testing.T) {
	f := newOAuthFixture(t)
	f.expectClient()
	g := f.grant("cards:read cards:write")
	f.repo.On("GetGrantByRefreshHash", mock.Anything, sha256Hex("old-refresh")).Return(g, nil).Once()
	f.expectUser(g.UserID, nil)

	var newAccessHash, newRefreshHash string
	f.repo.On("RotateGrant", mock.Anything, g.ID, sha256Hex("old-refresh"),
		mock.AnythingOfType("string"), f.now.Add(time.Hour),
		mock.AnythingOfType("string"), f.now.Add(30*24*time.Hour),
	).Run(func(args mock.Arguments) {
		newAccessHash = args.String(3)
		newRefreshHash = args.String(5)
	}).Return(true, nil).Once()

	tok, err := f.svc.Refresh(context.Background(), f.client.ClientID, "old-refresh", "")
	require.NoError(t, err)
	assert.Equal(t, "cards:read cards:write", tok.Scope)
	assert.Equal(t, 3600, tok.ExpiresIn)
	assert.Equal(t, "Bearer", tok.TokenType)
	assert.Equal(t, sha256Hex(tok.AccessToken), newAccessHash)
	assert.Equal(t, sha256Hex(tok.RefreshToken), newRefreshHash)
	assert.NotEqual(t, "old-refresh", tok.RefreshToken)
}

func TestOAuthService_Refresh_ReuseOfRotatedTokenRevokesGrant(t *testing.T) {
	f := newOAuthFixture(t)
	f.expectClient()
	g := f.grant("cards:read")
	hash := sha256Hex("rotated-refresh")
	f.repo.On("GetGrantByRefreshHash", mock.Anything, hash).Return(nil, gorm.ErrRecordNotFound).Once()
	f.repo.On("GetGrantByPreviousRefreshHash", mock.Anything, hash).Return(g, nil).Once()
	f.repo.On("RevokeGrant", mock.Anything, g.ID, g.UserID, f.now).Return(nil).Once()

	_, err := f.svc.Refresh(context.Background(), f.client.ClientID, "rotated-refresh", "")
	assert.Equal(t, services.OAuthErrInvalidGrant, oauthCode(t, err))
	f.repo.AssertNotCalled(t, "RotateGrant", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

func TestOAuthService_Refresh_UnknownToken(t *testing.T) {
	f := newOAuthFixture(t)
	f.expectClient()
	hash := sha256Hex("unknown")
	f.repo.On("GetGrantByRefreshHash", mock.Anything, hash).Return(nil, gorm.ErrRecordNotFound).Once()
	f.repo.On("GetGrantByPreviousRefreshHash", mock.Anything, hash).Return(nil, gorm.ErrRecordNotFound).Once()

	_, err := f.svc.Refresh(context.Background(), f.client.ClientID, "unknown", "")
	assert.Equal(t, services.OAuthErrInvalidGrant, oauthCode(t, err))
}

func TestOAuthService_Refresh_LostRotationRevokesGrant(t *testing.T) {
	f := newOAuthFixture(t)
	f.expectClient()
	g := f.grant("cards:read")
	f.repo.On("GetGrantByRefreshHash", mock.Anything, sha256Hex("old-refresh")).Return(g, nil).Once()
	f.expectUser(g.UserID, nil)
	f.repo.On("RotateGrant", mock.Anything, g.ID, sha256Hex("old-refresh"),
		mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(false, nil).Once()
	f.repo.On("RevokeGrant", mock.Anything, g.ID, g.UserID, f.now).Return(nil).Once()

	_, err := f.svc.Refresh(context.Background(), f.client.ClientID, "old-refresh", "")
	assert.Equal(t, services.OAuthErrInvalidGrant, oauthCode(t, err))
}

func TestOAuthService_Refresh_Rejections(t *testing.T) {
	cases := map[string]struct {
		mutate        func(f *oauthFixture, g *models.OAuthGrant)
		scope         string
		passwordAfter bool
		code          string
	}{
		"expired refresh": {mutate: func(f *oauthFixture, g *models.OAuthGrant) { g.RefreshExpiresAt = f.now }, code: services.OAuthErrInvalidGrant},
		"other client":    {mutate: func(_ *oauthFixture, g *models.OAuthGrant) { g.OAuthClientID = uuid.New() }, code: services.OAuthErrInvalidGrant},
		"widen scope":     {scope: "cards:write", code: services.OAuthErrInvalidScope},
		"widen with read": {scope: "cards:read cards:write", code: services.OAuthErrInvalidScope},
		"widen resource":  {scope: "cards:read gift_cards:read", code: services.OAuthErrInvalidScope},
		"password change": {passwordAfter: true, code: services.OAuthErrInvalidGrant},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newOAuthFixture(t)
			f.expectClient()
			g := f.grant("cards:read")
			if tc.mutate != nil {
				tc.mutate(f, g)
			}
			f.repo.On("GetGrantByRefreshHash", mock.Anything, sha256Hex("old-refresh")).Return(g, nil).Once()
			if tc.passwordAfter {
				changed := g.AuthorizedAt.Add(time.Minute)
				f.expectUser(g.UserID, &changed)
			} else {
				f.users.On("GetByID", mock.Anything, g.UserID).Return(&models.User{ID: g.UserID}, nil).Maybe()
			}

			_, err := f.svc.Refresh(context.Background(), f.client.ClientID, "old-refresh", tc.scope)
			assert.Equal(t, tc.code, oauthCode(t, err))
			f.repo.AssertNotCalled(t, "RotateGrant", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
		})
	}
}

func TestOAuthService_Refresh_NarrowerOrIgnoredScopeKeepsGrant(t *testing.T) {
	for _, scope := range []string{"cards:read", "offline_access", "cards:read offline_access unknown"} {
		t.Run(scope, func(t *testing.T) {
			f := newOAuthFixture(t)
			f.expectClient()
			g := f.grant("cards:read cards:write")
			f.repo.On("GetGrantByRefreshHash", mock.Anything, sha256Hex("old-refresh")).Return(g, nil).Once()
			f.expectUser(g.UserID, nil)
			f.repo.On("RotateGrant", mock.Anything, g.ID, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
				Return(true, nil).Once()

			tok, err := f.svc.Refresh(context.Background(), f.client.ClientID, "old-refresh", scope)
			require.NoError(t, err)
			assert.Equal(t, "cards:read cards:write", tok.Scope, "the response states the grant's scope")
		})
	}
}

func TestOAuthService_Refresh_RequestErrors(t *testing.T) {
	f := newOAuthFixture(t)
	_, err := f.svc.Refresh(context.Background(), f.client.ClientID, "", "")
	assert.Equal(t, services.OAuthErrInvalidRequest, oauthCode(t, err))
	_, err = f.svc.Refresh(context.Background(), "", "tok", "")
	assert.Equal(t, services.OAuthErrInvalidRequest, oauthCode(t, err))

	f.repo.On("GetClientByClientID", mock.Anything, "nope").Return(nil, gorm.ErrRecordNotFound).Once()
	_, err = f.svc.Refresh(context.Background(), "nope", "tok", "")
	assert.Equal(t, services.OAuthErrInvalidClient, oauthCode(t, err))
}

// --- VerifyAccessToken ---

func (f *oauthFixture) liveGrant(scope string) *models.OAuthGrant {
	g := f.grant(scope)
	g.AccessTokenHash = sha256Hex("access")
	g.AccessExpiresAt = f.now.Add(30 * time.Minute)
	return g
}

func TestOAuthService_VerifyAccessToken(t *testing.T) {
	f := newOAuthFixture(t)
	g := f.liveGrant("cards:read cards:write")
	f.repo.On("GetGrantByAccessHash", mock.Anything, sha256Hex("access")).Return(g, nil).Once()
	before := g.AuthorizedAt.Add(-time.Hour)
	f.expectUser(g.UserID, &before)
	f.repo.On("TouchGrant", mock.Anything, g.ID, f.now).Return(nil).Once()

	info, err := f.svc.VerifyAccessToken(context.Background(), "access")
	require.NoError(t, err)
	assert.Equal(t, g.UserID, info.UserID)
	assert.Equal(t, g.ID, info.GrantID)
	assert.Equal(t, []string{"cards:read", "cards:write"}, info.Scopes)
	assert.Equal(t, g.AccessExpiresAt, info.Expiration)
}

func TestOAuthService_VerifyAccessToken_TouchFailureDoesNotReject(t *testing.T) {
	f := newOAuthFixture(t)
	g := f.liveGrant("cards:read")
	f.repo.On("GetGrantByAccessHash", mock.Anything, sha256Hex("access")).Return(g, nil).Once()
	f.expectUser(g.UserID, nil)
	f.repo.On("TouchGrant", mock.Anything, g.ID, f.now).Return(errors.New("db down")).Once()

	_, err := f.svc.VerifyAccessToken(context.Background(), "access")
	require.NoError(t, err)
}

func TestOAuthService_VerifyAccessToken_Rejections(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		f := newOAuthFixture(t)
		_, err := f.svc.VerifyAccessToken(context.Background(), "")
		assert.ErrorIs(t, err, services.ErrOAuthInvalidToken)
	})
	t.Run("unknown or revoked", func(t *testing.T) {
		f := newOAuthFixture(t)
		f.repo.On("GetGrantByAccessHash", mock.Anything, sha256Hex("access")).Return(nil, gorm.ErrRecordNotFound).Once()
		_, err := f.svc.VerifyAccessToken(context.Background(), "access")
		assert.ErrorIs(t, err, services.ErrOAuthInvalidToken)
	})
	t.Run("expired access", func(t *testing.T) {
		f := newOAuthFixture(t)
		g := f.liveGrant("cards:read")
		g.AccessExpiresAt = f.now
		f.repo.On("GetGrantByAccessHash", mock.Anything, sha256Hex("access")).Return(g, nil).Once()
		_, err := f.svc.VerifyAccessToken(context.Background(), "access")
		assert.ErrorIs(t, err, services.ErrOAuthInvalidToken)
	})
	t.Run("user gone", func(t *testing.T) {
		f := newOAuthFixture(t)
		g := f.liveGrant("cards:read")
		f.repo.On("GetGrantByAccessHash", mock.Anything, sha256Hex("access")).Return(g, nil).Once()
		f.users.On("GetByID", mock.Anything, g.UserID).Return(nil, gorm.ErrRecordNotFound).Once()
		_, err := f.svc.VerifyAccessToken(context.Background(), "access")
		assert.ErrorIs(t, err, services.ErrOAuthInvalidToken)
	})
	t.Run("password changed after authorization", func(t *testing.T) {
		f := newOAuthFixture(t)
		g := f.liveGrant("cards:read")
		f.repo.On("GetGrantByAccessHash", mock.Anything, sha256Hex("access")).Return(g, nil).Once()
		changed := g.AuthorizedAt.Add(time.Second)
		f.expectUser(g.UserID, &changed)
		_, err := f.svc.VerifyAccessToken(context.Background(), "access")
		assert.ErrorIs(t, err, services.ErrOAuthInvalidToken)
		f.repo.AssertNotCalled(t, "TouchGrant", mock.Anything, mock.Anything, mock.Anything)
	})
	t.Run("repository failure is not an invalid token", func(t *testing.T) {
		f := newOAuthFixture(t)
		f.repo.On("GetGrantByAccessHash", mock.Anything, sha256Hex("access")).Return(nil, errors.New("db down")).Once()
		_, err := f.svc.VerifyAccessToken(context.Background(), "access")
		require.Error(t, err)
		assert.NotErrorIs(t, err, services.ErrOAuthInvalidToken)
	})
}

// --- Grant management ---

func TestOAuthService_ListGrants(t *testing.T) {
	f := newOAuthFixture(t)
	userID := uuid.New()
	used := f.now.Add(-time.Minute)
	live := models.OAuthGrant{
		ID: uuid.New(), Scope: "cards:read", Client: f.client, CreatedAt: f.now.Add(-time.Hour),
		LastUsedAt: &used, RefreshExpiresAt: f.now.Add(time.Hour),
	}
	stale := models.OAuthGrant{ID: uuid.New(), Scope: "cards:read", Client: f.client, RefreshExpiresAt: f.now}
	f.repo.On("ListGrantsForUser", mock.Anything, userID).Return([]models.OAuthGrant{live, stale}, nil).Once()

	grants, err := f.svc.ListGrants(context.Background(), userID)
	require.NoError(t, err)
	require.Len(t, grants, 1, "grants past their refresh expiry are dead")
	assert.Equal(t, live.ID, grants[0].ID)
	assert.Equal(t, "Hermes", grants[0].ClientName)
	assert.Equal(t, "cards:read", grants[0].Scope)
	assert.Equal(t, live.CreatedAt, grants[0].CreatedAt)
	assert.Equal(t, &used, grants[0].LastUsedAt)
}

func TestOAuthService_RevokeGrant(t *testing.T) {
	f := newOAuthFixture(t)
	userID, grantID := uuid.New(), uuid.New()
	f.repo.On("RevokeGrant", mock.Anything, grantID, userID, f.now).Return(nil).Once()
	require.NoError(t, f.svc.RevokeGrant(context.Background(), userID, grantID))

	other := uuid.New()
	f.repo.On("RevokeGrant", mock.Anything, other, userID, f.now).Return(gorm.ErrRecordNotFound).Once()
	assert.ErrorIs(t, f.svc.RevokeGrant(context.Background(), userID, other), services.ErrOAuthGrantNotFound)
}

func TestOAuthService_RevokeAllAndCleanup(t *testing.T) {
	f := newOAuthFixture(t)
	userID := uuid.New()
	f.repo.On("RevokeAllForUser", mock.Anything, userID, f.now).Return(nil).Once()
	require.NoError(t, f.svc.RevokeAllForUser(context.Background(), userID))

	at := f.now.Add(time.Hour)
	f.repo.On("DeleteExpired", mock.Anything, at).Return(int64(3), nil).Once()
	n, err := f.svc.CleanupExpired(context.Background(), at)
	require.NoError(t, err)
	assert.Equal(t, int64(3), n)
}

// --- Refresh with upstream check ---

type fakeUpstreamVerifier struct {
	calls  []uuid.UUID
	active bool
	err    error
}

func (v *fakeUpstreamVerifier) Verify(_ context.Context, userID uuid.UUID) (bool, error) {
	v.calls = append(v.calls, userID)
	return v.active, v.err
}

func newUpstreamOAuthFixture(t *testing.T, v *fakeUpstreamVerifier) *oauthFixture {
	t.Helper()
	f := newOAuthFixture(t)
	f.svc = services.NewOAuthService(f.repo, f.users, testIssuer, services.WithUpstreamCheck(v))
	services.SetOAuthClock(f.svc, func() time.Time { return f.now })
	return f
}

func (f *oauthFixture) expectOAuthUser(id uuid.UUID) {
	subject := "authentik-sub"
	f.users.On("GetByID", mock.Anything, id).Return(&models.User{ID: id, OAuthSubject: &subject}, nil).Once()
}

func TestOAuthService_Refresh_UpstreamRejectionRevokesAllGrants(t *testing.T) {
	v := &fakeUpstreamVerifier{active: false}
	f := newUpstreamOAuthFixture(t, v)
	f.expectClient()
	g := f.grant("cards:read")
	f.repo.On("GetGrantByRefreshHash", mock.Anything, sha256Hex("old-refresh")).Return(g, nil).Once()
	f.expectOAuthUser(g.UserID)
	f.repo.On("RevokeAllForUser", mock.Anything, g.UserID, f.now).Return(nil).Once()

	_, err := f.svc.Refresh(context.Background(), f.client.ClientID, "old-refresh", "")

	assert.Equal(t, services.OAuthErrInvalidGrant, oauthCode(t, err))
	assert.Equal(t, []uuid.UUID{g.UserID}, v.calls)
	f.repo.AssertNotCalled(t, "RotateGrant", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

func TestOAuthService_Refresh_UpstreamActiveRotates(t *testing.T) {
	v := &fakeUpstreamVerifier{active: true}
	f := newUpstreamOAuthFixture(t, v)
	f.expectClient()
	g := f.grant("cards:read")
	f.repo.On("GetGrantByRefreshHash", mock.Anything, sha256Hex("old-refresh")).Return(g, nil).Once()
	f.expectOAuthUser(g.UserID)
	f.repo.On("RotateGrant", mock.Anything, g.ID, sha256Hex("old-refresh"),
		mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(true, nil).Once()

	_, err := f.svc.Refresh(context.Background(), f.client.ClientID, "old-refresh", "")

	require.NoError(t, err)
	assert.Len(t, v.calls, 1)
}

func TestOAuthService_Refresh_UpstreamErrorIsInternal(t *testing.T) {
	v := &fakeUpstreamVerifier{err: errors.New("connection reset")}
	f := newUpstreamOAuthFixture(t, v)
	f.expectClient()
	g := f.grant("cards:read")
	f.repo.On("GetGrantByRefreshHash", mock.Anything, sha256Hex("old-refresh")).Return(g, nil).Once()
	f.expectOAuthUser(g.UserID)

	_, err := f.svc.Refresh(context.Background(), f.client.ClientID, "old-refresh", "")

	require.Error(t, err)
	var oe *services.OAuthError
	assert.False(t, errors.As(err, &oe), "database errors map to 500")
}

func TestOAuthService_Refresh_LocalUserSkipsUpstream(t *testing.T) {
	v := &fakeUpstreamVerifier{active: false}
	f := newUpstreamOAuthFixture(t, v)
	f.expectClient()
	g := f.grant("cards:read")
	f.repo.On("GetGrantByRefreshHash", mock.Anything, sha256Hex("old-refresh")).Return(g, nil).Once()
	f.expectUser(g.UserID, nil)
	f.repo.On("RotateGrant", mock.Anything, g.ID, sha256Hex("old-refresh"),
		mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(true, nil).Once()

	_, err := f.svc.Refresh(context.Background(), f.client.ClientID, "old-refresh", "")

	require.NoError(t, err)
	assert.Empty(t, v.calls, "an account without provider binding is not checked")
}

func TestOAuthService_Refresh_UnboundOAuthUserIsChecked(t *testing.T) {
	v := &fakeUpstreamVerifier{active: false}
	f := newUpstreamOAuthFixture(t, v)
	f.expectClient()
	g := f.grant("cards:read")
	f.repo.On("GetGrantByRefreshHash", mock.Anything, sha256Hex("old-refresh")).Return(g, nil).Once()
	f.users.On("GetByID", mock.Anything, g.UserID).Return(&models.User{ID: g.UserID, AuthProvider: "oauth"}, nil).Once()
	f.repo.On("RevokeAllForUser", mock.Anything, g.UserID, f.now).Return(nil).Once()

	_, err := f.svc.Refresh(context.Background(), f.client.ClientID, "old-refresh", "")

	assert.Equal(t, services.OAuthErrInvalidGrant, oauthCode(t, err))
	assert.Equal(t, []uuid.UUID{g.UserID}, v.calls, "an OAuth account without subject is checked too")
}

func TestOAuthService_Refresh_WithoutUpstreamCheckOAuthUserRotates(t *testing.T) {
	f := newOAuthFixture(t)
	f.expectClient()
	g := f.grant("cards:read")
	f.repo.On("GetGrantByRefreshHash", mock.Anything, sha256Hex("old-refresh")).Return(g, nil).Once()
	f.expectOAuthUser(g.UserID)
	f.repo.On("RotateGrant", mock.Anything, g.ID, sha256Hex("old-refresh"),
		mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(true, nil).Once()

	_, err := f.svc.Refresh(context.Background(), f.client.ClientID, "old-refresh", "")

	require.NoError(t, err)
}
