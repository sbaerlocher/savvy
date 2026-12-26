package setup

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"savvy/internal/mocks"
	"savvy/internal/models"
	"savvy/internal/services"
)

const (
	secretCode = "VOUCHER-SECRET-77"
	secretPIN  = "8642-PIN"
	allScopes  = "cards:read cards:write vouchers:read vouchers:write gift_cards:read gift_cards:write"
)

func (s *dbStack) voucher(t *testing.T, owner *models.User, code string) *models.Voucher {
	t.Helper()
	v := &models.Voucher{
		UserID: &owner.ID, MerchantName: "Shop", Code: code, Type: "percentage", Value: 10, Currency: "CHF",
		ValidFrom: time.Now().AddDate(0, 0, -5), ValidUntil: time.Now().AddDate(0, 0, 5),
		UsageLimitType: "single_use", BarcodeType: "CODE128", Description: secretNotes,
	}
	require.NoError(t, s.db.Create(v).Error)
	return v
}

func (s *dbStack) giftCard(t *testing.T, owner *models.User, number string) *models.GiftCard {
	t.Helper()
	g := &models.GiftCard{
		UserID: &owner.ID, MerchantName: "Shop", CardNumber: number, PIN: secretPIN, Notes: secretNotes,
		InitialBalance: 100, CurrentBalance: 100, Currency: "CHF", BarcodeType: "CODE128",
	}
	require.NoError(t, s.db.Create(g).Error)
	return g
}

func structured(t *testing.T, res *sdk.CallToolResult) map[string]any {
	t.Helper()
	require.Len(t, res.Content, 1)
	require.False(t, res.IsError, resultText(t, res))
	out, ok := res.StructuredContent.(map[string]any)
	require.True(t, ok)
	return out
}

// number reads a JSON number, which the client decodes as json.Number or float64.
func number(t *testing.T, v any) float64 {
	t.Helper()
	f, err := strconv.ParseFloat(fmt.Sprint(v), 64)
	require.NoError(t, err)
	return f
}

// Every resource switch brings exactly its own tools. Every field can be written,
// and no output has a field that could carry a code, number, PIN or note out.
func TestMCP_VoucherAndGiftCardToolSchemas(t *testing.T) {
	voucherTools := []string{"list_vouchers", "get_voucher", "create_voucher", "update_voucher"}
	giftCardTools := []string{"list_gift_cards", "get_gift_card", "create_gift_card", "update_gift_card", "add_gift_card_balance"}
	for name, tt := range map[string]struct {
		vouchers, giftCards bool
		want                []string
		writable            []string
	}{
		"vouchers": {vouchers: true, want: voucherTools, writable: []string{
			"merchant_id", "merchant_name", "code", "type", "value", "currency", "min_purchase_amount",
			"valid_from", "valid_until", "usage_limit_type", "barcode_type", "description",
		}},
		"gift cards": {giftCards: true, want: giftCardTools, writable: []string{
			"merchant_id", "merchant_name", "card_number", "initial_balance", "currency", "expires_at",
			"pin", "barcode_type", "notes",
		}},
	} {
		t.Run(name, func(t *testing.T) {
			oauth := mocks.NewMockOAuthServiceInterface(t)
			oauth.EXPECT().Issuer().Return(testIssuer).Maybe()
			oauth.EXPECT().VerifyAccessToken(mock.Anything, readToken).
				Return(&services.TokenInfo{Expiration: time.Now().Add(time.Hour)}, nil)
			container := &services.Container{OAuthService: oauth}
			if tt.vouchers {
				container.VoucherService = mocks.NewMockVoucherServiceInterface(t)
			}
			if tt.giftCards {
				container.GiftCardService = mocks.NewMockGiftCardServiceInterface(t)
			}
			session, _ := connectMCP(t, mcpServer(t, false, container, mocks.NewMockMCPToolCallRepository(t)), readToken)

			tools, err := session.ListTools(context.Background(), nil)
			require.NoError(t, err)
			var got []string
			for _, tool := range tools.Tools {
				got = append(got, tool.Name)
				schema, ok := tool.OutputSchema.(map[string]any)
				require.True(t, ok, tool.Name)
				props, _ := schema["properties"].(map[string]any)
				for _, field := range []string{"vouchers", "gift_cards"} {
					if list, ok := props[field].(map[string]any); ok {
						props = list["items"].(map[string]any)["properties"].(map[string]any)
					}
				}
				require.Contains(t, props, "id", tool.Name)
				for _, forbidden := range []string{"code", "card_number", "pin", "notes", "description", "barcode_type", "transactions"} {
					assert.NotContains(t, props, forbidden, tool.Name)
				}
				input, ok := tool.InputSchema.(map[string]any)
				require.True(t, ok, tool.Name)
				inputProps, _ := input["properties"].(map[string]any)
				if strings.HasPrefix(tool.Name, "create_") || strings.HasPrefix(tool.Name, "update_") {
					for _, field := range tt.writable {
						assert.Contains(t, inputProps, field, tool.Name)
					}
				}
			}
			assert.ElementsMatch(t, tt.want, got)
		})
	}
}

