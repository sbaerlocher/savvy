// Package services contains business logic.
package services

import (
	"context"
	"fmt"
	"log/slog"
	"savvy/internal/audit"
	"savvy/internal/email"
	"savvy/internal/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// AccountServiceInterface defines account management operations.
type AccountServiceInterface interface {
	DeleteAccount(ctx context.Context, userID uuid.UUID) error
}

// AccountService implements AccountServiceInterface.
type AccountService struct {
	db           *gorm.DB
	userService  UserServiceInterface
	emailService email.ServiceInterface
}

// NewAccountService creates a new account service.
func NewAccountService(db *gorm.DB, userService UserServiceInterface, emailService email.ServiceInterface) AccountServiceInterface {
	return &AccountService{
		db:           db,
		userService:  userService,
		emailService: emailService,
	}
}

// DeleteAccount permanently deletes a user account and all associated data.
// This is a GDPR-compliant hard delete operation.
func (s *AccountService) DeleteAccount(ctx context.Context, userID uuid.UUID) error {
	// Get user before deletion for confirmation email
	user, err := s.userService.GetUserByID(ctx, userID)
	if err != nil {
		return fmt.Errorf("get user: %w", err)
	}

	userEmail := user.Email
	userName := user.FirstName
	userLanguage := user.Language

	// Run all deletions in a single transaction. The audit hook must not
	// snapshot the purged rows (card numbers, codes, gift card PINs) into
	// audit_logs; the account_deleted entry below is the audit record.
	err = s.db.WithContext(audit.WithoutDeletionSnapshots(ctx)).Transaction(func(tx *gorm.DB) error {
		// Stage 1: Delete incoming shares (shared WITH this user)
		if err := tx.Unscoped().Where("shared_with_id = ?", userID).Delete(&models.CardShare{}).Error; err != nil {
			return fmt.Errorf("delete card shares (incoming): %w", err)
		}
		if err := tx.Unscoped().Where("shared_with_id = ?", userID).Delete(&models.VoucherShare{}).Error; err != nil {
			return fmt.Errorf("delete voucher shares (incoming): %w", err)
		}
		if err := tx.Unscoped().Where("shared_with_id = ?", userID).Delete(&models.GiftCardShare{}).Error; err != nil {
			return fmt.Errorf("delete gift card shares (incoming): %w", err)
		}

		// Stage 2: Delete user preferences
		if err := tx.Unscoped().Where("user_id = ?", userID).Delete(&models.UserFavorite{}).Error; err != nil {
			return fmt.Errorf("delete favorites: %w", err)
		}
		if err := tx.Unscoped().Where("user_id = ?", userID).Delete(&models.Notification{}).Error; err != nil {
			return fmt.Errorf("delete notifications: %w", err)
		}

		// Stage 3: Delete owned resource shares (shares OF user's resources)
		// Get IDs of user's cards/vouchers/gift cards
		var cardIDs []uuid.UUID
		tx.Model(&models.Card{}).Unscoped().Where("user_id = ?", userID).Pluck("id", &cardIDs)
		if len(cardIDs) > 0 {
			if err := tx.Unscoped().Where("card_id IN ?", cardIDs).Delete(&models.CardShare{}).Error; err != nil {
				return fmt.Errorf("delete card shares (outgoing): %w", err)
			}
		}

		var voucherIDs []uuid.UUID
		tx.Model(&models.Voucher{}).Unscoped().Where("user_id = ?", userID).Pluck("id", &voucherIDs)
		if len(voucherIDs) > 0 {
			if err := tx.Unscoped().Where("voucher_id IN ?", voucherIDs).Delete(&models.VoucherShare{}).Error; err != nil {
				return fmt.Errorf("delete voucher shares (outgoing): %w", err)
			}
		}

		var giftCardIDs []uuid.UUID
		tx.Model(&models.GiftCard{}).Unscoped().Where("user_id = ?", userID).Pluck("id", &giftCardIDs)
		if len(giftCardIDs) > 0 {
			if err := tx.Unscoped().Where("gift_card_id IN ?", giftCardIDs).Delete(&models.GiftCardShare{}).Error; err != nil {
				return fmt.Errorf("delete gift card shares (outgoing): %w", err)
			}
			// Delete transactions of user's gift cards
			if err := tx.Unscoped().Where("gift_card_id IN ?", giftCardIDs).Delete(&models.GiftCardTransaction{}).Error; err != nil {
				return fmt.Errorf("delete gift card transactions: %w", err)
			}
		}

		// Stage 4: Delete owned resources
		if err := tx.Unscoped().Where("user_id = ?", userID).Delete(&models.Card{}).Error; err != nil {
			return fmt.Errorf("delete cards: %w", err)
		}
		if err := tx.Unscoped().Where("user_id = ?", userID).Delete(&models.Voucher{}).Error; err != nil {
			return fmt.Errorf("delete vouchers: %w", err)
		}
		if err := tx.Unscoped().Where("user_id = ?", userID).Delete(&models.GiftCard{}).Error; err != nil {
			return fmt.Errorf("delete gift cards: %w", err)
		}

		// Stage 5: Delete email tokens
		if err := tx.Unscoped().Where("user_id = ?", userID).Delete(&models.EmailToken{}).Error; err != nil {
			return fmt.Errorf("delete email tokens: %w", err)
		}

		// Stage 5a: Delete push subscriptions
		if err := tx.Unscoped().Where("user_id = ?", userID).Delete(&models.PushSubscription{}).Error; err != nil {
			return fmt.Errorf("delete push subscriptions: %w", err)
		}

		// Stage 5b: Delete TOTP data (encrypted secrets, backup codes)
		if err := tx.Unscoped().Where("user_id = ?", userID).Delete(&models.UserTOTP{}).Error; err != nil {
			return fmt.Errorf("delete TOTP data: %w", err)
		}

		// Stage 5c: Delete server-side sessions
		// Stage 5c2: Delete OAuth grants, authorization codes and MCP tool calls
		if err := deleteLoginData(tx, userID); err != nil {
			return err
		}

		// Stage 5d: Delete expiry reminder tracking
		if err := tx.Unscoped().Where("user_id = ?", userID).Delete(&models.ExpiryReminderSent{}).Error; err != nil {
			return fmt.Errorf("delete expiry reminders: %w", err)
		}

		// Stage 6: Create audit log entry before deleting user
		auditLog := &models.AuditLog{
			UserID:       &userID,
			Action:       "account_deleted",
			ResourceType: "users",
			ResourceID:   userID,
			// resource_data is a jsonb column; an empty string is invalid JSON
			// (SQLSTATE 22P02). No snapshot is kept for account deletion, so
			// store an empty object.
			ResourceData: "{}",
		}
		if err := tx.Create(auditLog).Error; err != nil {
			return fmt.Errorf("create audit log: %w", err)
		}

		// Stage 6a: Empty the snapshots that earlier, ordinary deletions took of
		// this user's own resources. The rows keep the audit trail (who, what,
		// when); the copied data would otherwise outlive the account.
		if err := scrubAuditSnapshots(tx, userID, cardIDs, voucherIDs, giftCardIDs); err != nil {
			return err
		}

		// Stage 7: Nullify user references in audit logs (preserve audit trail)
		if err := tx.Model(&models.AuditLog{}).Where("user_id = ?", userID).Update("user_id", nil).Error; err != nil {
			return fmt.Errorf("nullify audit log user references: %w", err)
		}

		// Stage 8: Nullify created_by_user_id in remaining gift card transactions (from other users' gift cards).
		// Unscoped: soft-deleted transactions still reference the user and would
		// otherwise block the hard delete below with a foreign key violation.
		if err := tx.Unscoped().Model(&models.GiftCardTransaction{}).Where("created_by_user_id = ?", userID).Update("created_by_user_id", nil).Error; err != nil {
			return fmt.Errorf("nullify transaction user references: %w", err)
		}

		// Stage 9: Hard delete the user (GDPR)
		if err := tx.Unscoped().Where("id = ?", userID).Delete(&models.User{}).Error; err != nil {
			return fmt.Errorf("delete user: %w", err)
		}

		return nil
	})

	if err != nil {
		slog.Error("Account deletion failed", "user_id", userID, "error", err)
		return err
	}

	slog.Info("Account deleted successfully", "user_id", userID)

	// Send confirmation email (async, non-blocking)
	if s.emailService != nil {
		go func() {
			if sendErr := s.emailService.SendAccountDeletionConfirmation(context.WithoutCancel(ctx), userEmail, userName, userLanguage); sendErr != nil {
				slog.Error("Failed to send account deletion confirmation", "email", userEmail, "error", sendErr)
			}
		}()
	}

	return nil
}

// scrubAuditSnapshots empties the audit snapshots that hold the user's data.
// Snapshots of gift card transactions and of shares carry no user_id, so they
// are matched through the resource they belong to (the user's cards, vouchers
// and gift cards, soft-deleted ones included) or through the user a share was
// made to.
func scrubAuditSnapshots(tx *gorm.DB, userID uuid.UUID, cardIDs, voucherIDs, giftCardIDs []uuid.UUID) error {
	if err := tx.Model(&models.AuditLog{}).
		Where(`resource_data->>'user_id' = @user
			OR resource_data->>'shared_with_id' = @user
			OR resource_data->>'card_id' IN @cards
			OR resource_data->>'voucher_id' IN @vouchers
			OR resource_data->>'gift_card_id' IN @giftCards`,
			map[string]any{
				"user":      userID.String(),
				"cards":     uuidStrings(cardIDs),
				"vouchers":  uuidStrings(voucherIDs),
				"giftCards": uuidStrings(giftCardIDs),
			}).
		Update("resource_data", "{}").Error; err != nil {
		return fmt.Errorf("scrub audit log snapshots: %w", err)
	}
	// Snapshots of transactions the user booked on someone else's gift card
	// stay, but lose the reference to the user (as the live rows do in stage 8).
	if err := tx.Model(&models.AuditLog{}).
		Where("resource_data->>'created_by_user_id' = ?", userID.String()).
		Update("resource_data", gorm.Expr("jsonb_set(resource_data, '{created_by_user_id}', 'null'::jsonb)")).Error; err != nil {
		return fmt.Errorf("scrub audit log transaction authors: %w", err)
	}
	return nil
}

// uuidStrings renders IDs as text for comparison with jsonb ->> values.
func uuidStrings(ids []uuid.UUID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return out
}

// deleteLoginData removes everything that keeps the user signed in: sessions,
// OAuth grants and authorization codes, plus the MCP tool call log that belongs
// to those grants. OAuth clients are registered dynamically and are not owned
// by a user.
func deleteLoginData(tx *gorm.DB, userID uuid.UUID) error {
	if err := tx.Unscoped().Where("user_id = ?", userID).Delete(&models.Session{}).Error; err != nil {
		return fmt.Errorf("delete sessions: %w", err)
	}
	if err := tx.Unscoped().Where("user_id = ?", userID).Delete(&models.OAuthGrant{}).Error; err != nil {
		return fmt.Errorf("delete OAuth grants: %w", err)
	}
	if err := tx.Unscoped().Where("user_id = ?", userID).Delete(&models.OAuthAuthorizationCode{}).Error; err != nil {
		return fmt.Errorf("delete OAuth authorization codes: %w", err)
	}
	if err := tx.Where("user_id = ?", userID).Delete(&models.MCPToolCall{}).Error; err != nil {
		return fmt.Errorf("delete MCP tool calls: %w", err)
	}
	return nil
}
