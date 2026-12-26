package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/sessions"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"savvy/internal/i18n"
	"savvy/internal/middleware"
	"savvy/internal/mocks"
	"savvy/internal/models"
	"savvy/internal/services"
)

const oauthAuthorizeQuery = "response_type=code&client_id=client-123&redirect_uri=https%3A%2F%2Fclient.example%2Fcb%3Fx%3D1" +
	"&scope=cards%3Aread&state=xyz&code_challenge=abc&code_challenge_method=S256"

var oauthParams = services.AuthorizeParams{
	ResponseType:        "code",
	ClientID:            "client-123",
	RedirectURI:         "https://client.example/cb?x=1",
	Scope:               "cards:read",
	State:               "xyz",
	CodeChallenge:       "abc",
	CodeChallengeMethod: "S256",
}

// oauthAccountID is the account every consent test signs in as and that
// decisionBody names as the account the consent page was shown for.
var oauthAccountID = uuid.MustParse("6f1c2a52-8a43-4c35-9a52-3f0d1e2b7c11")

func oauthTestUser() *models.User {
	user := createTestUser()
	user.ID = oauthAccountID
	return user
}

func setupOAuthGrantsTest(t *testing.T) (*OAuthGrantsHandler, *mocks.MockOAuthServiceInterface) {
	t.Helper()
	svc := mocks.NewMockOAuthServiceInterface(t)
	return NewOAuthGrantsHandler(svc), svc
}

func decisionBody(t *testing.T, approve bool, access string) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"response_type":         oauthParams.ResponseType,
		"client_id":             oauthParams.ClientID,
		"redirect_uri":          oauthParams.RedirectURI,
		"scope":                 oauthParams.Scope,
		"state":                 oauthParams.State,
		"code_challenge":        oauthParams.CodeChallenge,
		"code_challenge_method": oauthParams.CodeChallengeMethod,
		"approve":               approve,
		"access":                access,
		"account_id":            oauthAccountID.String(),
	})
	require.NoError(t, err)
	return string(b)
}

func responseMap(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body), rec.Body.String())
	return body
}

func redirectQuery(t *testing.T, body map[string]any) url.Values {
	t.Helper()
	target, ok := body["redirect_to"].(string)
	require.True(t, ok, "redirect_to missing: %v", body)
	u, err := url.Parse(target)
	require.NoError(t, err)
	assert.Equal(t, "https://client.example/cb", u.Scheme+"://"+u.Host+u.Path)
	assert.Equal(t, "1", u.Query().Get("x"), "existing query of the redirect_uri is kept")
	return u.Query()
}

// ==================== Authorize info ====================

func TestOAuthGrants_AuthorizeInfo_ReadAndWrite(t *testing.T) {
	h, svc := setupOAuthGrantsTest(t)
	svc.EXPECT().ValidateAuthorize(mock.Anything, oauthParams).Return(&services.AuthorizeRequest{
		ClientID:    "client-123",
		ClientName:  "Claude Code",
		RedirectURI: "http://127.0.0.1:3456/callback",
		Scope:       "cards:read cards:write",
		Scopes:      []string{"cards:read", "cards:write"},
	}, nil)
	c, rec := createTestContext(http.MethodGet, "/api/v1/oauth/authorize/info?"+oauthAuthorizeQuery, "")
	c.Set("current_user", oauthTestUser())

	require.NoError(t, h.AuthorizeInfo(c))

	assert.Equal(t, http.StatusOK, rec.Code)
	body := responseMap(t, rec)
	assert.Equal(t, "Claude Code", body["client_name"])
	assert.Equal(t, "127.0.0.1:3456", body["redirect_uri_host"])
	assert.Equal(t, []any{"cards:read", "cards:write"}, body["scopes"])
	assert.Equal(t, []any{"read", "write"}, body["access"])
	assert.Equal(t, oauthAccountID.String(), body["account_id"])
	assert.NotEmpty(t, body["account_email"])
}