func TestMCPDB_VoucherLifecycleLeaksNoCode(t *testing.T) {
	logs := captureLogs(t)
	s := newDBStack(t)
	user := s.user(t, "Voucher")
	shop := s.merchant(t, "Voucher Shop")
	session, rt := connectMCP(t, s.url, s.token(t, user.ID, allScopes))
	create := map[string]any{
		"merchant_id": shop.ID.String(), "code": secretCode, "type": "fixed_amount", "value": 15.5,
		"valid_from": "2020-01-01", "valid_until": "2020-12-31",
		"barcode_type": "QR", "description": secretNotes,
	}

	created := structured(t, callTool(t, session, "create_voucher", create))
	assert.Equal(t, map[string]any{"id": shop.ID.String(), "name": shop.Name}, created["merchant"])
	assert.Equal(t, "fixed_amount", created["type"])
	assert.InDelta(t, 15.5, number(t, created["value"]), 0.001)
	assert.Equal(t, "CHF", created["currency"])
	assert.Equal(t, "2020-01-01", created["valid_from"])
	assert.Equal(t, "2020-12-31", created["valid_until"])
	assert.Equal(t, "expired", created["status"])
	assert.Equal(t, true, created["has_description"])

	// Stored like the app does: the last day is valid until its end.
	var stored models.Voucher
	require.NoError(t, s.db.First(&stored, "id = ?", created["id"]).Error)
	assert.Equal(t, secretCode, stored.Code)
	assert.Equal(t, secretNotes, stored.Description)
	assert.Equal(t, "QR", stored.BarcodeType)
	assert.Equal(t, "2020-12-31T23:59:59Z", stored.ValidUntil.UTC().Format(time.RFC3339))

	res := callTool(t, session, "create_voucher", create)
	assert.True(t, res.IsError)
	assert.Equal(t, "Dieser Gutschein existiert bereits. Bitte in savvy prüfen.", resultText(t, res))

	updated := structured(t, callTool(t, session, "update_voucher", map[string]any{
		"voucher_id": created["id"], "type": "free", "valid_until": time.Now().AddDate(0, 0, 3).Format(time.DateOnly),
	}))
	assert.Equal(t, "valid", updated["status"])
	assert.InDelta(t, 0, number(t, updated["value"]), 0.001, "a free voucher has no value")
	assert.Equal(t, true, updated["has_description"])

	updated = structured(t, callTool(t, session, "update_voucher", map[string]any{
		"voucher_id": created["id"], "code": secretCode + "-NEW", "barcode_type": "EAN13", "description": "",
	}))
	assert.Equal(t, false, updated["has_description"])
	require.NoError(t, s.db.First(&stored, "id = ?", created["id"]).Error)
	assert.Equal(t, []string{secretCode + "-NEW", "EAN13", ""}, []string{stored.Code, stored.BarcodeType, stored.Description})
	s.voucher(t, user, secretCode+"-TAKEN")
	res = callTool(t, session, "update_voucher", map[string]any{"voucher_id": created["id"], "code": secretCode + "-TAKEN"})
	assert.Equal(t, "Dieser Gutschein existiert bereits. Bitte in savvy prüfen.", resultText(t, res))
	res = callTool(t, session, "update_voucher", map[string]any{"voucher_id": created["id"], "code": " "})
	assert.Equal(t, "code darf nicht leer sein.", resultText(t, res))
	res = callTool(t, session, "update_voucher", map[string]any{"voucher_id": created["id"], "barcode_type": secretCode})
	assert.True(t, res.IsError)

	res = callTool(t, session, "update_voucher", map[string]any{"voucher_id": created["id"], "valid_until": "2019-01-01"})
	assert.True(t, res.IsError)
	res = callTool(t, session, "update_voucher", map[string]any{"voucher_id": created["id"], "valid_until": "31.12.2026"})
	assert.Equal(t, "Ungültiges Datum in valid_until. Format: JJJJ-MM-TT.", resultText(t, res))

	assert.Len(t, structured(t, callTool(t, session, "list_vouchers", map[string]any{}))["vouchers"], 2)
	structured(t, callTool(t, session, "get_voucher", map[string]any{"voucher_id": created["id"]}))

	for _, secret := range []string{secretCode, secretNotes, user.Email} {
		assert.NotContains(t, rt.responses(), secret)
		assert.NotContains(t, logs.String(), secret)
	}
}

