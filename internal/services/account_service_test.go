package services

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"savvy/internal/audit"
	"savvy/internal/models"
	"savvy/internal/repository"
)

// newAccountServiceForTest wires a real AccountService against the test DB.
// emailService is nil: DeleteAccount treats that as "skip confirmation mail",
// which keeps the test free of the async goroutine + SMTP.
func newAccountServiceForTest(db *gorm.DB) AccountServiceInterface {
	return NewAccountService(db, NewUserService(repository.NewUserRepository(db)), nil)
}

// seededIDs holds the row IDs created by seedUserWithData so assertions can
// target captured IDs rather than re-deriving them from rows that delete-cascade
// removes (which would make the assertion vacuous).
type seededIDs struct {
	owner, recipient  uuid.UUID
	cardID, voucherID uuid.UUID
	giftCardID        uuid.UUID
	giftCardTxID      uuid.UUID
}

// seedUserWithData creates a row in EVERY table DeleteAccount touches, owned by
// `owner`, plus a second `recipient` user that must survive. Outgoing shares
// (of the owner's resources) and incoming shares (to the owner) are both seeded.
func seedUserWithData(t *testing.T, db *gorm.DB) seededIDs {
	t.Helper()
	ids := seededIDs{owner: uuid.New(), recipient: uuid.New()}

	require.NoError(t, db.Create(&models.User{ID: ids.owner, Email: "owner-del@example.com", PasswordHash: "x", FirstName: "Own", LastName: "Er"}).Error)
	require.NoError(t, db.Create(&models.User{ID: ids.recipient, Email: "recipient-del@example.com", PasswordHash: "x", FirstName: "Rec", LastName: "Ip"}).Error)
	ownerRef := ids.owner

	// Owned resources.
	card := &models.Card{UserID: &ids.owner, CardNumber: "DEL-CARD", MerchantName: "M"}
	require.NoError(t, db.Create(card).Error)
	ids.cardID = card.ID

	voucher := &models.Voucher{UserID: &ids.owner, Code: "DEL-VOUCHER", Type: "fixed_amount", Value: 10, ValidFrom: time.Now(), ValidUntil: time.Now().Add(24 * time.Hour)}
	require.NoError(t, db.Create(voucher).Error)
	ids.voucherID = voucher.ID

	gc := &models.GiftCard{UserID: &ids.owner, CardNumber: "DEL-GC", MerchantName: "M", InitialBalance: 100, CurrentBalance: 100, Currency: "CHF"}
	require.NoError(t, db.Create(gc).Error)
	ids.giftCardID = gc.ID

	tx := &models.GiftCardTransaction{GiftCardID: gc.ID, Amount: -10, CreatedByUserID: &ownerRef}
	require.NoError(t, db.Create(tx).Error)
	ids.giftCardTxID = tx.ID

	// Outgoing shares (owner's resources shared TO recipient).
	require.NoError(t, db.Create(&models.CardShare{CardID: card.ID, SharedWithID: ids.recipient}).Error)
	require.NoError(t, db.Create(&models.VoucherShare{VoucherID: voucher.ID, SharedWithID: ids.recipient}).Error)
	require.NoError(t, db.Create(&models.GiftCardShare{GiftCardID: gc.ID, SharedWithID: ids.recipient}).Error)

	// Incoming shares (recipient's resources shared TO owner) — exercise the
	// "delete shares where shared_with_id = owner" stage.
	recipientCard := &models.Card{UserID: &ids.recipient, CardNumber: "REC-CARD", MerchantName: "M"}
	require.NoError(t, db.Create(recipientCard).Error)
	require.NoError(t, db.Create(&models.CardShare{CardID: recipientCard.ID, SharedWithID: ids.owner}).Error)

	// Preferences.
	require.NoError(t, db.Create(&models.UserFavorite{UserID: ids.owner, ResourceType: "card", ResourceID: card.ID}).Error)
	require.NoError(t, db.Create(&models.Notification{UserID: ids.owner, Type: models.NotificationTypeShareReceived, ResourceType: "card", ResourceID: card.ID}).Error)

	// Auth / device data.
	require.NoError(t, db.Create(&models.UserTOTP{UserID: ids.owner, Secret: "enc", Enabled: true}).Error)
	require.NoError(t, db.Create(&models.Session{UserID: &ownerRef, TokenHash: "session-hash", Data: []byte("{}")}).Error)
	require.NoError(t, db.Create(&models.EmailToken{UserID: ids.owner, TokenHash: "tok-hash", TokenType: "verify", ExpiresAt: time.Now().Add(time.Hour)}).Error)
	require.NoError(t, db.Create(&models.PushSubscription{UserID: ids.owner, Endpoint: "https://push.example/1", P256dhKey: "p", AuthKey: "a"}).Error)
	require.NoError(t, db.Create(&models.ExpiryReminderSent{UserID: ids.owner, ResourceType: "gift_card", ResourceID: gc.ID, DaysBefore: 7}).Error)

	// OAuth: a DCR client (not user-owned) with a grant and a code per user.
	client := &models.OAuthClient{ClientID: "del-client", RedirectURIs: []string{"http://localhost/cb"}}
	require.NoError(t, db.Create(client).Error)
	for _, userID := range []uuid.UUID{ids.owner, ids.recipient} {
		require.NoError(t, db.Create(&models.OAuthGrant{
			OAuthClientID: client.ID, UserID: userID, Scope: "read", AuthorizedAt: time.Now(),
			AccessTokenHash: "access-" + userID.String(), AccessExpiresAt: time.Now().Add(time.Hour),
			RefreshTokenHash: "refresh-" + userID.String(), RefreshExpiresAt: time.Now().Add(time.Hour),
		}).Error)
		require.NoError(t, db.Create(&models.OAuthAuthorizationCode{
			CodeHash: "code-" + userID.String(), OAuthClientID: client.ID, UserID: userID,
			RedirectURI: "http://localhost/cb", CodeChallenge: "c", Scope: "read", ExpiresAt: time.Now().Add(time.Minute),
		}).Error)
		require.NoError(t, db.Create(&models.MCPToolCall{UserID: userID, Tool: "create_card", CreatedAt: time.Now()}).Error)
	}

	return ids
}

