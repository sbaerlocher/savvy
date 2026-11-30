package repository

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"savvy/internal/models"
)

// A favorite must stop showing up once the access it was created under ends:
// the share is revoked, or the owner transfers the resource away.
func TestDashboardRepository_Favorites_RequireCurrentAccess(t *testing.T) {
	db := setupTestDB(t)
	repo := NewDashboardRepository(db)
	ctx := context.Background()

	ownerID := createTestUser(t, db)
	recipientID := createTestUser(t, db)
	newOwnerID := createTestUser(t, db)

	giftCard := &models.GiftCard{UserID: &ownerID, CardNumber: "GIFT-FAV", MerchantName: "Test", InitialBalance: 50, CurrentBalance: 50, Currency: "CHF", PIN: "1234"}
	require.NoError(t, db.Create(giftCard).Error)
	card := &models.Card{UserID: &ownerID, CardNumber: "CARD-FAV", MerchantName: "Test", BarcodeType: "CODE128"}
	require.NoError(t, db.Create(card).Error)
	voucher := &models.Voucher{UserID: &ownerID, Code: "VOUCHER-FAV", MerchantName: "Test", Type: "percentage", Value: 10, UsageLimitType: "single_use"}
	require.NoError(t, db.Create(voucher).Error)

	giftCardShare := &models.GiftCardShare{GiftCardID: giftCard.ID, SharedWithID: recipientID}
	require.NoError(t, db.Create(giftCardShare).Error)
	cardShare := &models.CardShare{CardID: card.ID, SharedWithID: recipientID}
	require.NoError(t, db.Create(cardShare).Error)
	voucherShare := &models.VoucherShare{VoucherID: voucher.ID, SharedWithID: recipientID}
	require.NoError(t, db.Create(voucherShare).Error)

	for _, userID := range []uuid.UUID{ownerID, recipientID} {
		for resourceType, resourceID := range map[string]uuid.UUID{"gift_card": giftCard.ID, "card": card.ID, "voucher": voucher.ID} {
			require.NoError(t, db.Exec(
				"INSERT INTO user_favorites (user_id, resource_type, resource_id, created_at) VALUES (?, ?, ?, NOW())",
				userID, resourceType, resourceID).Error)
		}
	}

	// While the share is active, the recipient sees all three favorites.
	giftCards, err := repo.LoadFavoriteGiftCards(ctx, recipientID)
	require.NoError(t, err)
	assert.Len(t, giftCards, 1)
	counts, err := repo.GetFavoriteCounts(ctx, recipientID)
	require.NoError(t, err)
	assert.Equal(t, map[string]int64{"card": 1, "voucher": 1, "gift_card": 1}, counts)

	// Revoke the shares: the favorite rows stay, the resources must not be returned.
	require.NoError(t, db.Delete(giftCardShare).Error)
	require.NoError(t, db.Delete(cardShare).Error)
	require.NoError(t, db.Delete(voucherShare).Error)

	giftCards, err = repo.LoadFavoriteGiftCards(ctx, recipientID)
	require.NoError(t, err)
	assert.Empty(t, giftCards)
	cards, err := repo.LoadFavoriteCards(ctx, recipientID)
	require.NoError(t, err)
	assert.Empty(t, cards)
	vouchers, err := repo.LoadFavoriteVouchers(ctx, recipientID)
	require.NoError(t, err)
	assert.Empty(t, vouchers)
	counts, err = repo.GetFavoriteCounts(ctx, recipientID)
	require.NoError(t, err)
	assert.Empty(t, counts)

	// The owner still sees them, until ownership moves to someone else.
	giftCards, err = repo.LoadFavoriteGiftCards(ctx, ownerID)
	require.NoError(t, err)
	assert.Len(t, giftCards, 1)

	require.NoError(t, db.Model(&models.GiftCard{}).Where("id = ?", giftCard.ID).Update("user_id", newOwnerID).Error)

	giftCards, err = repo.LoadFavoriteGiftCards(ctx, ownerID)
	require.NoError(t, err)
	assert.Empty(t, giftCards)
	counts, err = repo.GetFavoriteCounts(ctx, ownerID)
	require.NoError(t, err)
	assert.Equal(t, map[string]int64{"card": 1, "voucher": 1}, counts)
}