func TestOAuthGrants_AuthorizeInfo_ReadOnlyAndUnnamedClient(t *testing.T) {
	h, svc := setupOAuthGrantsTest(t)
	svc.EXPECT().ValidateAuthorize(mock.Anything, oauthParams).Return(&services.AuthorizeRequest{
		ClientID:    "client-123",
		RedirectURI: "https://client.example/cb?x=1",
		Scope:       "cards:read",
		Scopes:      []string{"cards:read"},
	}, nil)
	c, rec := createTestContext(http.MethodGet, "/api/v1/oauth/authorize/info?"+oauthAuthorizeQuery, "")
	c.Set("current_user", oauthTestUser())

	require.NoError(t, h.AuthorizeInfo(c))

	assert.Equal(t, http.StatusOK, rec.Code)
	body := responseMap(t, rec)
	assert.Equal(t, i18n.T(c.Request().Context(), unnamedClientKey), body["client_name"])
	assert.NotEmpty(t, body["client_name"])
	assert.Equal(t, "client.example", body["redirect_uri_host"])
	assert.Equal(t, []any{"read"}, body["access"])
}

func TestOAuthGrants_AuthorizeInfo_InvalidRequest(t *testing.T) {
	h, svc := setupOAuthGrantsTest(t)
	svc.EXPECT().ValidateAuthorize(mock.Anything, oauthParams).
		Return(nil, &services.AuthorizeError{Code: services.OAuthErrInvalidClient, Description: "unknown client_id"})
	c, rec := createTestContext(http.MethodGet, "/api/v1/oauth/authorize/info?"+oauthAuthorizeQuery, "")
	c.Set("current_user", oauthTestUser())

	require.NoError(t, h.AuthorizeInfo(c))

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	body := responseMap(t, rec)
	assert.Equal(t, "invalid_client", body["error"])
	assert.Equal(t, "unknown client_id", body["message"])
}

func TestOAuthGrants_AuthorizeInfo_Unauthenticated(t *testing.T) {
	h, _ := setupOAuthGrantsTest(t)
	c, rec := createTestContext(http.MethodGet, "/api/v1/oauth/authorize/info?"+oauthAuthorizeQuery, "")

	require.NoError(t, h.AuthorizeInfo(c))

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

// ==================== Decision ====================

// Review Focus 3: no consent while an admin impersonates the user.
func TestOAuthGrants_Decision_ImpersonationForbidden(t *testing.T) {
	h, _ := setupOAuthGrantsTest(t) // no service call expected
	c, rec := createTestContext(http.MethodPost, "/api/v1/oauth/authorize/decision", decisionBody(t, true, "read"))
	c.Set("current_user", oauthTestUser())
	c.Set("is_impersonating", true)

	require.NoError(t, h.Decision(c))

	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.NotContains(t, rec.Body.String(), "redirect_to")
}

// The session alone marks impersonation too, even without the context flag.
func TestOAuthGrants_Decision_ImpersonationSessionForbidden(t *testing.T) {
	previous := middleware.Store
	store := sessions.NewCookieStore([]byte("test-secret-key-32chars-minimum"))
	store.Options = &sessions.Options{Path: "/", MaxAge: 86400, HttpOnly: true}
	middleware.Store = store
	t.Cleanup(func() { middleware.Store = previous })

	h, _ := setupOAuthGrantsTest(t)
	c, rec := createTestContext(http.MethodPost, "/api/v1/oauth/authorize/decision", decisionBody(t, true, "read"))
	c.Set("current_user", oauthTestUser())

	sess, err := store.New(c.Request(), "session")
	require.NoError(t, err)
	sess.Values[middleware.SessionKeyOriginalUserID] = uuid.NewString()
	sess.Values[middleware.SessionKeyImpersonatedBy] = uuid.NewString()
	cookieRec := httptest.NewRecorder()
	require.NoError(t, sess.Save(c.Request(), cookieRec))
	for _, cookie := range cookieRec.Result().Cookies() {
		c.Request().AddCookie(cookie)
	}

	require.NoError(t, h.Decision(c))

	assert.Equal(t, http.StatusForbidden, rec.Code)
}

func TestOAuthGrants_Decision_WriteBeyondRequestedScope(t *testing.T) {
	h, svc := setupOAuthGrantsTest(t)
	svc.EXPECT().ValidateAuthorize(mock.Anything, oauthParams).Return(&services.AuthorizeRequest{
		ClientID: "client-123", RedirectURI: oauthParams.RedirectURI, State: "xyz",
		Scope: "cards:read", Scopes: []string{"cards:read"},
	}, nil)
	c, rec := createTestContext(http.MethodPost, "/api/v1/oauth/authorize/decision", decisionBody(t, true, "write"))
	c.Set("current_user", oauthTestUser())

	require.NoError(t, h.Decision(c))

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "invalid_scope", responseMap(t, rec)["error"])
}

