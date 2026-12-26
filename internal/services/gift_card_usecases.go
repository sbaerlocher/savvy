package services

import (
	"context"
	"fmt"
	"log/slog"
	"savvy/internal/database"
	"savvy/internal/logsafe"
	"savvy/internal/models"
	"savvy/internal/validation"
	"strings"
	"time"

	"github.com/google/uuid"
)

// GiftCardCreateInput is the input for CreateForUser. Nil optional fields take their defaults.
type GiftCardCreateInput struct {
	MerchantID      *string // existing merchant; blank counts as not set
	NewMerchantName *string
	CardNumber      string
	InitialBalance  float64
	Currency        *string // default CHF
	ExpiresAt       *time.Time
}

// GiftCardUpdateInput is a partial update; nil fields keep their current value.
// Balances change through AddBalanceForUser and transactions only.
type GiftCardUpdateInput struct {
	MerchantID   *string
	MerchantName *string // existing merchant by name, only used without MerchantID
	Currency     *string
	ExpiresAt    *time.Time // the zero time removes the expiry date
}

// GetForUser returns a gift card the user may view, with the user's permissions.
// Errors: ErrForbidden, ErrGiftCardNotFound, *ServerError.
func (s *GiftCardService) GetForUser(ctx context.Context, userID, giftCardID uuid.UUID) (*models.GiftCard, *ResourcePermissions, error) {
	perms, err := s.authz.CheckGiftCardAccess(ctx, userID, giftCardID)
	if err != nil {
		return nil, nil, loadError(ctx, err, ErrGiftCardNotFound)
	}
	giftCard, err := s.GetGiftCard(ctx, giftCardID)
	if err != nil {
		return nil, nil, loadError(ctx, err, ErrGiftCardNotFound)
	}
	return giftCard, perms, nil
}

// CreateForUser validates the input and creates a gift card owned by the user.
// Errors: *ValidationError, ErrDuplicate, *ServerError. If only the reload
// after the insert fails, the gift card is returned without its relations.
func (s *GiftCardService) CreateForUser(ctx context.Context, userID uuid.UUID, in GiftCardCreateInput) (*models.GiftCard, error) {
	if strings.TrimSpace(in.CardNumber) == "" {
		return nil, &ValidationError{Code: "missing_fields", Message: "Card number is required"}
	}
	if err := validateLengths(lengthCheck{&in.CardNumber, "card_number"}, lengthCheck{in.NewMerchantName, "name"}); err != nil {
		return nil, err
	}
	if err := requirePositiveMoney(in.InitialBalance, "initial_balance"); err != nil {
		return nil, err
	}
	currency := valueOr(in.Currency, "CHF")
	if err := requireEnum(currency, validation.ValidCurrencies, "currency"); err != nil {
		return nil, err
	}

	merchant, err := merchantForCreate(ctx, s.merchants, in.MerchantID, in.NewMerchantName, func() error {
		return rejectDuplicate(ctx,
			func() (*models.GiftCard, error) { return s.CheckDuplicate(ctx, in.CardNumber, userID, nil) },
			func() (*models.GiftCard, error) { return s.FindDeletedDuplicate(ctx, in.CardNumber, userID) })
	})
	if err != nil {
		return nil, err
	}

	giftCard := &models.GiftCard{
		UserID:         &userID,
		MerchantID:     &merchant.ID,
		MerchantName:   merchant.Name,
		CardNumber:     in.CardNumber,
		InitialBalance: in.InitialBalance,
		CurrentBalance: in.InitialBalance,
		Currency:       currency,
		BarcodeType:    "CODE128",
		ExpiresAt:      in.ExpiresAt,
	}
	if err := s.CreateGiftCard(ctx, giftCard); err != nil {
		if database.IsDuplicateError(err) {
			return nil, ErrDuplicate
		}
		slog.ErrorContext(ctx, "failed to create gift card", "error", logsafe.Error(err))
		return nil, &ServerError{Message: "Failed to create gift card", Err: err}
	}

	reloaded, err := s.GetGiftCard(ctx, giftCard.ID)
	if err != nil {
		slog.ErrorContext(ctx, "failed to reload gift card after creation", "gift_card_id", giftCard.ID, "error", logsafe.Error(err))
		return giftCard, nil
	}
	return reloaded, nil
}