func countByID(t *testing.T, db *gorm.DB, model interface{}, id uuid.UUID) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.Unscoped().Model(model).Where("id = ?", id).Count(&n).Error)
	return n
}

func countWhere(t *testing.T, db *gorm.DB, model interface{}, query string, arg interface{}) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.Unscoped().Model(model).Where(query, arg).Count(&n).Error)
	return n
}

func TestAccountService_DeleteAccount_RemovesAllUserData(t *testing.T) {
	db := setupDirectTestDB(t) // direct DB: DeleteAccount runs its own transaction + a goroutine guard
	svc := newAccountServiceForTest(db)
	ids := seedUserWithData(t, db)

	require.NoError(t, svc.DeleteAccount(context.Background(), ids.owner))

	// User hard-deleted.
	assert.Zero(t, countByID(t, db, &models.User{}, ids.owner), "user row")
	// Owned resources gone (by captured ID — survives cascade ordering).
	assert.Zero(t, countByID(t, db, &models.Card{}, ids.cardID), "card")
	assert.Zero(t, countByID(t, db, &models.Voucher{}, ids.voucherID), "voucher")
	assert.Zero(t, countByID(t, db, &models.GiftCard{}, ids.giftCardID), "gift card")
	// Gift card transaction gone — asserted by its OWN captured ID, not via a
	// subquery on the already-deleted gift_cards table (which would be vacuous).
	assert.Zero(t, countByID(t, db, &models.GiftCardTransaction{}, ids.giftCardTxID), "gift card transaction")
	// Preferences gone.
	assert.Zero(t, countWhere(t, db, &models.UserFavorite{}, "user_id = ?", ids.owner), "favorites")
	assert.Zero(t, countWhere(t, db, &models.Notification{}, "user_id = ?", ids.owner), "notifications")
	// Auth / device data gone.
	assert.Zero(t, countWhere(t, db, &models.UserTOTP{}, "user_id = ?", ids.owner), "totp")
	assert.Zero(t, countWhere(t, db, &models.Session{}, "user_id = ?", ids.owner), "sessions")
	assert.Zero(t, countWhere(t, db, &models.EmailToken{}, "user_id = ?", ids.owner), "email tokens")
	assert.Zero(t, countWhere(t, db, &models.PushSubscription{}, "user_id = ?", ids.owner), "push subscriptions")
	assert.Zero(t, countWhere(t, db, &models.ExpiryReminderSent{}, "user_id = ?", ids.owner), "expiry reminders")
	// OAuth grants and codes gone; other users' rows stay.
	assert.Zero(t, countWhere(t, db, &models.OAuthGrant{}, "user_id = ?", ids.owner), "oauth grants")
	assert.Zero(t, countWhere(t, db, &models.OAuthAuthorizationCode{}, "user_id = ?", ids.owner), "oauth codes")
	assert.Equal(t, int64(1), countWhere(t, db, &models.OAuthGrant{}, "user_id = ?", ids.recipient), "recipient grant")
	assert.Equal(t, int64(1), countWhere(t, db, &models.OAuthAuthorizationCode{}, "user_id = ?", ids.recipient), "recipient code")
	// MCP tool call log gone; the other user's stays.
	assert.Zero(t, countWhere(t, db, &models.MCPToolCall{}, "user_id = ?", ids.owner), "mcp tool calls")
	assert.Equal(t, int64(1), countWhere(t, db, &models.MCPToolCall{}, "user_id = ?", ids.recipient), "recipient mcp tool call")
	// Outgoing shares gone.
	assert.Zero(t, countWhere(t, db, &models.VoucherShare{}, "voucher_id = ?", ids.voucherID), "outgoing voucher share")
	assert.Zero(t, countWhere(t, db, &models.GiftCardShare{}, "gift_card_id = ?", ids.giftCardID), "outgoing gift card share")
	// Incoming share (recipient's card shared to owner) gone.
	assert.Zero(t, countWhere(t, db, &models.CardShare{}, "shared_with_id = ?", ids.owner), "incoming share to deleted user")

	// Recipient untouched.
	assert.Equal(t, int64(1), countByID(t, db, &models.User{}, ids.recipient), "recipient survives")

	// Audit trail: the account_deleted entry must SURVIVE (preserved trail)…
	var deletedEntries int64
	require.NoError(t, db.Model(&models.AuditLog{}).
		Where("action = ? AND resource_id = ?", "account_deleted", ids.owner).
		Count(&deletedEntries).Error)
	assert.Equal(t, int64(1), deletedEntries, "account_deleted audit entry is preserved")
	// …with its user_id nulled (no audit row references the deleted user).
	assert.Zero(t, countWhere(t, db, &models.AuditLog{}, "user_id = ?", ids.owner), "no audit row references the deleted user")
}

