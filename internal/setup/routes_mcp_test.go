package setup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/sessions"
	"github.com/labstack/echo/v5"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"golang.org/x/time/rate"

	"savvy/internal/config"
	"savvy/internal/mcp"
	"savvy/internal/middleware"
	"savvy/internal/mocks"
	"savvy/internal/models"
	"savvy/internal/repository"
	"savvy/internal/services"
)

const (
	testIssuer             = "https://savvy.test"
	wantMCPAuthHdr         = `Bearer resource_metadata="https://savvy.test/.well-known/oauth-protected-resource/mcp"`
	wantMCPInvalidTokenHdr = `Bearer error="invalid_token", resource_metadata="https://savvy.test/.well-known/oauth-protected-resource/mcp"`
	secretNumber           = "4711-0815-SECRET"
	secretNotes            = "PIN 9876 hidden note"
	msgDuplicate           = "Diese Karte existiert bereits. Bitte in savvy prüfen."
	msgRateLimited         = "Zu viele neue Karten in kurzer Zeit. Bitte später erneut versuchen."
	readToken              = "read-token"
	writeToken             = "write-token"
	noScopeToken           = "no-scope-token"
	mcpTestTimeout         = 10 * time.Second
	createCardLimit        = 10
)

// recordingTransport adds the bearer token and keeps every response (headers
// and body), so tests can scan all of it.
type recordingTransport struct {
	token string
	mu    sync.Mutex
	seen  bytes.Buffer
}

func (rt *recordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	if rt.token != "" {
		req.Header.Set("Authorization", "Bearer "+rt.token)
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return nil, err
	}
	rt.mu.Lock()
	for k, v := range resp.Header {
		rt.seen.WriteString(k + ": " + strings.Join(v, ",") + "\n")
	}
	rt.seen.Write(body)
	rt.seen.WriteString("\n")
	rt.mu.Unlock()
	resp.Body = io.NopCloser(bytes.NewReader(body))
	return resp, nil
}

func (rt *recordingTransport) responses() string {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.seen.String()
}

// mcpServer runs the production RegisterRoutes with MCP on behind a real HTTP server.
func mcpServer(t *testing.T, enableCards bool, container *services.Container, toolCalls repository.MCPToolCallRepository) string {
	t.Helper()
	user := middleware.NewUserRateLimiter(1000, 1000)
	t.Cleanup(user.Shutdown)
	return mcpServerWithLimits(t, enableCards, container, toolCalls, &RateLimiters{
		Global: middleware.NewIPRateLimiter(1000, 1000),
		Auth:   middleware.NewIPRateLimiter(1000, 1000),
		User:   user,
	})
}

func mcpServerWithLimits(t *testing.T, enableCards bool, container *services.Container, toolCalls repository.MCPToolCallRepository, limits *RateLimiters) string {
	t.Helper()
	previous := middleware.Store
	store := sessions.NewCookieStore([]byte("test-secret-key-32chars-minimum"))
	store.Options = &sessions.Options{Path: "/", MaxAge: 86400, HttpOnly: true}
	middleware.Store = store
	t.Cleanup(func() { middleware.Store = previous })

	e := echo.New()
	RegisterRoutes(&RouteConfig{
		Echo: e,
		// Vouchers and gift cards are on when the test provides their service.
		Config: &config.Config{
			Environment: "production", EnableMCP: true, EnableCards: enableCards,
			EnableVouchers: container.VoucherService != nil, EnableGiftCards: container.GiftCardService != nil,
		},
		ServiceContainer: container,
		RateLimiters:     limits,
		MCPToolCalls:     services.NewMCPToolCallService(toolCalls),
	})
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	return srv.URL
}

func connectMCP(t *testing.T, baseURL, token string) (*sdk.ClientSession, *recordingTransport) {
	t.Helper()
	rt := &recordingTransport{token: token}
	client := sdk.NewClient(&sdk.Implementation{Name: "savvy-test", Version: "1"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), mcpTestTimeout)
	defer cancel()
	session, err := client.Connect(ctx, &sdk.StreamableClientTransport{
		Endpoint:             baseURL + "/mcp",
		HTTPClient:           &http.Client{Transport: rt, Timeout: mcpTestTimeout},
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })
	return session, rt
}

func callTool(t *testing.T, session *sdk.ClientSession, name string, args map[string]any) *sdk.CallToolResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), mcpTestTimeout)
	defer cancel()
	res, err := session.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err)
	return res
}

