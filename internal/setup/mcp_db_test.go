package setup

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"savvy/internal/middleware"
	"savvy/internal/models"
	"savvy/internal/repository"
	"savvy/internal/services"
	"savvy/internal/testutil"
)

const testRedirectURI = "http://127.0.0.1:9999/callback"

// dbStack is the MCP endpoint over the real services and a real database.
type dbStack struct {
	url   string
	db    *gorm.DB
	oauth services.OAuthServiceInterface
}

func newDBStack(t *testing.T) *dbStack {
	t.Helper()
	// Direct DB: the HTTP server serves requests on its own goroutines.
	db := testutil.NewTestDBDirect(t)
	container := services.NewContainer(db, nil)
	container.OAuthService = services.NewOAuthService(repository.NewOAuthRepository(db), repository.NewUserRepository(db), testIssuer)
	return &dbStack{
		url:   mcpServer(t, true, container, repository.NewMCPToolCallRepository(db)),
		db:    db,
		oauth: container.OAuthService,
	}
}

func (s *dbStack) user(t *testing.T, first string) *models.User {
	t.Helper()
	u := &models.User{
		Email:        "mcp-" + strings.ToLower(first) + "-" + uuid.NewString()[:8] + "@example.com",
		PasswordHash: "hashed", FirstName: first, LastName: "Test",
	}
	require.NoError(t, s.db.Create(u).Error)
	return u
}

func (s *dbStack) merchant(t *testing.T, name string) *models.Merchant {
	t.Helper()
	m := &models.Merchant{Name: name + " " + uuid.NewString()[:8]}
	require.NoError(t, s.db.Create(m).Error)
	return m
}

func (s *dbStack) card(t *testing.T, owner *models.User, merchant *models.Merchant, number string) *models.Card {
	t.Helper()
	c := &models.Card{
		UserID: &owner.ID, MerchantID: &merchant.ID, MerchantName: merchant.Name, Program: "Club",
		CardNumber: number, Status: "active", Notes: secretNotes,
	}
	require.NoError(t, s.db.Create(c).Error)
	return c
}

func pkce() (verifier, challenge string) {
	verifier = "v-" + uuid.NewString() + "-" + uuid.NewString()
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:])
}

// token issues an access token through the real OAuth service.
func (s *dbStack) token(t *testing.T, userID uuid.UUID, scope string) string {
	t.Helper()
	ctx := context.Background()
	client, err := s.oauth.RegisterClient(ctx, services.ClientRegistration{RedirectURIs: []string{testRedirectURI}})
	require.NoError(t, err)
	verifier, challenge := pkce()
	params := services.AuthorizeParams{
		ResponseType: "code", ClientID: client.ClientID, RedirectURI: testRedirectURI, Scope: scope,
		State: "s", CodeChallenge: challenge, CodeChallengeMethod: "S256",
	}
	code, err := s.oauth.IssueCode(ctx, userID, params, scope)
	require.NoError(t, err)
	tok, err := s.oauth.ExchangeCode(ctx, client.ClientID, code, testRedirectURI, verifier)
	require.NoError(t, err)
	return tok.AccessToken
}

// Review Focus 4 against the database: a share without can_edit refuses update_card.
func TestMCPDB_SharedCardWithoutEditFailsUpdate(t *testing.T) {
	logs := captureLogs(t)
	s := newDBStack(t)
	owner, recipient := s.user(t, "Owner"), s.user(t, "Recipient")
	card := s.card(t, owner, s.merchant(t, "Test Shop"), secretNumber)
	require.NoError(t, s.db.Create(&models.CardShare{CardID: card.ID, SharedWithID: recipient.ID, CanEdit: false}).Error)

	session, rt := connectMCP(t, s.url, s.token(t, recipient.ID, "cards:read cards:write"))

	res := callTool(t, session, "get_card", map[string]any{"card_id": card.ID.String()})
	require.False(t, res.IsError, resultText(t, res))
	got := res.StructuredContent.(map[string]any)
	assert.Equal(t, map[string]any{"can_edit": false, "can_delete": false, "is_owner": false}, got["permissions"])
	assert.Equal(t, map[string]any{"name": "Owner Test"}, got["owner"])
	assert.Equal(t, true, got["has_notes"])

	res = callTool(t, session, "update_card", map[string]any{"card_id": card.ID.String(), "program": "Hijacked"})
	assert.True(t, res.IsError)
	assert.Equal(t, "Karte nicht gefunden oder keine Berechtigung.", resultText(t, res))

	var stored models.Card
	require.NoError(t, s.db.First(&stored, "id = ?", card.ID).Error)
	assert.Equal(t, "Club", stored.Program)

	res = callTool(t, session, "list_cards", map[string]any{})
	require.False(t, res.IsError, resultText(t, res))
	assert.Len(t, res.StructuredContent.(map[string]any)["cards"], 1)

	for _, secret := range []string{secretNumber, secretNotes, owner.Email} {
		assert.NotContains(t, rt.responses(), secret)
		assert.NotContains(t, logs.String(), secret)
	}
}