func TestOAuthGrants_Decision_UnknownAccess(t *testing.T) {
	h, svc := setupOAuthGrantsTest(t)
	svc.EXPECT().ValidateAuthorize(mock.Anything, oauthParams).Return(&services.AuthorizeRequest{
		ClientID: "client-123", RedirectURI: oauthParams.RedirectURI, State: "xyz",
		Scope: "cards:read cards:write", Scopes: []string{"cards:read", "cards:write"},
	}, nil)
	c, rec := createTestContext(http.MethodPost, "/api/v1/oauth/authorize/decision", decisionBody(t, true, "admin"))
	c.Set("current_user", oauthTestUser())

	require.NoError(t, h.Decision(c))

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "invalid_access", responseMap(t, rec)["error"])
}

// The page was shown for one account, the session now belongs to another
// (login switched in a second tab): nothing is granted, the SPA asks again.
func TestOAuthGrants_Decision_AccountSwitched(t *testing.T) {
	for name, user := range map[string]*models.User{"other account": createTestUser(), "missing account_id": nil} {
		t.Run(name, func(t *testing.T) {
			h, _ := setupOAuthGrantsTest(t) // no service call expected
			body := decisionBody(t, true, "read")
			if user == nil {
				// An old page without account_id is refused too.
				user = oauthTestUser()
				body = strings.Replace(body, `"account_id":"`+oauthAccountID.String()+`",`, "", 1)
				body = strings.Replace(body, `,"account_id":"`+oauthAccountID.String()+`"`, "", 1)
				require.NotContains(t, body, "account_id")
			}
			c, rec := createTestContext(http.MethodPost, "/api/v1/oauth/authorize/decision", body)
			c.Set("current_user", user)

			require.NoError(t, h.Decision(c))

			assert.Equal(t, http.StatusConflict, rec.Code)
			assert.Equal(t, "account_changed", responseMap(t, rec)["error"])
			assert.NotContains(t, rec.Body.String(), "redirect_to")
		})
	}
}

func TestOAuthGrants_Decision_Deny(t *testing.T) {
	h, svc := setupOAuthGrantsTest(t)
	svc.EXPECT().ValidateAuthorize(mock.Anything, oauthParams).Return(&services.AuthorizeRequest{
		ClientID: "client-123", RedirectURI: oauthParams.RedirectURI, State: "xyz",
		Scope: "cards:read", Scopes: []string{"cards:read"},
	}, nil)
	c, rec := createTestContext(http.MethodPost, "/api/v1/oauth/authorize/decision", decisionBody(t, false, ""))
	c.Set("current_user", oauthTestUser())

	require.NoError(t, h.Decision(c))

	assert.Equal(t, http.StatusOK, rec.Code)
	q := redirectQuery(t, responseMap(t, rec))
	assert.Equal(t, "access_denied", q.Get("error"))
	assert.Equal(t, "xyz", q.Get("state"))
	assert.Empty(t, q.Get("code"))
}

func TestOAuthGrants_Decision_Approve(t *testing.T) {
	tests := []struct {
		access    string
		requested []string
		wantScope string
	}{
		{"read", []string{"cards:read", "cards:write"}, "cards:read"},
		{"read", []string{"cards:read"}, "cards:read"},
		{"write", []string{"cards:read", "cards:write"}, "cards:read cards:write"},
		{"read", []string{"cards:read", "vouchers:read", "vouchers:write"}, "cards:read vouchers:read"},
		{"write", []string{"cards:read", "vouchers:read", "vouchers:write"}, "cards:read vouchers:read vouchers:write"},
	}
	for _, tt := range tests {
		t.Run(tt.access+"_of_"+strings.Join(tt.requested, "+"), func(t *testing.T) {
			h, svc := setupOAuthGrantsTest(t)
			user := oauthTestUser()
			svc.EXPECT().ValidateAuthorize(mock.Anything, oauthParams).Return(&services.AuthorizeRequest{
				ClientID: "client-123", RedirectURI: oauthParams.RedirectURI, State: "xyz", Scopes: tt.requested,
			}, nil)
			svc.EXPECT().IssueCode(mock.Anything, user.ID, oauthParams, tt.wantScope).Return("the-code", nil)
			c, rec := createTestContext(http.MethodPost, "/api/v1/oauth/authorize/decision", decisionBody(t, true, tt.access))
			c.Set("current_user", user)

			require.NoError(t, h.Decision(c))

			assert.Equal(t, http.StatusOK, rec.Code)
			q := redirectQuery(t, responseMap(t, rec))
			assert.Equal(t, "the-code", q.Get("code"))
			assert.Equal(t, "xyz", q.Get("state"))
			assert.Empty(t, q.Get("error"))
		})
	}
}

