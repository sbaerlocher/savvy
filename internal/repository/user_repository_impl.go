// Package repository defines data access interfaces.
package repository

import (
	"context"
	"savvy/internal/models"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// GormUserRepository implements UserRepository using GORM.
type GormUserRepository struct {
	db *gorm.DB
}

// NewUserRepository creates a new user repository.
func NewUserRepository(db *gorm.DB) UserRepository {
	return &GormUserRepository{db: db}
}

// GetByID retrieves a user by their ID.
func (r *GormUserRepository) GetByID(ctx context.Context, id uuid.UUID) (*models.User, error) {
	var user models.User
	if err := r.db.WithContext(ctx).First(&user, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

// GetByEmail normalizes email to lowercase for case-insensitive lookup.
func (r *GormUserRepository) GetByEmail(ctx context.Context, email string) (*models.User, error) {
	normalizedEmail := strings.ToLower(strings.TrimSpace(email))

	var user models.User
	if err := r.db.WithContext(ctx).Where("LOWER(email) = ?", normalizedEmail).First(&user).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

// GetByOAuthSubject retrieves the user bound to an OIDC issuer + subject pair.
// Both values are compared exactly: the subject is an opaque, case-sensitive
// identifier that is only unique within its issuer.
func (r *GormUserRepository) GetByOAuthSubject(ctx context.Context, issuer, subject string) (*models.User, error) {
	var user models.User
	if err := r.db.WithContext(ctx).Where("oauth_issuer = ? AND oauth_subject = ?", issuer, subject).First(&user).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

// Create creates a new user in the database.
func (r *GormUserRepository) Create(ctx context.Context, user *models.User) error {
	return r.db.WithContext(ctx).Create(user).Error
}

// Update updates an existing user in the database.
func (r *GormUserRepository) Update(ctx context.Context, user *models.User) error {
	return r.db.WithContext(ctx).Save(user).Error
}

// UpdateOAuthProfile updates the columns an OAuth login owns and nothing else:
// a full-row Save would write back the lockout and password columns as they
// were read at the start of the callback.
func (r *GormUserRepository) UpdateOAuthProfile(ctx context.Context, user *models.User) error {
	now := time.Now()
	result := r.db.WithContext(ctx).Model(&models.User{}).
		Where("id = ?", user.ID).
		UpdateColumns(map[string]any{
			"email":         user.Email,
			"first_name":    user.FirstName,
			"last_name":     user.LastName,
			"role":          user.Role,
			"auth_provider": user.AuthProvider,
			"oauth_subject": user.OAuthSubject,
			"oauth_issuer":  user.OAuthIssuer,
			"updated_at":    now,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	user.UpdatedAt = now
	return nil
}

// RecordFailedLogin mirrors models.User.RecordFailedLogin in a single UPDATE,
// so concurrent failures each count and no other column is written back. Both
// SET expressions read the row as it was before the statement; an expired lock
// (the only non-NULL locked_until the WHERE clause lets through) starts a
// fresh count.
//
// The returned bool tells callers that reserve an attempt before verifying a
// credential whether they may proceed: the row is updated exactly when the
// account was not locked, so concurrent requests cannot all pass a lock check
// made on a stale copy.
func (r *GormUserRepository) RecordFailedLogin(ctx context.Context, id uuid.UUID, now time.Time) (bool, error) {
	const attempts = "CASE WHEN locked_until IS NULL THEN failed_login_attempts + 1 ELSE 1 END"
	result := r.db.WithContext(ctx).Model(&models.User{}).
		Where("id = ? AND (locked_until IS NULL OR locked_until <= ?)", id, now).
		UpdateColumns(map[string]any{
			"failed_login_attempts": gorm.Expr(attempts),
			"locked_until": gorm.Expr(
				"CASE WHEN "+attempts+" >= ? THEN ?::timestamptz ELSE NULL END",
				models.MaxFailedLoginAttempts, now.Add(models.AccountLockDuration),
			),
		})
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected > 0 {
		return true, nil
	}

	// No row matched: the account is locked or does not exist. A missing user
	// must not look like a locked one.
	var count int64
	if err := r.db.WithContext(ctx).Model(&models.User{}).Where("id = ?", id).Count(&count).Error; err != nil {
		return false, err
	}
	if count == 0 {
		return false, gorm.ErrRecordNotFound
	}
	return false, nil
}

// ReleaseFailedLogin undoes one counted attempt. The counter is below the
// limit afterwards, so a lock set by the released attempt is lifted with it.
func (r *GormUserRepository) ReleaseFailedLogin(ctx context.Context, id uuid.UUID) error {
	return r.db.WithContext(ctx).Model(&models.User{}).
		Where("id = ?", id).
		UpdateColumns(map[string]any{
			"failed_login_attempts": gorm.Expr("GREATEST(failed_login_attempts - 1, 0)"),
			"locked_until":          nil,
		}).Error
}

// ResetFailedLogins clears the counter and the lock without touching any other column.
func (r *GormUserRepository) ResetFailedLogins(ctx context.Context, id uuid.UUID) error {
	return r.db.WithContext(ctx).Model(&models.User{}).
		Where("id = ?", id).
		UpdateColumns(map[string]any{
			"failed_login_attempts": 0,
			"locked_until":          nil,
		}).Error
}

// GetAll retrieves all users ordered by creation date (descending).
func (r *GormUserRepository) GetAll(ctx context.Context) ([]models.User, error) {
	var users []models.User
	if err := r.db.WithContext(ctx).Order("created_at DESC").Find(&users).Error; err != nil {
		return nil, err
	}
	return users, nil
}

// GetByIDs retrieves users by a list of IDs.
func (r *GormUserRepository) GetByIDs(ctx context.Context, ids []uuid.UUID) ([]models.User, error) {
	if len(ids) == 0 {
		return []models.User{}, nil
	}
	var users []models.User
	if err := r.db.WithContext(ctx).Where("id IN ?", ids).Find(&users).Error; err != nil {
		return nil, err
	}
	return users, nil
}

// SearchByIDs retrieves users matching the given IDs, optionally filtered by a search query.
func (r *GormUserRepository) SearchByIDs(ctx context.Context, ids []uuid.UUID, query string) ([]models.User, error) {
	if len(ids) == 0 {
		return []models.User{}, nil
	}
	q := r.db.WithContext(ctx).Where("id IN ?", ids)
	if query != "" {
		q = q.Where("email ILIKE ? OR first_name ILIKE ? OR last_name ILIKE ?",
			"%"+query+"%", "%"+query+"%", "%"+query+"%")
	}
	var users []models.User
	if err := q.Find(&users).Error; err != nil {
		return nil, err
	}
	return users, nil
}