// Review Focus 7 against the database: a read-only grant cannot write.
func TestMCPDB_ReadScopeCannotWrite(t *testing.T) {
	s := newDBStack(t)
	user := s.user(t, "Reader")
	card := s.card(t, user, s.merchant(t, "Test Shop"), "TEST-READ-1")

	session, _ := connectMCP(t, s.url, s.token(t, user.ID, "cards:read"))

	res := callTool(t, session, "create_card", map[string]any{"merchant_name": "Test Shop", "card_number": "TEST-READ-2"})
	assert.True(t, res.IsError)
	res = callTool(t, session, "update_card", map[string]any{"card_id": card.ID.String(), "status": "inactive"})
	assert.True(t, res.IsError)

	var count int64
	require.NoError(t, s.db.Model(&models.Card{}).Where("user_id = ?", user.ID).Count(&count).Error)
	assert.Equal(t, int64(1), count)
	require.NoError(t, s.db.Model(&models.MCPToolCall{}).Where("user_id = ?", user.ID).Count(&count).Error)
	assert.Zero(t, count, "a call without scope does not count against the limit")
}

// update_card resolves merchant_name against existing merchants only.
func TestMCPDB_UpdateMerchantNameLookupOnly(t *testing.T) {
	s := newDBStack(t)
	user := s.user(t, "Updater")
	card := s.card(t, user, s.merchant(t, "Old Shop"), "TEST-UPD-1")
	existing := s.merchant(t, "New Shop")
	unknown := "Unknown Shop " + uuid.NewString()[:8]

	session, _ := connectMCP(t, s.url, s.token(t, user.ID, "cards:read cards:write"))

	res := callTool(t, session, "update_card", map[string]any{"card_id": card.ID.String(), "merchant_name": unknown})
	assert.True(t, res.IsError)
	assert.Equal(t, "Händler nicht gefunden.", resultText(t, res))
	var count int64
	require.NoError(t, s.db.Unscoped().Model(&models.Merchant{}).Where("name = ?", unknown).Count(&count).Error)
	assert.Zero(t, count, "update_card must not create a merchant")

	res = callTool(t, session, "update_card", map[string]any{"card_id": card.ID.String(), "merchant_name": " " + existing.Name + " "})
	require.False(t, res.IsError, resultText(t, res))
	var stored models.Card
	require.NoError(t, s.db.First(&stored, "id = ?", card.ID).Error)
	require.NotNil(t, stored.MerchantID)
	assert.Equal(t, existing.ID, *stored.MerchantID)
	assert.Equal(t, existing.Name, stored.MerchantName)
}