func TestMCPDB_GiftCardLifecycleLeaksNoNumberOrPIN(t *testing.T) {
	logs := captureLogs(t)
	s := newDBStack(t)
	user := s.user(t, "Gift")
	shop := s.merchant(t, "Gift Shop")
	session, rt := connectMCP(t, s.url, s.token(t, user.ID, allScopes))

	created := structured(t, callTool(t, session, "create_gift_card", map[string]any{
		"merchant_name": shop.Name, "card_number": secretNumber, "initial_balance": 50, "expires_at": "2099-06-30",
		"pin": secretPIN, "notes": secretNotes, "barcode_type": "QR",
	}))
	assert.Equal(t, map[string]any{"id": shop.ID.String(), "name": shop.Name}, created["merchant"])
	assert.Equal(t, "2099-06-30", created["expires_at"])
	assert.Equal(t, "active", created["status"])
	assert.Equal(t, true, created["has_pin"])
	var stored models.GiftCard
	require.NoError(t, s.db.First(&stored, "id = ?", created["id"]).Error)
	assert.Equal(t, []string{secretPIN, secretNotes, "QR"}, []string{stored.PIN, stored.Notes, stored.BarcodeType})
	id := map[string]any{"gift_card_id": created["id"]}

	res := callTool(t, session, "create_gift_card", map[string]any{"merchant_name": shop.Name, "card_number": secretNumber, "initial_balance": 1})
	assert.True(t, res.IsError)
	assert.Equal(t, "Diese Geschenkkarte existiert bereits. Bitte in savvy prüfen.", resultText(t, res))

	topped := structured(t, callTool(t, session, "add_gift_card_balance", map[string]any{"gift_card_id": created["id"], "amount": 25.05}))
	assert.InDelta(t, 75.05, number(t, topped["current_balance"]), 0.0001)
	assert.InDelta(t, 75.05, number(t, topped["initial_balance"]), 0.0001)
	assert.Equal(t, true, topped["has_pin"])
	assert.Equal(t, true, topped["has_notes"])
	var transactions int64
	require.NoError(t, s.db.Model(&models.GiftCardTransaction{}).Where("gift_card_id = ?", created["id"]).Count(&transactions).Error)
	assert.Zero(t, transactions, "a top-up is no transaction")

	for _, amount := range []float64{0, -10, 0.001, 1_000_000} {
		res = callTool(t, session, "add_gift_card_balance", map[string]any{"gift_card_id": created["id"], "amount": amount})
		assert.True(t, res.IsError, "%v", amount)
	}

	updated := structured(t, callTool(t, session, "update_gift_card", map[string]any{"gift_card_id": created["id"], "expires_at": ""}))
	assert.NotContains(t, updated, "expires_at")
	assert.InDelta(t, 75.05, number(t, updated["current_balance"]), 0.0001)

	// Correcting the initial balance keeps what was spent, and cannot go below it.
	require.NoError(t, s.db.Model(&models.GiftCard{}).Where("id = ?", created["id"]).Update("current_balance", 45.05).Error)
	updated = structured(t, callTool(t, session, "update_gift_card", map[string]any{
		"gift_card_id": created["id"], "initial_balance": 60, "card_number": secretNumber + "-NEW", "pin": "", "notes": secretNotes + "2",
	}))
	assert.InDelta(t, 60, number(t, updated["initial_balance"]), 0.0001)
	assert.InDelta(t, 30, number(t, updated["current_balance"]), 0.0001)
	assert.Equal(t, false, updated["has_pin"])
	res = callTool(t, session, "update_gift_card", map[string]any{"gift_card_id": created["id"], "initial_balance": 29, "currency": "EUR"})
	assert.True(t, res.IsError)
	s.giftCard(t, user, secretNumber+"-TAKEN")
	res = callTool(t, session, "update_gift_card", map[string]any{"gift_card_id": created["id"], "card_number": secretNumber + "-TAKEN"})
	assert.Equal(t, "Diese Geschenkkarte existiert bereits. Bitte in savvy prüfen.", resultText(t, res))
	require.NoError(t, s.db.First(&stored, "id = ?", created["id"]).Error)
	assert.Equal(t, []string{secretNumber + "-NEW", "", secretNotes + "2", "CHF"}, []string{stored.CardNumber, stored.PIN, stored.Notes, stored.Currency})

	structured(t, callTool(t, session, "get_gift_card", id))
	assert.Len(t, structured(t, callTool(t, session, "list_gift_cards", map[string]any{}))["gift_cards"], 2)

	for _, secret := range []string{secretNumber, secretPIN, secretNotes, user.Email} {
		assert.NotContains(t, rt.responses(), secret)
		assert.NotContains(t, logs.String(), secret)
	}
}

