package setup

import (
	"context"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"savvy/internal/mcp"
	"savvy/internal/models"
)

const sharingScopes = allScopes + " shares:write"

func shares(t *testing.T, res *sdk.CallToolResult) []any {
	t.Helper()
	list, ok := structured(t, res)["shares"].([]any)
	require.True(t, ok)
	return list
}

// Sharing, changing the rights and ending the share, for every resource.
func TestMCPDB_ShareLifecycle(t *testing.T) {
	logs := captureLogs(t)
	s := newDBStack(t)
	owner, recipient := s.user(t, "Owner"), s.user(t, "Recipient")
	card := s.card(t, owner, s.merchant(t, "Test Shop"), secretNumber)
	voucher, giftCard := s.voucher(t, owner, secretCode), s.giftCard(t, owner, secretNumber)
	session, rt := connectMCP(t, s.url, s.token(t, owner.ID, sharingScopes))
	reader, _ := connectMCP(t, s.url, s.token(t, recipient.ID, sharingScopes))

	for _, tt := range []struct {
		resource, id, get, idParam string
		rights                     map[string]any
	}{
		{"card", card.ID.String(), "get_card", "card_id", map[string]any{"can_edit": true, "can_delete": true}},
		{"voucher", voucher.ID.String(), "get_voucher", "voucher_id", nil},
		{"gift_card", giftCard.ID.String(), "get_gift_card", "gift_card_id", map[string]any{"can_edit": true, "can_edit_transactions": true}},
	} {
		t.Run(tt.resource, func(t *testing.T) {
			entry := map[string]any{"type": tt.resource, "id": tt.id}
			share := func(extra map[string]any) map[string]any {
				args := map[string]any{"type": tt.resource, "id": tt.id, "email": " " + recipient.Email + " "}
				for k, v := range extra {
					args[k] = v
				}
				return args
			}
			want := map[string]any{
				"name": "Recipient Test", "email": recipient.Email,
				"can_edit": false, "can_delete": false, "can_edit_transactions": false,
			}
			assert.Empty(t, shares(t, callTool(t, session, "list_shares", entry)))

			assert.Equal(t, []any{want}, shares(t, callTool(t, session, "share_entry", share(nil))))
			structured(t, callTool(t, reader, tt.get, map[string]any{tt.idParam: tt.id}))
			var notifications int64
			require.NoError(t, s.db.Model(&models.Notification{}).Where("user_id = ?", recipient.ID).Count(&notifications).Error)
			assert.Positive(t, notifications)

			if tt.rights != nil {
				for k, v := range tt.rights {
					want[k] = v
				}
				assert.Equal(t, []any{want}, shares(t, callTool(t, session, "share_entry", share(tt.rights))))
				// Omitted rights stay: sharing again does not take them away.
				want["can_edit"] = false
				assert.Equal(t, []any{want}, shares(t, callTool(t, session, "share_entry", share(map[string]any{"can_edit": false}))))
			}

			assert.Equal(t, []any{want}, shares(t, callTool(t, session, "share_entry", share(nil))), "repeating changes nothing")

			// A recipient sees neither the other shares nor may share on.
			for _, tool := range []string{"list_shares", "share_entry", "remove_share"} {
				args := entry
				if tool != "list_shares" {
					args = share(nil)
				}
				res := callTool(t, reader, tool, args)
				require.True(t, res.IsError, tool)
				assert.Equal(t, "Nur der Besitzer kann Freigaben verwalten.", resultText(t, res), tool)
			}

			assert.Empty(t, shares(t, callTool(t, session, "remove_share", share(nil))))
			assert.True(t, callTool(t, reader, tt.get, map[string]any{tt.idParam: tt.id}).IsError)
			assert.Equal(t, "Der Eintrag ist mit dieser E-Mail-Adresse nicht geteilt.", resultText(t, callTool(t, session, "remove_share", share(nil))))
		})
	}

	for _, secret := range []string{secretNumber, secretCode, secretPIN, secretNotes} {
		assert.NotContains(t, rt.responses(), secret)
		assert.NotContains(t, logs.String(), secret)
	}
	assert.NotContains(t, logs.String(), recipient.Email)
}