// Review Focus 5: a revoked grant and a grant from before a password change give 401.
func TestMCPDB_RevocationAndPasswordChangeGive401(t *testing.T) {
	s := newDBStack(t)
	user := s.user(t, "Revoked")
	ctx := context.Background()

	revoked := s.token(t, user.ID, "cards:read")
	require.Equal(t, http.StatusOK, postMCP(t, s.url, revoked).StatusCode)
	// Password change and reset revoke all grants of the user (Task 7).
	require.NoError(t, s.oauth.RevokeAllForUser(ctx, user.ID))
	resp := postMCP(t, s.url, revoked)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	assert.Equal(t, wantMCPInvalidTokenHdr, resp.Header.Get("WWW-Authenticate"))

	// A grant authorized before the password change is refused even if it was not revoked.
	stale := s.token(t, user.ID, "cards:read")
	require.Equal(t, http.StatusOK, postMCP(t, s.url, stale).StatusCode)
	require.NoError(t, s.db.Model(&models.User{}).Where("id = ?", user.ID).
		Update("password_changed_at", time.Now().Add(time.Second)).Error)
	resp = postMCP(t, s.url, stale)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	assert.Equal(t, wantMCPInvalidTokenHdr, resp.Header.Get("WWW-Authenticate"))
}

// Review Focus 8 against the database.
func TestMCPDB_DuplicateTexts(t *testing.T) {
	s := newDBStack(t)
	user, other := s.user(t, "Dup"), s.user(t, "Sharer")
	merchant := s.merchant(t, "Test Shop")
	active := s.card(t, user, merchant, "TEST-DUP-ACTIVE")
	deleted := s.card(t, user, merchant, "TEST-DUP-DELETED")
	require.NoError(t, s.db.Delete(deleted).Error)
	shared := s.card(t, other, merchant, "TEST-DUP-SHARED")
	require.NoError(t, s.db.Create(&models.CardShare{CardID: shared.ID, SharedWithID: user.ID}).Error)

	session, rt := connectMCP(t, s.url, s.token(t, user.ID, "cards:read cards:write"))

	for _, number := range []string{active.CardNumber, deleted.CardNumber} {
		res := callTool(t, session, "create_card", map[string]any{"merchant_id": merchant.ID.String(), "card_number": number})
		assert.True(t, res.IsError, number)
		assert.Equal(t, msgDuplicate, resultText(t, res), number)
	}
	res := callTool(t, session, "create_card", map[string]any{"merchant_id": merchant.ID.String(), "card_number": shared.CardNumber})
	require.False(t, res.IsError, resultText(t, res))

	var count int64
	require.NoError(t, s.db.Model(&models.Card{}).Where("user_id = ? AND card_number = ?", user.ID, shared.CardNumber).Count(&count).Error)
	assert.Equal(t, int64(1), count, "shared duplicate is created")

	all := rt.responses()
	for _, leak := range []string{"TEST-DUP", active.ID.String(), deleted.ID.String(), shared.ID.String(), "Sharer", other.Email} {
		assert.NotContains(t, all, leak)
	}
}

// The 11th create_card within an hour is rejected and creates nothing.
func TestMCPDB_CreateCardLimit(t *testing.T) {
	s := newDBStack(t)
	user := s.user(t, "Limit")
	session, _ := connectMCP(t, s.url, s.token(t, user.ID, "cards:read cards:write"))

	for i := range createCardLimit {
		res := callTool(t, session, "create_card", map[string]any{"merchant_name": "Test Limit Shop", "card_number": "TEST-LIMIT-" + uuid.NewString()})
		require.False(t, res.IsError, "call %d: %s", i+1, resultText(t, res))
	}
	res := callTool(t, session, "create_card", map[string]any{"merchant_name": "Test Limit Shop", "card_number": "TEST-LIMIT-11"})
	assert.True(t, res.IsError)
	assert.Equal(t, msgRateLimited, resultText(t, res))

	var cards, calls int64
	require.NoError(t, s.db.Model(&models.Card{}).Where("user_id = ?", user.ID).Count(&cards).Error)
	require.NoError(t, s.db.Model(&models.MCPToolCall{}).Where("user_id = ?", user.ID).Count(&calls).Error)
	assert.Equal(t, int64(createCardLimit), cards)
	assert.Equal(t, int64(createCardLimit+1), calls)
}