// A recipient sees shared entries, but changes only what the share allows.
func TestMCPDB_SharedVoucherAndGiftCardPermissions(t *testing.T) {
	s := newDBStack(t)
	owner, recipient, stranger := s.user(t, "Owner"), s.user(t, "Recipient"), s.user(t, "Stranger")
	voucher := s.voucher(t, owner, secretCode)
	readOnly, transactionsOnly := s.giftCard(t, owner, secretNumber), s.giftCard(t, owner, secretNumber+"-2")
	editable := s.giftCard(t, owner, secretNumber+"-3")
	require.NoError(t, s.db.Create(&models.VoucherShare{VoucherID: voucher.ID, SharedWithID: recipient.ID}).Error)
	require.NoError(t, s.db.Create(&models.GiftCardShare{GiftCardID: readOnly.ID, SharedWithID: recipient.ID}).Error)
	require.NoError(t, s.db.Create(&models.GiftCardShare{GiftCardID: transactionsOnly.ID, SharedWithID: recipient.ID, CanEditTransactions: true}).Error)
	require.NoError(t, s.db.Create(&models.GiftCardShare{GiftCardID: editable.ID, SharedWithID: recipient.ID, CanEdit: true, CanEditTransactions: true}).Error)
	session, rt := connectMCP(t, s.url, s.token(t, recipient.ID, allScopes))

	vouchers := structured(t, callTool(t, session, "list_vouchers", map[string]any{}))["vouchers"].([]any)
	require.Len(t, vouchers, 1)
	assert.Equal(t, map[string]any{"can_edit": false, "can_delete": false, "is_owner": false}, vouchers[0].(map[string]any)["permissions"])
	giftCards := structured(t, callTool(t, session, "list_gift_cards", map[string]any{}))["gift_cards"].([]any)
	require.Len(t, giftCards, 3)
	for _, g := range giftCards {
		card := g.(map[string]any)
		canEdit := card["id"] == editable.ID.String()
		perms := map[string]any{"can_edit": canEdit, "can_delete": false, "can_add_balance": canEdit, "is_owner": false}
		assert.Equal(t, perms, card["permissions"])
	}

	denied := func(session *sdk.ClientSession, tool string, args map[string]any) {
		t.Helper()
		res := callTool(t, session, tool, args)
		require.True(t, res.IsError, tool)
		assert.Contains(t, resultText(t, res), "nicht gefunden oder keine Berechtigung.", tool)
	}
	denied(session, "update_voucher", map[string]any{"voucher_id": voucher.ID.String(), "value": 99})
	denied(session, "update_gift_card", map[string]any{"gift_card_id": transactionsOnly.ID.String(), "currency": "EUR"})
	denied(session, "add_gift_card_balance", map[string]any{"gift_card_id": readOnly.ID.String(), "amount": 5})
	// Like in the app, the right to edit transactions alone does not change the initial balance.
	denied(session, "add_gift_card_balance", map[string]any{"gift_card_id": transactionsOnly.ID.String(), "amount": 5})
	editOnly := s.giftCard(t, owner, secretNumber+"-4")
	require.NoError(t, s.db.Create(&models.GiftCardShare{GiftCardID: editOnly.ID, SharedWithID: recipient.ID, CanEdit: true}).Error)
	denied(session, "update_gift_card", map[string]any{"gift_card_id": editOnly.ID.String(), "initial_balance": 500})
	structured(t, callTool(t, session, "update_gift_card", map[string]any{"gift_card_id": editOnly.ID.String(), "initial_balance": 100, "pin": "1"}))
	topped := structured(t, callTool(t, session, "add_gift_card_balance", map[string]any{"gift_card_id": editable.ID.String(), "amount": 5}))
	assert.InDelta(t, 105, number(t, topped["current_balance"]), 0.0001)

	other, _ := connectMCP(t, s.url, s.token(t, stranger.ID, allScopes))
	denied(other, "get_voucher", map[string]any{"voucher_id": voucher.ID.String()})
	denied(other, "get_gift_card", map[string]any{"gift_card_id": readOnly.ID.String()})
	denied(other, "add_gift_card_balance", map[string]any{"gift_card_id": readOnly.ID.String(), "amount": 5})

	var stored models.GiftCard
	require.NoError(t, s.db.First(&stored, "id = ?", readOnly.ID).Error)
	assert.InDelta(t, 100, stored.CurrentBalance, 0.0001)
	for _, secret := range []string{secretCode, secretNumber, secretPIN, secretNotes, owner.Email} {
		assert.NotContains(t, rt.responses(), secret)
	}
}