func TestOAuthGrants_Decision_NotRedirectSafeError(t *testing.T) {
	h, svc := setupOAuthGrantsTest(t)
	svc.EXPECT().ValidateAuthorize(mock.Anything, oauthParams).
		Return(nil, &services.AuthorizeError{Code: services.OAuthErrInvalidRequest, Description: "redirect_uri is not registered for this client"})
	c, rec := createTestContext(http.MethodPost, "/api/v1/oauth/authorize/decision", decisionBody(t, false, ""))
	c.Set("current_user", oauthTestUser())

	require.NoError(t, h.Decision(c))

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.NotContains(t, responseMap(t, rec), "redirect_to")
}

func TestOAuthGrants_Decision_RedirectSafeError(t *testing.T) {
	h, svc := setupOAuthGrantsTest(t)
	svc.EXPECT().ValidateAuthorize(mock.Anything, oauthParams).
		Return(nil, &services.AuthorizeError{Code: services.OAuthErrInvalidRequest, Description: "code_challenge is malformed", RedirectSafe: true})
	c, rec := createTestContext(http.MethodPost, "/api/v1/oauth/authorize/decision", decisionBody(t, true, "read"))
	c.Set("current_user", oauthTestUser())

	require.NoError(t, h.Decision(c))

	assert.Equal(t, http.StatusOK, rec.Code)
	q := redirectQuery(t, responseMap(t, rec))
	assert.Equal(t, "invalid_request", q.Get("error"))
	assert.Equal(t, "xyz", q.Get("state"))
}