// All fields of a card are writable but never come back, and changing the
// number is limited like creating.
func TestMCPDB_CardFieldsAreWrittenNotReturned(t *testing.T) {
	logs := captureLogs(t)
	s := newDBStack(t)
	user := s.user(t, "Fields")
	session, rt := connectMCP(t, s.url, s.token(t, user.ID, "cards:read cards:write"))

	created := structured(t, callTool(t, session, "create_card", map[string]any{
		"merchant_name": "Test Fields Shop", "card_number": secretNumber, "notes": secretNotes, "barcode_type": "QR",
	}))
	assert.Equal(t, true, created["has_notes"])
	var stored models.Card
	require.NoError(t, s.db.First(&stored, "id = ?", created["id"]).Error)
	assert.Equal(t, []string{secretNumber, secretNotes, "QR"}, []string{stored.CardNumber, stored.Notes, stored.BarcodeType})

	s.card(t, user, s.merchant(t, "Test Shop"), secretNumber+"-TAKEN")
	update := func(args map[string]any) *sdk.CallToolResult {
		args["card_id"] = created["id"]
		return callTool(t, session, "update_card", args)
	}
	assert.Equal(t, "Diese Karte existiert bereits. Bitte in savvy prüfen.",
		resultText(t, update(map[string]any{"card_number": secretNumber + "-TAKEN"})))
	updated := structured(t, update(map[string]any{"card_number": secretNumber + "-NEW", "notes": "", "barcode_type": "EAN13"}))
	assert.Equal(t, false, updated["has_notes"])
	require.NoError(t, s.db.First(&stored, "id = ?", created["id"]).Error)
	assert.Equal(t, []string{secretNumber + "-NEW", "", "EAN13"}, []string{stored.CardNumber, stored.Notes, stored.BarcodeType})

	for range createCardLimit - 2 {
		structured(t, update(map[string]any{"card_number": secretNumber + "-NEW"}))
	}
	assert.Equal(t, "Zu viele geänderte Nummern oder Codes in kurzer Zeit. Bitte später erneut versuchen.",
		resultText(t, update(map[string]any{"card_number": secretNumber + "-LAST"})))
	structured(t, update(map[string]any{"program": "Gold"}))

	for _, secret := range []string{secretNumber, secretNotes, user.Email} {
		assert.NotContains(t, rt.responses(), secret)
		assert.NotContains(t, logs.String(), secret)
	}
}

// sessionCookie logs the user in the way the login handlers do.
func sessionCookie(t *testing.T, userID uuid.UUID) *http.Cookie {
	t.Helper()
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", http.NoBody), rec)
	_, err := middleware.CreateUserSession(c, userID.String())
	require.NoError(t, err)
	var cookie *http.Cookie
	for _, ck := range rec.Result().Cookies() {
		if ck.Name == "session" && ck.MaxAge >= 0 {
			cookie = ck
		}
	}
	require.NotNil(t, cookie)
	return cookie
}

