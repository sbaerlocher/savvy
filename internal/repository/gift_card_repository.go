// Package repository defines data access interfaces.
package repository

import (
	"context"
	"savvy/internal/models"

	"github.com/google/uuid"
)

// GiftCardRepository defines the interface for gift card data access.
type GiftCardRepository interface {
	// Create creates a new gift card
	Create(ctx context.Context, giftCard *models.GiftCard) error

	// GetByID retrieves a gift card by ID with optional preloads
	GetByID(ctx context.Context, id uuid.UUID, preloads ...string) (*models.GiftCard, error)

	// GetByUserID retrieves all gift cards for a user
	GetByUserID(ctx context.Context, userID uuid.UUID) ([]models.GiftCard, error)

	// GetSharedWithUser retrieves gift cards shared with a user
	GetSharedWithUser(ctx context.Context, userID uuid.UUID) ([]models.GiftCard, error)

	// Update updates a gift card
	Update(ctx context.Context, giftCard *models.GiftCard) error

	// UpdateFields writes only the given columns of a gift card, so a concurrent
	// change to another column is kept.
	UpdateFields(ctx context.Context, giftCard *models.GiftCard, columns ...string) error

	// AddBalance raises initial and current balance by amount in one statement,
	// so a concurrent transaction or top-up is kept. It reports false when no
	// card matches or the initial balance would exceed maxBalance.
	AddBalance(ctx context.Context, id uuid.UUID, amount, maxBalance float64) (bool, error)

	// SetInitialBalance changes the initial balance and moves the current balance
	// by the same difference in one statement, so spending is kept. The given
	// columns of giftCard are written in the same transaction. It reports false
	// and writes nothing when no card matches or more than balance is already spent.
	SetInitialBalance(ctx context.Context, giftCard *models.GiftCard, balance float64, columns ...string) (bool, error)

	// Delete soft-deletes a gift card
	Delete(ctx context.Context, id uuid.UUID) error

	// Count counts gift cards for a user
	Count(ctx context.Context, userID uuid.UUID) (int64, error)

	// GetTotalBalance calculates total balance across all user's gift cards
	GetTotalBalance(ctx context.Context, userID uuid.UUID) (float64, error)

	// CreateTransaction creates a new transaction for a gift card
	CreateTransaction(ctx context.Context, transaction *models.GiftCardTransaction) error

	// GetTransaction retrieves a transaction by ID, validating it belongs to the gift card
	GetTransaction(ctx context.Context, transactionID, giftCardID uuid.UUID) (*models.GiftCardTransaction, error)

	// DeleteTransaction deletes a transaction by ID
	DeleteTransaction(ctx context.Context, transactionID uuid.UUID) error

	// GetAllForUserPaginated retrieves all gift cards (owned + shared) with pagination
	GetAllForUserPaginated(ctx context.Context, userID uuid.UUID, params PaginationParams) (*PaginatedResult[models.GiftCard], error)

	// GetExpiringGiftCards retrieves gift cards expiring within the given number of days
	GetExpiringGiftCards(ctx context.Context, withinDays int) ([]models.GiftCard, error)

	// FindByCardNumber finds a gift card by card number for a specific user
	FindByCardNumber(ctx context.Context, cardNumber string, userID uuid.UUID) (*models.GiftCard, error)

	// FindDeletedByCardNumber finds a soft-deleted gift card by card number for a specific user
	FindDeletedByCardNumber(ctx context.Context, cardNumber string, userID uuid.UUID) (*models.GiftCard, error)

	// RestoreByID clears deleted_at for a soft-deleted gift card owned by the user
	RestoreByID(ctx context.Context, id uuid.UUID, userID uuid.UUID) error
}
