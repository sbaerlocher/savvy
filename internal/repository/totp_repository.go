// Package repository defines data access interfaces.
package repository

import (
	"context"
	"savvy/internal/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// TOTPRepository defines the interface for TOTP data access.
type TOTPRepository interface {
	// GetByUserID retrieves TOTP config for a user
	GetByUserID(ctx context.Context, userID uuid.UUID) (*models.UserTOTP, error)

	// Create creates a new TOTP config
	Create(ctx context.Context, totp *models.UserTOTP) error

	// Update updates a TOTP config
	Update(ctx context.Context, totp *models.UserTOTP) error

	// Delete deletes a TOTP config
	Delete(ctx context.Context, userID uuid.UUID) error

	// ClaimStep records step as the last accepted TOTP time step and reports
	// whether the claim succeeded. It fails when this step or a later one was
	// already claimed, so a code is accepted at most once across all replicas.
	ClaimStep(ctx context.Context, userID uuid.UUID, step int64) (bool, error)

	// ReplaceBackupCodes stores newCodes only if the stored value still equals
	// oldCodes and reports whether it did, so a backup code is consumed once.
	ReplaceBackupCodes(ctx context.Context, userID uuid.UUID, oldCodes, newCodes string) (bool, error)
}

// GormTOTPRepository implements TOTPRepository using GORM.
type GormTOTPRepository struct {
	db *gorm.DB
}

// NewTOTPRepository creates a new GORM-based TOTP repository.
func NewTOTPRepository(db *gorm.DB) TOTPRepository {
	return &GormTOTPRepository{db: db}
}

// GetByUserID retrieves TOTP config for a user.
func (r *GormTOTPRepository) GetByUserID(ctx context.Context, userID uuid.UUID) (*models.UserTOTP, error) {
	var totp models.UserTOTP
	err := r.db.WithContext(ctx).Where("user_id = ?", userID).First(&totp).Error
	if err != nil {
		return nil, err
	}
	return &totp, nil
}

// Create creates a new TOTP config.
func (r *GormTOTPRepository) Create(ctx context.Context, totp *models.UserTOTP) error {
	return r.db.WithContext(ctx).Create(totp).Error
}

// Update updates a TOTP config.
func (r *GormTOTPRepository) Update(ctx context.Context, totp *models.UserTOTP) error {
	return r.db.WithContext(ctx).Save(totp).Error
}

// Delete deletes a TOTP config.
func (r *GormTOTPRepository) Delete(ctx context.Context, userID uuid.UUID) error {
	return r.db.WithContext(ctx).Where("user_id = ?", userID).Delete(&models.UserTOTP{}).Error
}

// ClaimStep atomically advances last_used_step; the database decides the winner.
func (r *GormTOTPRepository) ClaimStep(ctx context.Context, userID uuid.UUID, step int64) (bool, error) {
	// Raw SQL: the model field is read-only for GORM's update builder.
	res := r.db.WithContext(ctx).Exec(
		"UPDATE user_totps SET last_used_step = ? WHERE user_id = ? AND (last_used_step IS NULL OR last_used_step < ?)",
		step, userID, step,
	)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}

// ReplaceBackupCodes swaps the backup codes if they are unchanged since they were read.
func (r *GormTOTPRepository) ReplaceBackupCodes(ctx context.Context, userID uuid.UUID, oldCodes, newCodes string) (bool, error) {
	res := r.db.WithContext(ctx).Exec(
		"UPDATE user_totps SET backup_codes = ?, updated_at = CURRENT_TIMESTAMP WHERE user_id = ? AND backup_codes = ?",
		newCodes, userID, oldCodes,
	)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}
