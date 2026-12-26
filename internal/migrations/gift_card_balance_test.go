package migrations_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"savvy/internal/models"
	"savvy/internal/repository"
)

// The balance trigger recalculates current_balance from initial_balance, so a
// top-up survives the transactions before and after it.
func TestMigrations_AddBalanceSurvivesTransactions(t *testing.T) {
	db := migratedDB(t)
	repo := repository.NewGiftCardRepository(db)
	user := &models.User{Email: "top-up@example.com", PasswordHash: "hashed", FirstName: "Test", LastName: "User"}
	require.NoError(t, db.Create(user).Error)
	card := &models.GiftCard{UserID: &user.ID, CardNumber: "TOP-UP", Currency: "CHF", InitialBalance: 100, CurrentBalance: 100}
	require.NoError(t, db.Create(card).Error)
	spend := func(amount float64) {
		t.Helper()
		require.NoError(t, db.Create(&models.GiftCardTransaction{GiftCardID: card.ID, Amount: amount, TransactionDate: time.Now()}).Error)
	}

	spend(30)
	added, err := repo.AddBalance(context.Background(), card.ID, 20.05, 1000)
	require.NoError(t, err)
	require.True(t, added)
	spend(10)

	var found models.GiftCard
	require.NoError(t, db.First(&found, "id = ?", card.ID).Error)
	assert.InDelta(t, 120.05, found.InitialBalance, 0.0001)
	assert.InDelta(t, 80.05, found.CurrentBalance, 0.0001)

	set, err := repo.SetInitialBalance(context.Background(), card, 50)
	require.NoError(t, err)
	require.True(t, set)
	spend(5)
	require.NoError(t, db.First(&found, "id = ?", card.ID).Error)
	assert.InDelta(t, 50, found.InitialBalance, 0.0001)
	assert.InDelta(t, 5, found.CurrentBalance, 0.0001)
}