// UpdateForUser applies a partial update to a gift card the user may edit.
// Errors: ErrForbidden, ErrGiftCardNotFound, *ValidationError, *ServerError.
func (s *GiftCardService) UpdateForUser(ctx context.Context, userID, giftCardID uuid.UUID, in GiftCardUpdateInput) (*models.GiftCard, *ResourcePermissions, error) {
	giftCard, perms, err := s.GetForUser(ctx, userID, giftCardID)
	if err != nil {
		return nil, nil, err
	}
	if !perms.CanEdit {
		return nil, nil, ErrForbidden
	}

	merchant, err := merchantForUpdate(ctx, s.merchants, in.MerchantID, in.MerchantName)
	if err != nil {
		return nil, nil, err
	}
	var columns []string
	if merchant != nil {
		// Drop the preloaded relation: GORM would write its ID back.
		giftCard.MerchantID, giftCard.MerchantName, giftCard.Merchant = &merchant.ID, merchant.Name, nil
		columns = append(columns, "merchant_id", "merchant_name")
	}
	if in.Currency != nil {
		if err := requireEnum(*in.Currency, validation.ValidCurrencies, "currency"); err != nil {
			return nil, nil, err
		}
		giftCard.Currency = *in.Currency
		columns = append(columns, "currency")
	}
	if in.ExpiresAt != nil {
		giftCard.ExpiresAt = in.ExpiresAt
		if in.ExpiresAt.IsZero() {
			giftCard.ExpiresAt = nil
		}
		columns = append(columns, "expires_at")
	}
	if len(columns) == 0 {
		return giftCard, perms, nil
	}

	// Only the columns of this request are written, so a concurrent
	// transaction keeps its effect on the balance.
	if err := s.repo.UpdateFields(ctx, giftCard, columns...); err != nil {
		slog.ErrorContext(ctx, "failed to update gift card", "gift_card_id", giftCardID, "error", logsafe.Error(err))
		return nil, nil, &ServerError{Message: "Failed to update gift card", Err: err}
	}
	return s.reloadGiftCard(ctx, giftCardID, perms)
}

// AddBalanceForUser tops up a gift card. Like editing the initial balance in
// the app, it raises initial and current balance: transactions only record
// spending. It needs the permissions to edit the card and its transactions.
// Errors: ErrForbidden, *ValidationError, *ServerError, and
// ErrBalanceAddedNotLoaded when only the reload after the top-up fails.
func (s *GiftCardService) AddBalanceForUser(ctx context.Context, userID, giftCardID uuid.UUID, amount float64) (*models.GiftCard, *ResourcePermissions, error) {
	perms, err := s.authz.CheckGiftCardAccess(ctx, userID, giftCardID)
	if err != nil {
		return nil, nil, loadError(ctx, err, ErrGiftCardNotFound)
	}
	if !perms.CanAddBalance() {
		return nil, nil, ErrForbidden
	}
	if err := requirePositiveMoney(amount, "amount"); err != nil {
		return nil, nil, err
	}

	added, err := s.repo.AddBalance(ctx, giftCardID, amount, validation.MaxMonetaryAmount)
	if err != nil {
		slog.ErrorContext(ctx, "failed to add gift card balance", "gift_card_id", giftCardID, "error", logsafe.Error(err))
		return nil, nil, &ServerError{Message: "Failed to add balance", Err: err}
	}
	if !added {
		// Nothing was written: the card is gone, or the maximum would be exceeded.
		if _, err := s.GetGiftCard(ctx, giftCardID); err != nil {
			return nil, nil, loadError(ctx, err, ErrGiftCardNotFound)
		}
		return nil, nil, &ValidationError{
			Code:    "invalid_amount",
			Message: fmt.Sprintf("the balance would exceed the maximum of %d", validation.MaxMonetaryAmount),
		}
	}
	slog.InfoContext(ctx, "Gift card balance added", "gift_card_id", giftCardID, "user_id", userID, "amount", amount)
	giftCard, perms, err := s.reloadGiftCard(ctx, giftCardID, perms)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", ErrBalanceAddedNotLoaded, err)
	}
	return giftCard, perms, nil
}

func (s *GiftCardService) reloadGiftCard(ctx context.Context, giftCardID uuid.UUID, perms *ResourcePermissions) (*models.GiftCard, *ResourcePermissions, error) {
	giftCard, err := s.GetGiftCard(ctx, giftCardID)
	if err != nil {
		slog.ErrorContext(ctx, "failed to reload gift card after update", "gift_card_id", giftCardID, "error", logsafe.Error(err))
		return nil, nil, &ServerError{Message: "Gift card updated but failed to reload", Err: err}
	}
	return giftCard, perms, nil
}
