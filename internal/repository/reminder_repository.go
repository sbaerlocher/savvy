// Package repository defines data access interfaces.
package repository

import (
	"context"
	"errors"
	"savvy/internal/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrReminderAlreadySent is returned by MarkSent when another caller (for
// example a second replica running the same check) already claimed the reminder.
var ErrReminderAlreadySent = errors.New("reminder already sent")

// ReminderRepository defines the interface for expiry reminder tracking.
type ReminderRepository interface {
	// HasBeenSent checks if a reminder has already been sent for a resource
	HasBeenSent(ctx context.Context, userID uuid.UUID, resourceType string, resourceID uuid.UUID, daysBefore int) (bool, error)

	// MarkSent claims a reminder. It returns ErrReminderAlreadySent when the
	// row already exists, so callers must call it before sending and send only
	// when it returns nil.
	MarkSent(ctx context.Context, reminder *models.ExpiryReminderSent) error

	// Release gives a claim taken by MarkSent back, so a later check can retry
	// a reminder that could not be delivered.
	Release(ctx context.Context, reminder *models.ExpiryReminderSent) error
}

// reminderRepository implements ReminderRepository using GORM.
type reminderRepository struct {
	db *gorm.DB
}

// NewReminderRepository creates a new reminder repository.
func NewReminderRepository(db *gorm.DB) ReminderRepository {
	return &reminderRepository{db: db}
}

// HasBeenSent checks if a reminder has already been sent.
func (r *reminderRepository) HasBeenSent(ctx context.Context, userID uuid.UUID, resourceType string, resourceID uuid.UUID, daysBefore int) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Model(&models.ExpiryReminderSent{}).
		Where("user_id = ? AND resource_type = ? AND resource_id = ? AND days_before = ?",
			userID, resourceType, resourceID, daysBefore).
		Count(&count).Error
	return count > 0, err
}

// MarkSent claims a reminder. The unique constraint expiry_reminders_sent_unique
// (user_id, resource_type, resource_id, days_before) decides which of several
// concurrent callers wins; the losers get ErrReminderAlreadySent.
func (r *reminderRepository) MarkSent(ctx context.Context, reminder *models.ExpiryReminderSent) error {
	result := r.db.WithContext(ctx).
		Clauses(clause.OnConflict{DoNothing: true}).
		Create(reminder)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrReminderAlreadySent
	}
	return nil
}

// Release deletes the claim row for the reminder's key.
func (r *reminderRepository) Release(ctx context.Context, reminder *models.ExpiryReminderSent) error {
	return r.db.WithContext(ctx).
		Where("user_id = ? AND resource_type = ? AND resource_id = ? AND days_before = ?",
			reminder.UserID, reminder.ResourceType, reminder.ResourceID, reminder.DaysBefore).
		Delete(&models.ExpiryReminderSent{}).Error
}