func resultText(t *testing.T, res *sdk.CallToolResult) string {
	t.Helper()
	require.Len(t, res.Content, 1)
	text, ok := res.Content[0].(*sdk.TextContent)
	require.True(t, ok)
	return text.Text
}

// captureLogs sends slog output to a buffer for the rest of the test.
func captureLogs(t *testing.T) *lockedBuffer {
	t.Helper()
	buf := &lockedBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// mockStack is the MCP endpoint over mocked services.
type mockStack struct {
	url    string
	userID uuid.UUID
	oauth  *mocks.MockOAuthServiceInterface
	cards  *mocks.MockCardServiceInterface
	authz  *mocks.MockAuthzServiceInterface
	calls  *mocks.MockMCPToolCallRepository
}

func newMockStack(t *testing.T, enableCards bool) *mockStack {
	t.Helper()
	return newMockStackWithLimits(t, enableCards, nil)
}

// newMockStackWithLimits uses the given rate limiters, or generous defaults when nil.
func newMockStackWithLimits(t *testing.T, enableCards bool, limits *RateLimiters) *mockStack {
	t.Helper()
	s := &mockStack{
		userID: uuid.New(),
		oauth:  mocks.NewMockOAuthServiceInterface(t),
		cards:  mocks.NewMockCardServiceInterface(t),
		authz:  mocks.NewMockAuthzServiceInterface(t),
		calls:  mocks.NewMockMCPToolCallRepository(t),
	}
	s.oauth.EXPECT().Issuer().Return(testIssuer).Maybe()
	exp := time.Now().Add(time.Hour)
	for token, scopes := range map[string][]string{
		readToken:    {services.ScopeCardsRead},
		writeToken:   {services.ScopeCardsRead, services.ScopeCardsWrite},
		noScopeToken: {},
	} {
		s.oauth.EXPECT().VerifyAccessToken(mock.Anything, token).
			Return(&services.TokenInfo{UserID: s.userID, Scopes: scopes, Expiration: exp}, nil).Maybe()
	}
	container := &services.Container{OAuthService: s.oauth, CardService: s.cards, AuthzService: s.authz}
	if limits == nil {
		s.url = mcpServer(t, enableCards, container, s.calls)
	} else {
		s.url = mcpServerWithLimits(t, enableCards, container, s.calls, limits)
	}
	return s
}

func (s *mockStack) ownCard() *models.Card {
	merchantID := uuid.New()
	return &models.Card{
		ID: uuid.New(), UserID: &s.userID, MerchantID: &merchantID, MerchantName: "Migros",
		Program: "Cumulus", CardNumber: secretNumber, BarcodeType: "CODE128", Status: "active", Notes: secretNotes,
		User: &models.User{ID: s.userID, FirstName: "Anna", LastName: "Muster", Email: "anna@example.com"},
	}
}

// mcpReply is a raw /mcp response, read and closed.
type mcpReply struct {
	StatusCode int
	Header     http.Header
	Body       string
}

func postMCP(t *testing.T, url, token string) mcpReply {
	t.Helper()
	return postMCPBody(t, url, token, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
}

// postMCPBody posts a raw body without MCP-Protocol-Version, so the SDK
// assumes 2025-03-26, the last version that allowed JSON-RPC batches.
func postMCPBody(t *testing.T, url, token, body string) mcpReply {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, url+"/mcp", strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return mcpReply{StatusCode: resp.StatusCode, Header: resp.Header, Body: string(raw)}
}

func TestMCP_UnauthorizedAnnouncesResourceMetadata(t *testing.T) {
	s := newMockStack(t, true)
	s.oauth.EXPECT().VerifyAccessToken(mock.Anything, "bad-token").
		Return(nil, errors.Join(services.ErrOAuthInvalidToken, errors.New("revoked"))).Once()

	// RFC 6750 section 3.1: only a request that carried a token gets an error code.
	for name, tc := range map[string]struct{ token, header string }{
		"no token":  {"", wantMCPAuthHdr},
		"bad token": {"bad-token", wantMCPInvalidTokenHdr},
	} {
		t.Run(name, func(t *testing.T) {
			resp := postMCP(t, s.url, tc.token)

			assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
			assert.Equal(t, tc.header, resp.Header.Get("WWW-Authenticate"))
		})
	}
}

func TestMCP_VerifyInfrastructureErrorHidesDetail(t *testing.T) {
	s := newMockStack(t, true)
	s.oauth.EXPECT().VerifyAccessToken(mock.Anything, "any-token").
		Return(nil, errors.New("dial tcp 10.0.0.5:5432: connection refused")).Once()

	resp := postMCP(t, s.url, "any-token")

	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	assert.NotContains(t, resp.Body, "10.0.0.5")
	assert.NotContains(t, resp.Body, "connection refused")
}

func TestMCP_NoSessionOrCSRFNeeded(t *testing.T) {
	s := newMockStack(t, true)
	session, _ := connectMCP(t, s.url, readToken)

	tools, err := session.ListTools(context.Background(), nil)

	require.NoError(t, err)
	assert.Len(t, tools.Tools, 4)

	// A bare stateless request with only the bearer token is served too.
	assert.Equal(t, http.StatusOK, postMCP(t, s.url, readToken).StatusCode)
}

func TestMCP_ToolSchemas(t *testing.T) {
	s := newMockStack(t, true)
	session, _ := connectMCP(t, s.url, readToken)

	tools, err := session.ListTools(context.Background(), nil)
	require.NoError(t, err)

	byName := map[string]*sdk.Tool{}
	for _, tool := range tools.Tools {
		byName[tool.Name] = tool
	}
	require.ElementsMatch(t, []string{"list_cards", "get_card", "create_card", "update_card"}, keys(byName))

	inputProps := func(name string) map[string]any {
		schema, ok := byName[name].InputSchema.(map[string]any)
		require.True(t, ok)
		props, _ := schema["properties"].(map[string]any)
		return props
	}
	for _, name := range []string{"create_card", "update_card"} {
		for _, field := range []string{"merchant_id", "merchant_name", "program", "status", "card_number", "barcode_type", "notes"} {
			assert.Contains(t, inputProps(name), field, name)
		}
	}

	// update_card replaces values, so it is not "additive only".
	require.NotNil(t, byName["update_card"].Annotations.DestructiveHint)
	assert.True(t, *byName["update_card"].Annotations.DestructiveHint)
	require.NotNil(t, byName["create_card"].Annotations.DestructiveHint)
	assert.False(t, *byName["create_card"].Annotations.DestructiveHint)

	for _, name := range []string{"get_card", "create_card", "update_card"} {
		schema, ok := byName[name].OutputSchema.(map[string]any)
		require.True(t, ok, name)
		props, _ := schema["properties"].(map[string]any)
		for _, forbidden := range []string{"card_number", "notes", "barcode_type", "pin"} {
			assert.NotContains(t, props, forbidden, name)
		}
		assert.Contains(t, props, "has_notes", name)
	}
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestMCP_NoToolsWhenCardsDisabled(t *testing.T) {
	s := newMockStack(t, false)
	session, _ := connectMCP(t, s.url, writeToken)

	tools, err := session.ListTools(context.Background(), nil)

	require.NoError(t, err)
	assert.Empty(t, tools.Tools)

	ctx, cancel := context.WithTimeout(context.Background(), mcpTestTimeout)
	defer cancel()
	_, err = session.CallTool(ctx, &sdk.CallToolParams{Name: "list_cards", Arguments: map[string]any{}})
	assert.Error(t, err, "unknown tool is a protocol error")
}

// Review Focus 7: with cards:read, create_card and update_card fail as tool errors.
func TestMCP_ScopeEnforcement(t *testing.T) {
	s := newMockStack(t, true)
	card := s.ownCard()
	s.cards.EXPECT().ListForUser(mock.Anything, s.userID, 0, 0).
		Return(&repository.PaginatedResult[models.Card]{Items: []models.Card{*card}}, nil).Once()
	// Harmless fallbacks, so a missing scope check fails the asserts below
	// instead of hanging on an unexpected mock call in the server goroutine.
	s.cards.EXPECT().CreateForUser(mock.Anything, mock.Anything, mock.Anything).
		Return(&services.CardCreateResult{Card: card}, nil).Maybe()
	s.cards.EXPECT().UpdateForUser(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(&services.CardUpdateResult{Card: card, Permissions: ownerPerms()}, nil).Maybe()
	s.cards.EXPECT().GetForUser(mock.Anything, mock.Anything, mock.Anything).Return(card, ownerPerms(), nil).Maybe()
	s.calls.EXPECT().RecordAndCount(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(1, nil).Maybe()

	read, _ := connectMCP(t, s.url, readToken)

	res := callTool(t, read, "list_cards", map[string]any{})
	require.False(t, res.IsError, resultText(t, res))

	res = callTool(t, read, "create_card", map[string]any{"merchant_name": "Shop", "card_number": "123"})
	assert.True(t, res.IsError)
	assert.Contains(t, resultText(t, res), "cards:write")

	res = callTool(t, read, "update_card", map[string]any{"card_id": card.ID.String(), "program": "x"})
	assert.True(t, res.IsError)
	assert.Contains(t, resultText(t, res), "cards:write")

	none, _ := connectMCP(t, s.url, noScopeToken)
	for tool, args := range map[string]map[string]any{
		"list_cards": {},
		"get_card":   {"card_id": card.ID.String()},
	} {
		res = callTool(t, none, tool, args)
		assert.True(t, res.IsError, tool)
		assert.Contains(t, resultText(t, res), "cards:read", tool)
	}

	s.cards.AssertNotCalled(t, "CreateForUser", mock.Anything, mock.Anything, mock.Anything)
	s.cards.AssertNotCalled(t, "UpdateForUser", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	s.cards.AssertNotCalled(t, "GetForUser", mock.Anything, mock.Anything, mock.Anything)
	s.calls.AssertNotCalled(t, "RecordAndCount", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	s.cards.AssertNumberOfCalls(t, "ListForUser", 1)
}

func TestMCP_ListAndGetUseAllowList(t *testing.T) {
	s := newMockStack(t, true)
	own := s.ownCard()
	// The merchant was renamed after the card was saved: its record wins.
	own.MerchantName = "Migros (old name)"
	own.Merchant = &models.Merchant{ID: *own.MerchantID, Name: "Migros"}
	ownerID := uuid.New()
	shared := &models.Card{
		ID: uuid.New(), UserID: &ownerID, MerchantName: "Coop", CardNumber: secretNumber + "-2", Status: "inactive",
		User: &models.User{ID: ownerID, FirstName: "Ben", LastName: "Besitzer", Email: "ben@example.com"},
	}
	sharedPerms := &services.ResourcePermissions{CanView: true, CanDelete: true}
	s.cards.EXPECT().ListForUser(mock.Anything, s.userID, 0, 0).
		Return(&repository.PaginatedResult[models.Card]{Items: []models.Card{*own, *shared}}, nil).Once()
	s.cards.EXPECT().GetForUser(mock.Anything, s.userID, shared.ID).Return(shared, sharedPerms, nil).Once()
	s.authz.EXPECT().SharedCardPermissions(mock.Anything, s.userID).
		Return(map[uuid.UUID]*services.ResourcePermissions{shared.ID: sharedPerms}, nil).Once()

	session, rt := connectMCP(t, s.url, readToken)

	res := callTool(t, session, "list_cards", map[string]any{})
	require.False(t, res.IsError, resultText(t, res))
	list, ok := res.StructuredContent.(map[string]any)
	require.True(t, ok)
	cards, _ := list["cards"].([]any)
	require.Len(t, cards, 2)
	first := cards[0].(map[string]any)
	assert.Equal(t, own.ID.String(), first["id"])
	assert.Equal(t, map[string]any{"id": own.MerchantID.String(), "name": "Migros"}, first["merchant"])
	assert.Equal(t, "Cumulus", first["program"])
	assert.Equal(t, "active", first["status"])
	assert.Equal(t, map[string]any{"name": "Anna Muster"}, first["owner"])
	assert.Equal(t, map[string]any{"can_edit": true, "can_delete": true, "is_owner": true}, first["permissions"])
	assert.Equal(t, true, first["has_notes"])
	second := cards[1].(map[string]any)
	assert.Equal(t, map[string]any{"can_edit": false, "can_delete": true, "is_owner": false}, second["permissions"])
	assert.Equal(t, map[string]any{"name": "Coop"}, second["merchant"])
	assert.Equal(t, false, second["has_notes"])

	res = callTool(t, session, "get_card", map[string]any{"card_id": shared.ID.String()})
	require.False(t, res.IsError, resultText(t, res))
	assert.Equal(t, shared.ID.String(), res.StructuredContent.(map[string]any)["id"])

	res = callTool(t, session, "get_card", map[string]any{"card_id": "not-a-uuid"})
	assert.True(t, res.IsError)

	all := rt.responses()
	assert.NotContains(t, all, secretNumber)
	assert.NotContains(t, all, secretNotes)
	assert.NotContains(t, all, "anna@example.com")
	assert.NotContains(t, all, "ben@example.com")
}

// Review Focus 4: a shared card without can_edit cannot be updated.
func TestMCP_UpdateSharedCardWithoutEditFails(t *testing.T) {
	s := newMockStack(t, true)
	cardID := uuid.New()
	s.cards.EXPECT().UpdateForUser(mock.Anything, s.userID, cardID, mock.Anything).Return(nil, services.ErrForbidden).Once()

	session, _ := connectMCP(t, s.url, writeToken)
	res := callTool(t, session, "update_card", map[string]any{"card_id": cardID.String(), "status": "inactive"})

	assert.True(t, res.IsError)
	assert.Equal(t, "Karte nicht gefunden oder keine Berechtigung.", resultText(t, res))
}

func TestMCP_UpdateKeepsOmittedFields(t *testing.T) {
	s := newMockStack(t, true)
	card := s.ownCard()
	s.cards.EXPECT().UpdateForUser(mock.Anything, s.userID, card.ID, mock.MatchedBy(func(in services.CardUpdateInput) bool {
		return in.MerchantID == nil && in.NewMerchantName == nil && in.Program == nil &&
			in.Status != nil && *in.Status == "inactive" &&
			in.CardNumber == nil && in.Notes == nil && in.BarcodeType == nil
	})).Return(&services.CardUpdateResult{Card: card, Permissions: &services.ResourcePermissions{CanEdit: true, IsOwner: true}}, nil).Once()
	s.cards.EXPECT().UpdateForUser(mock.Anything, s.userID, card.ID, mock.MatchedBy(func(in services.CardUpdateInput) bool {
		return in.MerchantID == nil && in.NewMerchantName != nil && *in.NewMerchantName == "Neu" &&
			in.Program != nil && *in.Program == "" && in.Status == nil
	})).Return(&services.CardUpdateResult{Card: card, Permissions: &services.ResourcePermissions{CanEdit: true, IsOwner: true}}, nil).Once()

	session, rt := connectMCP(t, s.url, writeToken)

	res := callTool(t, session, "update_card", map[string]any{"card_id": card.ID.String(), "status": "inactive"})
	require.False(t, res.IsError, resultText(t, res))
	res = callTool(t, session, "update_card", map[string]any{"card_id": card.ID.String(), "merchant_name": "  Neu ", "program": "  "})
	require.False(t, res.IsError, resultText(t, res))

	// Unknown parameters are rejected by the schema.
	res = callTool(t, session, "update_card", map[string]any{"card_id": card.ID.String(), "pin": secretNotes})
	assert.True(t, res.IsError)
	res = callTool(t, session, "update_card", map[string]any{"card_id": card.ID.String(), "barcode_type": secretNumber})
	assert.True(t, res.IsError)
	res = callTool(t, session, "update_card", map[string]any{"card_id": card.ID.String(), "card_number": " "})
	assert.Equal(t, "card_number darf nicht leer sein.", resultText(t, res))
	res = callTool(t, session, "update_card", map[string]any{"card_id": card.ID.String(), "merchant_id": uuid.NewString(), "merchant_name": "x"})
	assert.True(t, res.IsError)
	res = callTool(t, session, "update_card", map[string]any{"card_id": card.ID.String(), "status": secretNumber})
	assert.True(t, res.IsError)

	all := rt.responses()
	assert.NotContains(t, all, secretNumber)
	assert.NotContains(t, all, secretNotes)
}

// Review Focus 6: no response and no log line carries the number or notes,
// including every error path.
func TestMCP_NoNumberOrNotesAnywhere(t *testing.T) {
	logs := captureLogs(t)
	s := newMockStack(t, true)
	card := s.ownCard()
	s.calls.EXPECT().RecordAndCount(mock.Anything, s.userID, "create_card", mock.Anything, time.Hour).Return(1, nil)

	s.cards.EXPECT().CreateForUser(mock.Anything, s.userID, mock.MatchedBy(func(in services.CardCreateInput) bool {
		return in.CardNumber == secretNumber && in.Notes == nil && in.BarcodeType == nil
	})).Return(&services.CardCreateResult{Card: card}, nil).Once()
	s.cards.EXPECT().CreateForUser(mock.Anything, s.userID, mock.MatchedBy(func(in services.CardCreateInput) bool {
		return in.CardNumber == secretNumber+"-dup"
	})).Return(nil, &services.DuplicateCardError{ExistingID: card.ID, MerchantName: "Migros", CardNumber: secretNumber, Message: "A card with this number already exists"}).Once()
	s.cards.EXPECT().CreateForUser(mock.Anything, s.userID, mock.MatchedBy(func(in services.CardCreateInput) bool {
		return in.CardNumber == secretNumber+"-err"
	})).Return(nil, &services.ServerError{Message: "Failed to create card", Err: errors.New("pq: key " + secretNumber + " " + secretNotes)}).Once()
	s.cards.EXPECT().CreateForUser(mock.Anything, s.userID, mock.MatchedBy(func(in services.CardCreateInput) bool {
		return in.CardNumber == secretNumber+"-long"
	})).Return(nil, &services.ValidationError{Code: "field_too_long", Message: "card_number exceeds maximum length of 255 characters"}).Once()
	s.cards.EXPECT().GetForUser(mock.Anything, s.userID, card.ID).Return(card, ownerPerms(), nil).Once()
	s.cards.EXPECT().ListForUser(mock.Anything, s.userID, 0, 0).
		Return(&repository.PaginatedResult[models.Card]{Items: []models.Card{*card}}, nil).Once()
	s.cards.EXPECT().UpdateForUser(mock.Anything, s.userID, card.ID, mock.Anything).
		Return(&services.CardUpdateResult{Card: card, Permissions: ownerPerms()}, nil).Once()

	session, rt := connectMCP(t, s.url, writeToken)

	ok := callTool(t, session, "create_card", map[string]any{"merchant_name": "Migros", "card_number": secretNumber, "program": "Cumulus"})
	require.False(t, ok.IsError, resultText(t, ok))
	assert.Equal(t, card.ID.String(), ok.StructuredContent.(map[string]any)["id"])
	for _, number := range []string{secretNumber + "-dup", secretNumber + "-err", secretNumber + "-long"} {
		res := callTool(t, session, "create_card", map[string]any{"merchant_name": "Migros", "card_number": number})
		assert.True(t, res.IsError, number)
	}
	// Schema errors quote the offending value; they are replaced by a neutral text.
	res := callTool(t, session, "create_card", map[string]any{"merchant_name": "Migros", "card_number": 4711081599})
	assert.True(t, res.IsError)
	assert.Equal(t, "Ungültige Parameter. Bitte das Eingabeschema des Tools prüfen.", resultText(t, res))
	res = callTool(t, session, "create_card", map[string]any{"merchant_name": "Migros", "card_number": "1", "pin": secretNotes})
	assert.True(t, res.IsError)
	assert.Equal(t, "Ungültige Parameter. Bitte das Eingabeschema des Tools prüfen.", resultText(t, res))
	callTool(t, session, "get_card", map[string]any{"card_id": card.ID.String()})
	callTool(t, session, "list_cards", map[string]any{})
	callTool(t, session, "update_card", map[string]any{"card_id": card.ID.String(), "program": "Neu"})

	all := rt.responses()
	for _, secret := range []string{secretNumber, secretNotes, "4711081599", "pq: key"} {
		assert.NotContains(t, all, secret)
		assert.NotContains(t, logs.String(), secret)
	}
	assert.Contains(t, logs.String(), "outcome=ok")
	assert.Contains(t, logs.String(), "outcome=duplicate")
}

func ownerPerms() *services.ResourcePermissions {
	return &services.ResourcePermissions{CanView: true, CanEdit: true, CanDelete: true, IsOwner: true}
}

// Review Focus 8: active and deleted duplicates read the same; a shared
// duplicate creates the card without any hint.
func TestMCP_DuplicateTexts(t *testing.T) {
	s := newMockStack(t, true)
	s.calls.EXPECT().RecordAndCount(mock.Anything, s.userID, "create_card", mock.Anything, time.Hour).Return(1, nil)
	existing := uuid.New()
	s.cards.EXPECT().CreateForUser(mock.Anything, s.userID, mock.MatchedBy(func(in services.CardCreateInput) bool { return in.CardNumber == "ACTIVE" })).
		Return(nil, &services.DuplicateCardError{ExistingID: existing, MerchantName: "Migros", CardNumber: "ACTIVE", Message: "A card with this number already exists"}).Once()
	s.cards.EXPECT().CreateForUser(mock.Anything, s.userID, mock.MatchedBy(func(in services.CardCreateInput) bool { return in.CardNumber == "DELETED" })).
		Return(nil, &services.DuplicateCardError{Deleted: true, ExistingID: existing, MerchantName: "Migros", CardNumber: "DELETED", Message: "A soft-deleted card with this number exists and can be restored"}).Once()
	created := s.ownCard()
	otherOwner := uuid.New()
	s.cards.EXPECT().CreateForUser(mock.Anything, s.userID, mock.MatchedBy(func(in services.CardCreateInput) bool { return in.CardNumber == "SHARED" })).
		Return(&services.CardCreateResult{Card: created, SharedDuplicate: &models.Card{ID: existing, UserID: &otherOwner, User: &models.User{FirstName: "Other"}}}, nil).Once()

	session, rt := connectMCP(t, s.url, writeToken)

	for _, number := range []string{"ACTIVE", "DELETED"} {
		res := callTool(t, session, "create_card", map[string]any{"merchant_name": "Migros", "card_number": number})
		assert.True(t, res.IsError, number)
		assert.Equal(t, msgDuplicate, resultText(t, res), number)
	}
	res := callTool(t, session, "create_card", map[string]any{"merchant_name": "Migros", "card_number": "SHARED"})
	require.False(t, res.IsError, resultText(t, res))
	assert.Equal(t, created.ID.String(), res.StructuredContent.(map[string]any)["id"])

	all := rt.responses()
	assert.NotContains(t, all, existing.String())
	assert.NotContains(t, all, "Other")
	assert.NotContains(t, all, "restore")
	assert.NotContains(t, strings.ToLower(all), "shared")
}

// The 11th create_card call within the window is rejected before the service.
func TestMCP_CreateCardRateLimit(t *testing.T) {
	s := newMockStack(t, true)
	var mu sync.Mutex
	count := int64(0)
	s.calls.EXPECT().RecordAndCount(mock.Anything, s.userID, "create_card", mock.Anything, time.Hour).
		RunAndReturn(func(context.Context, uuid.UUID, string, time.Time, time.Duration) (int64, error) {
			mu.Lock()
			defer mu.Unlock()
			count++
			return count, nil
		})
	s.cards.EXPECT().CreateForUser(mock.Anything, s.userID, mock.Anything).
		Return(&services.CardCreateResult{Card: s.ownCard()}, nil).Times(createCardLimit)

	session, _ := connectMCP(t, s.url, writeToken)

	for i := range createCardLimit {
		res := callTool(t, session, "create_card", map[string]any{"merchant_name": "Shop", "card_number": uuid.NewString()})
		require.False(t, res.IsError, "call %d: %s", i+1, resultText(t, res))
	}
	res := callTool(t, session, "create_card", map[string]any{"merchant_name": "Shop", "card_number": "eleven"})
	assert.True(t, res.IsError)
	assert.Equal(t, msgRateLimited, resultText(t, res))
	assert.Equal(t, mcp.LimitedCalls, createCardLimit)
}

func TestMCP_CreateCardCountsFailedCallsAndFailsClosed(t *testing.T) {
	s := newMockStack(t, true)
	s.calls.EXPECT().RecordAndCount(mock.Anything, s.userID, "create_card", mock.Anything, time.Hour).Return(1, nil).Once()
	s.calls.EXPECT().RecordAndCount(mock.Anything, s.userID, "create_card", mock.Anything, time.Hour).Return(0, errors.New("db down")).Once()

	session, _ := connectMCP(t, s.url, writeToken)

	// A rejected call (both merchant fields) is counted.
	res := callTool(t, session, "create_card", map[string]any{"merchant_id": uuid.NewString(), "merchant_name": "Shop", "card_number": "1"})
	assert.True(t, res.IsError)
	// Without a working counter nothing is created.
	res = callTool(t, session, "create_card", map[string]any{"merchant_name": "Shop", "card_number": "1"})
	assert.True(t, res.IsError)
	assert.Equal(t, "Interner Fehler. Bitte später erneut versuchen.", resultText(t, res))
}

func TestMCP_UpdateUnknownMerchantName(t *testing.T) {
	s := newMockStack(t, true)
	cardID := uuid.New()
	s.cards.EXPECT().UpdateForUser(mock.Anything, s.userID, cardID, mock.MatchedBy(func(in services.CardUpdateInput) bool {
		return in.NewMerchantName != nil && *in.NewMerchantName == "Nirgendwo"
	})).Return(nil, &services.ValidationError{Code: "invalid_merchant", Message: "Merchant not found", Err: services.ErrMerchantNotFound}).Once()

	session, _ := connectMCP(t, s.url, writeToken)
	res := callTool(t, session, "update_card", map[string]any{"card_id": cardID.String(), "merchant_name": "Nirgendwo"})

	assert.True(t, res.IsError)
	assert.Equal(t, "Händler nicht gefunden.", resultText(t, res))
}

func TestMCP_ListSharedCardErrors(t *testing.T) {
	ownerID := uuid.New()
	shared := models.Card{ID: uuid.New(), UserID: &ownerID, MerchantName: "Coop", Status: "active"}

	t.Run("share gone: card dropped", func(t *testing.T) {
		s := newMockStack(t, true)
		own := s.ownCard()
		s.cards.EXPECT().ListForUser(mock.Anything, s.userID, 0, 0).
			Return(&repository.PaginatedResult[models.Card]{Items: []models.Card{*own, shared}}, nil).Once()
		s.authz.EXPECT().SharedCardPermissions(mock.Anything, s.userID).
			Return(map[uuid.UUID]*services.ResourcePermissions{}, nil).Once()

		session, _ := connectMCP(t, s.url, readToken)
		res := callTool(t, session, "list_cards", map[string]any{})

		require.False(t, res.IsError, resultText(t, res))
		cards := res.StructuredContent.(map[string]any)["cards"].([]any)
		require.Len(t, cards, 1)
		assert.Equal(t, own.ID.String(), cards[0].(map[string]any)["id"])
	})

	t.Run("failed permission check: call fails", func(t *testing.T) {
		s := newMockStack(t, true)
		s.cards.EXPECT().ListForUser(mock.Anything, s.userID, 0, 0).
			Return(&repository.PaginatedResult[models.Card]{Items: []models.Card{shared}}, nil).Once()
		s.authz.EXPECT().SharedCardPermissions(mock.Anything, s.userID).
			Return(nil, errors.New("load shared card permissions: db down")).Once()

		session, _ := connectMCP(t, s.url, readToken)
		res := callTool(t, session, "list_cards", map[string]any{})

		assert.True(t, res.IsError)
		assert.Equal(t, "Interner Fehler. Bitte später erneut versuchen.", resultText(t, res))
	})
}

// The per-user limiter is keyed on the token's user, not the IP.
func TestMCP_PerUserRateLimit(t *testing.T) {
	user := middleware.NewUserRateLimiter(rate.Limit(0.0001), 2)
	t.Cleanup(user.Shutdown)
	s := newMockStackWithLimits(t, true, &RateLimiters{Global: middleware.NewIPRateLimiter(1000, 1000), User: user})
	s.oauth.EXPECT().VerifyAccessToken(mock.Anything, "other-user-token").
		Return(&services.TokenInfo{UserID: uuid.New(), Scopes: []string{services.ScopeCardsRead}, Expiration: time.Now().Add(time.Hour)}, nil)

	assert.Equal(t, http.StatusOK, postMCP(t, s.url, readToken).StatusCode)
	assert.Equal(t, http.StatusOK, postMCP(t, s.url, readToken).StatusCode)
	limited := postMCP(t, s.url, readToken)
	assert.Equal(t, http.StatusTooManyRequests, limited.StatusCode)
	assert.Equal(t, "Too Many Requests\n", limited.Body)
	assert.Equal(t, http.StatusOK, postMCP(t, s.url, "other-user-token").StatusCode)
}

// The global per-IP limiter runs before the bearer check.
func TestMCP_IPRateLimit(t *testing.T) {
	s := newMockStackWithLimits(t, true, &RateLimiters{Global: middleware.NewIPRateLimiter(rate.Limit(0.0001), 2)})

	assert.Equal(t, http.StatusUnauthorized, postMCP(t, s.url, "").StatusCode)
	assert.Equal(t, http.StatusUnauthorized, postMCP(t, s.url, "").StatusCode)
	assert.Equal(t, http.StatusTooManyRequests, postMCP(t, s.url, "").StatusCode)
}

// A JSON-RPC batch would run its calls concurrently on one rate-limit token.
func TestMCP_BatchRejected(t *testing.T) {
	s := newMockStack(t, true)
	s.cards.EXPECT().ListForUser(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(&repository.PaginatedResult[models.Card]{}, nil).Maybe()
	call := `{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"list_cards","arguments":{}}}`

	batch := postMCPBody(t, s.url, readToken, " \n["+fmt.Sprintf(call, 1)+","+fmt.Sprintf(call, 2)+"]")
	assert.Equal(t, http.StatusBadRequest, batch.StatusCode)
	assert.Equal(t, "Bad Request\n", batch.Body)
	s.cards.AssertNotCalled(t, "ListForUser", mock.Anything, mock.Anything, mock.Anything, mock.Anything)

	single := postMCPBody(t, s.url, readToken, fmt.Sprintf(call, 3))
	assert.Equal(t, http.StatusOK, single.StatusCode)
	assert.Contains(t, single.Body, `"cards":[]`)
	s.cards.AssertNumberOfCalls(t, "ListForUser", 1)
}

func TestMCP_BodyLimit(t *testing.T) {
	s := newMockStack(t, true)
	pad := strings.Repeat("x", 64<<10)

	reply := postMCPBody(t, s.url, readToken, `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"pad":"`+pad+`"}}}`)

	assert.Equal(t, http.StatusRequestEntityTooLarge, reply.StatusCode)
	assert.Equal(t, "Request Entity Too Large\n", reply.Body)
}