func TestMCPDB_ShareRejects(t *testing.T) {
	s := newDBStack(t)
	owner, stranger := s.user(t, "Owner"), s.user(t, "Stranger")
	card := s.card(t, owner, s.merchant(t, "Test Shop"), "TEST-SHARE-1").ID.String()
	voucher := s.voucher(t, owner, "TEST-SHARE-2").ID.String()
	foreign := s.giftCard(t, stranger, "TEST-SHARE-3").ID.String()
	session, _ := connectMCP(t, s.url, s.token(t, owner.ID, sharingScopes))

	for name, tt := range map[string]struct {
		args map[string]any
		want string
	}{
		"unknown account": {map[string]any{"type": "card", "id": card, "email": "nobody@example.com"}, "Kein savvy-Konto mit dieser E-Mail-Adresse gefunden."},
		"self":            {map[string]any{"type": "card", "id": card, "email": owner.Email}, "Der Eintrag gehört dir bereits."},
		"type":            {map[string]any{"type": "merchant", "id": card, "email": stranger.Email}, "Ungültiger type. Erlaubt: card, voucher, gift_card."},
		"id":              {map[string]any{"type": "card", "id": "x", "email": stranger.Email}, "Ungültige id."},
		"foreign entry":   {map[string]any{"type": "gift_card", "id": foreign, "email": stranger.Email}, "Eintrag nicht gefunden oder keine Berechtigung."},
		"voucher rights":  {map[string]any{"type": "voucher", "id": voucher, "email": stranger.Email, "can_edit": true}, "Gutscheine lassen sich nur zum Ansehen teilen."},
		"card balance":    {map[string]any{"type": "card", "id": card, "email": stranger.Email, "can_edit_transactions": true}, "can_edit_transactions gibt es nur bei Geschenkkarten."},
	} {
		res := callTool(t, session, "share_entry", tt.args)
		assert.True(t, res.IsError, name)
		assert.Equal(t, tt.want, resultText(t, res), name)
	}

	// Neither editing nor sharing alone is enough.
	args := map[string]any{"type": "card", "id": card, "email": stranger.Email}
	for scope, missing := range map[string]string{
		allScopes:                     "shares:write",
		"vouchers:write shares:write": "cards:write",
	} {
		limited, _ := connectMCP(t, s.url, s.token(t, owner.ID, scope))
		for _, tool := range []string{"share_entry", "remove_share"} {
			res := callTool(t, limited, tool, args)
			require.True(t, res.IsError, scope)
			assert.Contains(t, resultText(t, res), missing, scope)
		}
	}
	var count int64
	require.NoError(t, s.db.Model(&models.CardShare{}).Where("card_id = ?", card).Count(&count).Error)
	assert.Zero(t, count)
}

// Agents may repeat a call in parallel; the share exists once and none fails.
func TestMCPDB_ShareConcurrently(t *testing.T) {
	s := newDBStack(t)
	owner, recipient := s.user(t, "Owner"), s.user(t, "Recipient")
	card := s.card(t, owner, s.merchant(t, "Test Shop"), "TEST-SHARE-RACE").ID.String()
	// From the migrations; the test schema comes from the models.
	require.NoError(t, s.db.Exec("CREATE UNIQUE INDEX card_shares_unique_active ON card_shares (card_id, shared_with_id) WHERE deleted_at IS NULL").Error)
	session, _ := connectMCP(t, s.url, s.token(t, owner.ID, sharingScopes))
	args := map[string]any{"type": "card", "id": card, "email": recipient.Email, "can_edit": true}

	results := make(chan *sdk.CallToolResult, 8)
	for range cap(results) {
		go func() {
			res, _ := session.CallTool(context.Background(), &sdk.CallToolParams{Name: "share_entry", Arguments: args})
			results <- res
		}()
	}
	for range cap(results) {
		res := <-results
		require.NotNil(t, res)
		assert.Len(t, shares(t, res), 1)
	}
}

// A share whose recipient cannot be loaded is not matched by a blank address.
func TestMCPDB_RemoveShareNeedsEmail(t *testing.T) {
	s := newDBStack(t)
	owner, gone := s.user(t, "Owner"), s.user(t, "Gone")
	card := s.card(t, owner, s.merchant(t, "Test Shop"), "TEST-SHARE-BLANK").ID
	require.NoError(t, s.db.Create(&models.CardShare{CardID: card, SharedWithID: gone.ID}).Error)
	require.NoError(t, s.db.Exec("ALTER TABLE card_shares DROP CONSTRAINT fk_card_shares_shared_with_user").Error)
	require.NoError(t, s.db.Unscoped().Delete(gone).Error)
	session, _ := connectMCP(t, s.url, s.token(t, owner.ID, sharingScopes))

	res := callTool(t, session, "remove_share", map[string]any{"type": "card", "id": card.String(), "email": " "})

	assert.True(t, res.IsError)
	assert.Len(t, shares(t, callTool(t, session, "list_shares", map[string]any{"type": "card", "id": card.String()})), 1)
}

// Guessing email addresses runs into the limit.
func TestMCPDB_ShareLimit(t *testing.T) {
	s := newDBStack(t)
	owner := s.user(t, "Owner")
	card := s.card(t, owner, s.merchant(t, "Test Shop"), "TEST-SHARE-LIMIT").ID
	calls := make([]models.MCPToolCall, mcp.ShareCalls)
	for i := range calls {
		calls[i] = models.MCPToolCall{UserID: owner.ID, Tool: mcp.ToolShareEntry}
	}
	require.NoError(t, s.db.WithContext(context.Background()).Create(&calls).Error)
	session, _ := connectMCP(t, s.url, s.token(t, owner.ID, sharingScopes))

	res := callTool(t, session, "share_entry", map[string]any{"type": "card", "id": card.String(), "email": "nobody@example.com"})

	assert.True(t, res.IsError)
	assert.Equal(t, "Zu viele Freigaben in kurzer Zeit. Bitte später erneut versuchen.", resultText(t, res))
	assert.Empty(t, shares(t, callTool(t, session, "list_shares", map[string]any{"type": "card", "id": card.String()})))
}