// A scope opens its own resource only: a client connected for cards has to be
// connected again.
func TestMCPDB_ScopesAreSeparatePerResource(t *testing.T) {
	s := newDBStack(t)
	user := s.user(t, "Scopes")
	giftCard := s.giftCard(t, user, "TEST-SCOPE-1")

	cardsOnly, _ := connectMCP(t, s.url, s.token(t, user.ID, "cards:read cards:write"))
	for tool, args := range map[string]map[string]any{
		"list_vouchers":         {},
		"list_gift_cards":       {},
		"add_gift_card_balance": {"gift_card_id": giftCard.ID.String(), "amount": 5},
	} {
		res := callTool(t, cardsOnly, tool, args)
		require.True(t, res.IsError, tool)
		assert.Contains(t, resultText(t, res), "neu mit savvy verbinden", tool)
	}

	readOnly, _ := connectMCP(t, s.url, s.token(t, user.ID, "vouchers:read gift_cards:read"))
	structured(t, callTool(t, readOnly, "list_gift_cards", map[string]any{}))
	for tool, args := range map[string]map[string]any{
		"create_voucher":        {"merchant_name": "Shop", "code": "X", "type": "free", "valid_until": "2099-01-01"},
		"create_gift_card":      {"merchant_name": "Shop", "card_number": "X", "initial_balance": 5},
		"add_gift_card_balance": {"gift_card_id": giftCard.ID.String(), "amount": 5},
		"list_cards":            {},
	} {
		assert.True(t, callTool(t, readOnly, tool, args).IsError, tool)
	}
	var calls int64
	require.NoError(t, s.db.Model(&models.MCPToolCall{}).Where("user_id = ?", user.ID).Count(&calls).Error)
	assert.Zero(t, calls, "a call without scope does not count against the limit")
	assert.Equal(t, http.StatusOK, postMCP(t, s.url, s.token(t, user.ID, "gift_cards:read")).StatusCode)
}

// Each limited tool has its own counter; the 11th call changes nothing.
func TestMCPDB_AddBalanceLimit(t *testing.T) {
	s := newDBStack(t)
	user := s.user(t, "TopUp")
	giftCard := s.giftCard(t, user, "TEST-TOPUP-1")
	session, _ := connectMCP(t, s.url, s.token(t, user.ID, allScopes))
	args := map[string]any{"gift_card_id": giftCard.ID.String(), "amount": 1}

	for range createCardLimit {
		structured(t, callTool(t, session, "add_gift_card_balance", args))
	}
	res := callTool(t, session, "add_gift_card_balance", args)
	assert.True(t, res.IsError)
	assert.Equal(t, "Zu viele Aufladungen in kurzer Zeit. Bitte später erneut versuchen.", resultText(t, res))
	got := structured(t, callTool(t, session, "get_gift_card", map[string]any{"gift_card_id": giftCard.ID.String()}))
	assert.InDelta(t, 110, number(t, got["current_balance"]), 0.0001)

	structured(t, callTool(t, session, "create_gift_card", map[string]any{"merchant_name": "Test TopUp Shop", "card_number": "TEST-TOPUP-2", "initial_balance": 5}))
}