// TestOAuthFlow_EndToEnd runs the whole agent login against the routed server:
// register, authorize with a session, consent decision, code exchange, a tool
// call over MCP and a refresh.
func TestOAuthFlow_EndToEnd(t *testing.T) {
	s := newDBStack(t)
	user := s.user(t, "Flow")
	card := s.card(t, user, s.merchant(t, "Test Flow Shop"), secretNumber)
	base, err := url.Parse(s.url)
	require.NoError(t, err)

	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	jar.SetCookies(base, []*http.Cookie{sessionCookie(t, user.ID)})
	browser := &http.Client{Jar: jar, Timeout: mcpTestTimeout, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	ctx := context.Background()
	type reply struct {
		StatusCode int
		Header     http.Header
		Body       []byte
	}
	do := func(client *http.Client, req *http.Request) reply {
		t.Helper()
		resp, err := client.Do(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return reply{StatusCode: resp.StatusCode, Header: resp.Header, Body: body}
	}
	decode := func(r reply, v any) {
		t.Helper()
		require.NoError(t, json.Unmarshal(r.Body, v))
	}

	// 1. Dynamic client registration.
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, s.url+"/oauth/register",
		strings.NewReader(`{"redirect_uris":["`+testRedirectURI+`"],"client_name":"E2E Agent"}`))
	req.Header.Set("Content-Type", "application/json")
	resp := do(browser, req)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	var registered struct {
		ClientID string `json:"client_id"`
	}
	decode(resp, &registered)

	// 2. Authorization request with the browser session: on to the consent page.
	verifier, challenge := pkce()
	params := url.Values{
		"response_type": {"code"}, "client_id": {registered.ClientID}, "redirect_uri": {testRedirectURI},
		"scope": {"cards:read cards:write"}, "state": {"st4te"},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"},
	}
	req, _ = http.NewRequestWithContext(ctx, http.MethodGet, s.url+"/oauth/authorize?"+params.Encode(), http.NoBody)
	resp = do(browser, req)
	require.Equal(t, http.StatusFound, resp.StatusCode)
	assert.True(t, strings.HasPrefix(resp.Header.Get("Location"), "/connect?"), resp.Header.Get("Location"))

	// 3. Consent page data; this also hands out the CSRF token.
	req, _ = http.NewRequestWithContext(ctx, http.MethodGet, s.url+"/api/v1/oauth/authorize/info?"+params.Encode(), http.NoBody)
	resp = do(browser, req)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var info struct {
		AccountID string `json:"account_id"`
	}
	decode(resp, &info)
	require.Equal(t, user.ID.String(), info.AccountID)
	var csrf string
	for _, ck := range jar.Cookies(base) {
		if ck.Name == middleware.CSRFCookieName {
			csrf = ck.Value
		}
	}
	require.NotEmpty(t, csrf)

	// 4. Decision: approve read and write.
	decision := map[string]any{"approve": true, "access": "write", "account_id": info.AccountID}
	for k := range params {
		decision[k] = params.Get(k)
	}
	body, err := json.Marshal(decision)
	require.NoError(t, err)
	req, _ = http.NewRequestWithContext(ctx, http.MethodPost, s.url+"/api/v1/oauth/authorize/decision", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(middleware.CSRFHeaderName, csrf)
	resp = do(browser, req)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var redirect struct {
		RedirectTo string `json:"redirect_to"`
	}
	decode(resp, &redirect)
	back, err := url.Parse(redirect.RedirectTo)
	require.NoError(t, err)
	assert.Equal(t, "st4te", back.Query().Get("state"))
	code := back.Query().Get("code")
	require.NotEmpty(t, code)

	// 5. Code exchange (no session, no CSRF).
	tokenRequest := func(form url.Values) map[string]any {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, s.url+"/oauth/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r := do(&http.Client{Timeout: mcpTestTimeout}, req) // no cookies
		require.Equal(t, http.StatusOK, r.StatusCode, string(r.Body))
		var out map[string]any
		decode(r, &out)
		return out
	}
	tokens := tokenRequest(url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {testRedirectURI},
		"client_id": {registered.ClientID}, "code_verifier": {verifier},
	})
	assert.Equal(t, "cards:read cards:write", tokens["scope"])
	access, _ := tokens["access_token"].(string)
	refresh, _ := tokens["refresh_token"].(string)
	require.NotEmpty(t, access)
	require.NotEmpty(t, refresh)

	// 6. list_cards over MCP with the access token.
	session, rt := connectMCP(t, s.url, access)
	res := callTool(t, session, "list_cards", map[string]any{})
	require.False(t, res.IsError, resultText(t, res))
	cards := res.StructuredContent.(map[string]any)["cards"].([]any)
	require.Len(t, cards, 1)
	assert.Equal(t, card.ID.String(), cards[0].(map[string]any)["id"])
	assert.NotContains(t, rt.responses(), secretNumber)
	assert.NotContains(t, rt.responses(), secretNotes)

	// 7. Refresh: the new access token works, the old one is gone.
	refreshed := tokenRequest(url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {registered.ClientID},
	})
	newAccess, _ := refreshed["access_token"].(string)
	require.NotEmpty(t, newAccess)
	assert.NotEqual(t, access, newAccess)
	assert.NotEqual(t, refresh, refreshed["refresh_token"])

	session, _ = connectMCP(t, s.url, newAccess)
	res = callTool(t, session, "list_cards", map[string]any{})
	require.False(t, res.IsError, resultText(t, res))
	assert.Equal(t, http.StatusUnauthorized, postMCP(t, s.url, access).StatusCode)
}
