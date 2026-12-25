// Package repository defines data access interfaces.
package repository

import (
	"context"
	"savvy/internal/models"

	"github.com/google/uuid"
)

// CardRepository defines the interface for card data access.
type CardRepository interface {
	// Create creates a new card
	Create(ctx context.Context, card *models.Card) error

	// GetByID retrieves a card by ID with optional preloads
	GetByID(ctx context.Context, id uuid.UUID, preloads ...string) (*models.Card, error)

	// GetByUserID retrieves all cards for a user
	GetByUserID(ctx context.Context, userID uuid.UUID) ([]models.Card, error)

	// GetSharedWithUser retrieves cards shared with a user
	GetSharedWithUser(ctx context.Context, userID uuid.UUID) ([]models.Card, error)

	// Update updates a card
	Update(ctx context.Context, card *models.Card) error

	// UpdateFields writes only the given columns of a card, so a concurrent
	// change to another column is kept.
	UpdateFields(ctx context.Context, card *models.Card, columns ...string) error

	// Delete soft-deletes a card
	Delete(ctx context.Context, id uuid.UUID) error

	// Count counts cards for a user
	Count(ctx context.Context, userID uuid.UUID) (int64, error)

	// GetAllForUserPaginated retrieves all cards (owned + shared) with pagination
	GetAllForUserPaginated(ctx context.Context, userID uuid.UUID, params PaginationParams) (*PaginatedResult[models.Card], error)

	// FindByCardNumber finds a card by card number for a specific user
	FindByCardNumber(ctx context.Context, cardNumber string, userID uuid.UUID) (*models.Card, error)

	// FindSharedByCardNumber finds a card with the given number and merchant that was
	// shared with the user (owned by someone else). Matching is scoped to merchantID
	// to avoid coincidental cross-merchant number collisions. The owner is preloaded
	// as User.
	FindSharedByCardNumber(ctx context.Context, cardNumber string, merchantID *uuid.UUID, userID uuid.UUID) (*models.Card, error)

	// FindDeletedByCardNumber finds a soft-deleted card by card number for a specific user
	FindDeletedByCardNumber(ctx context.Context, cardNumber string, userID uuid.UUID) (*models.Card, error)

	// RestoreByID clears deleted_at for a soft-deleted card owned by the user
	RestoreByID(ctx context.Context, id uuid.UUID, userID uuid.UUID) error
}