func TestOAuthGrants_Decision_InvalidJSON(t *testing.T) {
	h, _ := setupOAuthGrantsTest(t)
	c, rec := createTestContext(http.MethodPost, "/api/v1/oauth/authorize/decision", `{"approve":`)
	c.Set("current_user", oauthTestUser())

	require.NoError(t, h.Decision(c))

	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestOAuthGrants_Decision_IssueCodeInfraError(t *testing.T) {
	h, svc := setupOAuthGrantsTest(t)
	user := oauthTestUser()
	svc.EXPECT().ValidateAuthorize(mock.Anything, oauthParams).Return(&services.AuthorizeRequest{
		ClientID: "client-123", RedirectURI: oauthParams.RedirectURI, State: "xyz", Scopes: []string{"cards:read"},
	}, nil)
	svc.EXPECT().IssueCode(mock.Anything, user.ID, oauthParams, "cards:read").Return("", errors.New("db down"))
	c, rec := createTestContext(http.MethodPost, "/api/v1/oauth/authorize/decision", decisionBody(t, true, "read"))
	c.Set("current_user", user)

	require.NoError(t, h.Decision(c))

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.NotContains(t, rec.Body.String(), "db down")
}

func TestOAuthGrants_Decision_Unauthenticated(t *testing.T) {
	h, _ := setupOAuthGrantsTest(t)
	c, rec := createTestContext(http.MethodPost, "/api/v1/oauth/authorize/decision", decisionBody(t, true, "read"))

	require.NoError(t, h.Decision(c))

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

// ==================== Grants ====================

func TestOAuthGrants_ListGrants(t *testing.T) {
	h, svc := setupOAuthGrantsTest(t)
	user := oauthTestUser()
	lastUsed := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	created := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	readID, writeID := uuid.New(), uuid.New()
	svc.EXPECT().ListGrants(mock.Anything, user.ID).Return([]services.GrantInfo{
		{ID: writeID, ClientName: "Hermes", Scope: "cards:read cards:write", CreatedAt: created, LastUsedAt: &lastUsed},
		{ID: readID, Scope: "cards:read", CreatedAt: created},
	}, nil)
	c, rec := createTestContext(http.MethodGet, "/api/v1/oauth/grants", "")
	c.Set("current_user", user)

	require.NoError(t, h.ListGrants(c))

	assert.Equal(t, http.StatusOK, rec.Code)
	var body struct {
		Grants []map[string]any `json:"grants"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Len(t, body.Grants, 2)
	assert.Equal(t, writeID.String(), body.Grants[0]["id"])
	assert.Equal(t, "Hermes", body.Grants[0]["client_name"])
	assert.Equal(t, "write", body.Grants[0]["access"])
	assert.Equal(t, []any{"cards:read", "cards:write"}, body.Grants[0]["scopes"])
	assert.Equal(t, lastUsed.Format(time.RFC3339), body.Grants[0]["last_used_at"])
	assert.Equal(t, created.Format(time.RFC3339), body.Grants[0]["created_at"])
	assert.Equal(t, readID.String(), body.Grants[1]["id"])
	assert.Equal(t, "read", body.Grants[1]["access"])
	assert.NotEmpty(t, body.Grants[1]["client_name"])
	assert.Nil(t, body.Grants[1]["last_used_at"])
	assert.NotContains(t, body.Grants[0], "scope")
}

func TestOAuthGrants_ListGrants_Empty(t *testing.T) {
	h, svc := setupOAuthGrantsTest(t)
	user := oauthTestUser()
	svc.EXPECT().ListGrants(mock.Anything, user.ID).Return(nil, nil)
	c, rec := createTestContext(http.MethodGet, "/api/v1/oauth/grants", "")
	c.Set("current_user", user)

	require.NoError(t, h.ListGrants(c))

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"grants":[]}`, rec.Body.String())
}

func TestOAuthGrants_ListGrants_ServiceError(t *testing.T) {
	h, svc := setupOAuthGrantsTest(t)
	user := oauthTestUser()
	svc.EXPECT().ListGrants(mock.Anything, user.ID).Return(nil, errors.New("db down"))
	c, rec := createTestContext(http.MethodGet, "/api/v1/oauth/grants", "")
	c.Set("current_user", user)

	require.NoError(t, h.ListGrants(c))

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}

func revokeContext(id string) (*echo.Context, *httptest.ResponseRecorder) {
	c, rec := createTestContext(http.MethodDelete, "/api/v1/oauth/grants/"+id, "")
	c.SetPathValues(echo.PathValues{{Name: "id", Value: id}})
	return c, rec
}

func TestOAuthGrants_RevokeGrant(t *testing.T) {
	user := oauthTestUser()
	grantID := uuid.New()
	tests := []struct {
		name       string
		err        error
		wantStatus int
	}{
		{"success", nil, http.StatusOK},
		{"unknown or foreign", services.ErrOAuthGrantNotFound, http.StatusNotFound},
		{"infrastructure", errors.New("db down"), http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, svc := setupOAuthGrantsTest(t)
			svc.EXPECT().RevokeGrant(mock.Anything, user.ID, grantID).Return(tt.err)
			c, rec := revokeContext(grantID.String())
			c.Set("current_user", user)

			require.NoError(t, h.RevokeGrant(c))

			assert.Equal(t, tt.wantStatus, rec.Code)
		})
	}
}

func TestOAuthGrants_RevokeGrant_InvalidID(t *testing.T) {
	h, _ := setupOAuthGrantsTest(t)
	c, rec := revokeContext("not-a-uuid")
	c.Set("current_user", oauthTestUser())

	require.NoError(t, h.RevokeGrant(c))

	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestOAuthGrants_RevokeGrant_Unauthenticated(t *testing.T) {
	h, _ := setupOAuthGrantsTest(t)
	c, rec := revokeContext(uuid.NewString())

	require.NoError(t, h.RevokeGrant(c))

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestOAuthGrants_AuthorizeInfo_RepeatedParameter(t *testing.T) {
	for _, name := range []string{
		"response_type", "client_id", "redirect_uri", "scope", "state", "code_challenge", "code_challenge_method",
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := setupOAuthGrantsTest(t) // no service call expected
			c, rec := createTestContext(http.MethodGet, "/api/v1/oauth/authorize/info?"+name+"=a&"+name+"=b", "")
			c.Set("current_user", &models.User{ID: uuid.New()})

			require.NoError(t, h.AuthorizeInfo(c))
			assert.Equal(t, http.StatusBadRequest, rec.Code)
			assert.Equal(t, "invalid_request", responseMap(t, rec)["error"])
		})
	}
}

// encoding/json matches field names case-insensitively, so anything but the
// exact names could override what the consent page showed.
func TestOAuthGrants_Decision_RejectsUnknownKeys(t *testing.T) {
	for _, key := range []string{"Client_ID", "Access", "Redirect_URI", "resource"} {
		t.Run(key, func(t *testing.T) {
			h, _ := setupOAuthGrantsTest(t) // no service call expected
			body := strings.Replace(decisionBody(t, true, "read"), "{", `{"`+key+`":"x",`, 1)
			c, rec := createTestContext(http.MethodPost, "/api/v1/oauth/authorize/decision", body)
			c.Set("current_user", &models.User{ID: uuid.New()})

			require.NoError(t, h.Decision(c))
			assert.Equal(t, http.StatusBadRequest, rec.Code)
			assert.Equal(t, "invalid_request", responseMap(t, rec)["error"])
		})
	}
}

// ==================== Fresh OAuth login for consent ====================

func useOAuthGrantsCookieStore(t *testing.T) *sessions.CookieStore {
	t.Helper()
	previous := middleware.Store
	store := sessions.NewCookieStore([]byte("test-secret-key-32chars-minimum"))
	store.Options = &sessions.Options{Path: "/", MaxAge: 86400, HttpOnly: true}
	middleware.Store = store
	t.Cleanup(func() { middleware.Store = previous })
	return store
}

// withOAuthLoginAt attaches a session from an OAuth login at loginAt.
func withOAuthLoginAt(t *testing.T, store *sessions.CookieStore, c *echo.Context, loginAt time.Time) {
	t.Helper()
	sess, err := store.New(c.Request(), "session")
	require.NoError(t, err)
	sess.Values[middleware.SessionKeyOAuthLogin] = true
	middleware.StampSessionCreatedAt(sess, loginAt)
	rec := httptest.NewRecorder()
	require.NoError(t, sess.Save(c.Request(), rec))
	for _, cookie := range rec.Result().Cookies() {
		c.Request().AddCookie(cookie)
	}
}

func boundOAuthTestUser() *models.User {
	user := oauthTestUser()
	subject := "authentik-sub"
	user.OAuthSubject = &subject
	return user
}

func TestOAuthGrants_AuthorizeInfo_StaleLoginRequiresLogin(t *testing.T) {
	store := useOAuthGrantsCookieStore(t)
	h, _ := setupOAuthGrantsTest(t)
	h.RequireFreshOAuthLogin()
	c, rec := createTestContext(http.MethodGet, "/api/v1/oauth/authorize/info?"+oauthAuthorizeQuery, "")
	c.Set("current_user", boundOAuthTestUser())
	withOAuthLoginAt(t, store, c, time.Now().Add(-time.Hour))

	require.NoError(t, h.AuthorizeInfo(c))

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Equal(t, "login_required", responseMap(t, rec)["error"])
}

func TestOAuthGrants_AuthorizeInfo_FreshLoginShowsRequest(t *testing.T) {
	store := useOAuthGrantsCookieStore(t)
	h, svc := setupOAuthGrantsTest(t)
	h.RequireFreshOAuthLogin()
	svc.EXPECT().ValidateAuthorize(mock.Anything, oauthParams).Return(&services.AuthorizeRequest{
		ClientID: "client-123", ClientName: "Hermes", RedirectURI: oauthParams.RedirectURI,
		Scope: "cards:read", Scopes: []string{"cards:read"},
	}, nil)
	c, rec := createTestContext(http.MethodGet, "/api/v1/oauth/authorize/info?"+oauthAuthorizeQuery, "")
	c.Set("current_user", boundOAuthTestUser())
	withOAuthLoginAt(t, store, c, time.Now().Add(-time.Minute))

	require.NoError(t, h.AuthorizeInfo(c))

	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestOAuthGrants_Decision_StaleLoginRequiresLogin(t *testing.T) {
	store := useOAuthGrantsCookieStore(t)
	h, _ := setupOAuthGrantsTest(t)
	h.RequireFreshOAuthLogin()
	c, rec := createTestContext(http.MethodPost, "/api/v1/oauth/authorize/decision", decisionBody(t, true, "read"))
	c.Set("current_user", boundOAuthTestUser())
	withOAuthLoginAt(t, store, c, time.Now().Add(-services.OAuthConsentMaxLoginAge-time.Second))

	require.NoError(t, h.Decision(c))

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Equal(t, "login_required", responseMap(t, rec)["error"])
	assert.NotContains(t, rec.Body.String(), "redirect_to")
}