func TestAccountService_DeleteAccount_UnknownUser(t *testing.T) {
	db := setupDirectTestDB(t)
	svc := newAccountServiceForTest(db)

	err := svc.DeleteAccount(context.Background(), uuid.New())
	assert.Error(t, err, "deleting a non-existent user must error (get user stage), not silently succeed")
}

func TestAccountService_DeleteAccount_Idempotent(t *testing.T) {
	db := setupDirectTestDB(t)
	svc := newAccountServiceForTest(db)
	ids := seedUserWithData(t, db)

	require.NoError(t, svc.DeleteAccount(context.Background(), ids.owner))
	// Second run: user already gone → fails cleanly at the get-user stage,
	// no panic, no partial side effects.
	err := svc.DeleteAccount(context.Background(), ids.owner)
	assert.Error(t, err, "re-running delete on an already-deleted account must error, not succeed")
}

// TestAccountService_DeleteAccount_LeavesNoSnapshots runs the purge with the
// audit delete hook installed, as in production. Neither the purge itself nor
// an earlier ordinary deletion may leave the user's card data in audit_logs.
func TestAccountService_DeleteAccount_LeavesNoSnapshots(t *testing.T) {
	db := setupDirectTestDB(t)
	require.NoError(t, audit.SetupAuditHooks(db))
	svc := newAccountServiceForTest(db)
	ids := seedUserWithData(t, db)

	// An ordinary (soft) deletion before the account is deleted: this one is
	// snapshotted, including the owner's user_id.
	old := &models.GiftCard{UserID: &ids.owner, CardNumber: "OLD-GC", MerchantName: "M", InitialBalance: 5, CurrentBalance: 5, Currency: "CHF"}
	require.NoError(t, db.Create(old).Error)
	require.NoError(t, db.Delete(&models.GiftCard{}, "id = ?", old.ID).Error)
	require.Equal(t, int64(1), countWhere(t, db, &models.AuditLog{}, "resource_id = ?", old.ID), "ordinary deletion is audited")

	// Snapshots without a user_id: a transaction of the owner's gift card, a
	// share of the owner's card and a share made to the owner.
	oldTx := &models.GiftCardTransaction{GiftCardID: ids.giftCardID, Amount: -3, Description: "OLD-TX-NOTE", CreatedByUserID: &ids.recipient}
	require.NoError(t, db.Create(oldTx).Error)
	require.NoError(t, db.Delete(&models.GiftCardTransaction{}, "id = ?", oldTx.ID).Error)

	var outgoing, incoming models.CardShare
	require.NoError(t, db.First(&outgoing, "card_id = ?", ids.cardID).Error)
	require.NoError(t, db.Delete(&models.CardShare{}, "id = ?", outgoing.ID).Error)
	require.NoError(t, db.First(&incoming, "shared_with_id = ?", ids.owner).Error)
	require.NoError(t, db.Delete(&models.CardShare{}, "id = ?", incoming.ID).Error)

	// A transaction the owner booked on someone else's gift card: the snapshot
	// belongs to that card and stays, without the reference to the owner.
	recipientGC := &models.GiftCard{UserID: &ids.recipient, CardNumber: "REC-GC", MerchantName: "M", InitialBalance: 20, CurrentBalance: 20, Currency: "CHF"}
	require.NoError(t, db.Create(recipientGC).Error)
	foreignTx := &models.GiftCardTransaction{GiftCardID: recipientGC.ID, Amount: -1, Description: "REC-TX-NOTE", CreatedByUserID: &ids.owner}
	require.NoError(t, db.Create(foreignTx).Error)
	require.NoError(t, db.Delete(&models.GiftCardTransaction{}, "id = ?", foreignTx.ID).Error)

	for _, id := range []uuid.UUID{oldTx.ID, outgoing.ID, incoming.ID, foreignTx.ID} {
		require.Equal(t, int64(1), countWhere(t, db, &models.AuditLog{}, "resource_id = ? AND resource_data::text <> '{}'", id), "deletion is snapshotted")
	}

	require.NoError(t, svc.DeleteAccount(context.Background(), ids.owner))

	for _, secret := range []string{
		"DEL-CARD", "DEL-VOUCHER", "DEL-GC", "OLD-GC", "OLD-TX-NOTE", ids.owner.String(),
		ids.cardID.String(), ids.voucherID.String(), ids.giftCardID.String(),
	} {
		assert.Zero(t, countWhere(t, db, &models.AuditLog{}, "resource_data::text LIKE ?", "%"+secret+"%"),
			"audit_logs must not contain %q after account deletion", secret)
	}
	for _, id := range []uuid.UUID{oldTx.ID, outgoing.ID, incoming.ID} {
		assert.Equal(t, int64(1), countWhere(t, db, &models.AuditLog{}, "resource_id = ? AND resource_data::text = '{}'", id), "snapshot is emptied, row kept")
	}
	assert.Equal(t, int64(1), countWhere(t, db, &models.AuditLog{}, "resource_id = ? AND resource_data::text LIKE '%REC-TX-NOTE%'", foreignTx.ID),
		"another user's transaction snapshot keeps its data")
	// The trail itself stays: the old row and the account_deleted entry.
	assert.Equal(t, int64(1), countWhere(t, db, &models.AuditLog{}, "resource_id = ?", old.ID), "earlier audit row is kept, emptied")
	assert.Equal(t, int64(1), countWhere(t, db, &models.AuditLog{}, "action = ?", "account_deleted"))
}
