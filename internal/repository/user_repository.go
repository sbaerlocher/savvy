// Package repository defines data access interfaces.
package repository

import (
	"context"
	"savvy/internal/models"
	"time"

	"github.com/google/uuid"
)

// UserRepository defines the interface for user data access.
type UserRepository interface {
	// GetByID retrieves a user by ID
	GetByID(ctx context.Context, id uuid.UUID) (*models.User, error)

	// GetByEmail retrieves a user by email (case-insensitive)
	GetByEmail(ctx context.Context, email string) (*models.User, error)

	// GetByOAuthSubject retrieves the user bound to an OIDC issuer + subject pair
	GetByOAuthSubject(ctx context.Context, issuer, subject string) (*models.User, error)

	// Create creates a new user
	Create(ctx context.Context, user *models.User) error

	// Update updates a user
	Update(ctx context.Context, user *models.User) error

	// UpdateOAuthProfile writes only the columns an OAuth login may change
	// (email, names, role, auth provider, subject binding), so it cannot undo
	// a lockout or password change made concurrently. An unknown id returns
	// gorm.ErrRecordNotFound.
	UpdateOAuthProfile(ctx context.Context, user *models.User) error

	// RecordFailedLogin atomically counts one failed authentication attempt and
	// locks the account once the limit is reached. Only the lockout columns are
	// written. An attempt against a currently locked account is not counted.
	// It reports whether the attempt was counted (the attempt that sets the
	// lock still counts); false without an error means the account is locked.
	// An unknown id returns gorm.ErrRecordNotFound.
	RecordFailedLogin(ctx context.Context, id uuid.UUID, now time.Time) (bool, error)

	// ReleaseFailedLogin gives one counted attempt back (a reserved attempt
	// that turned out not to be a failure) and lifts the lock it may have set.
	// The counter never drops below zero.
	ReleaseFailedLogin(ctx context.Context, id uuid.UUID) error

	// ResetFailedLogins clears the failed attempt counter and any lock, writing
	// only the lockout columns
	ResetFailedLogins(ctx context.Context, id uuid.UUID) error

	// GetAll retrieves all users ordered by creation date (descending)
	GetAll(ctx context.Context) ([]models.User, error)

	// GetByIDs retrieves users by a list of IDs
	GetByIDs(ctx context.Context, ids []uuid.UUID) ([]models.User, error)

	// SearchByIDs retrieves users matching the given IDs, optionally filtered by a search query
	SearchByIDs(ctx context.Context, ids []uuid.UUID, query string) ([]models.User, error)
}
