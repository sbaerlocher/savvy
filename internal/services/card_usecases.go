package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"savvy/internal/database"
	"savvy/internal/logsafe"
	"savvy/internal/models"
	"savvy/internal/repository"
	"savvy/internal/validation"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// CardCreateInput is the input for CreateForUser. Nil optional fields take their defaults.
type CardCreateInput struct {
	MerchantID      *string // existing merchant; empty counts as not set
	NewMerchantName *string
	Program         *string
	CardNumber      string
	BarcodeType     *string // default CODE128
	Notes           *string
	Status          *string // default active
}

// CardUpdateInput is a partial update; nil fields keep their current value.
type CardUpdateInput struct {
	MerchantID *string // empty removes the merchant
	// NewMerchantName selects an existing merchant by name (never creates one).
	// Only used when MerchantID is nil; blank counts as not set. The REST API
	// does not set it.
	NewMerchantName *string
	Program         *string
	CardNumber      *string
	BarcodeType     *string
	Notes           *string
	Status          *string
}

// CardCreateResult is the outcome of CreateForUser.
type CardCreateResult struct {
	Card *models.Card
	// SharedDuplicate is a card with the same number and merchant that someone
	// else shared with the user (owner preloaded). Advisory only.
	SharedDuplicate *models.Card
}

// CardUpdateResult is the outcome of UpdateForUser.
type CardUpdateResult struct {
	Card        *models.Card
	Permissions *ResourcePermissions
	// Duplicate is another card of the user with the new number. Advisory only.
	Duplicate *models.Card
}

// ListForUser returns the user's owned and shared cards. perPage <= 0 returns
// all of them in one page.
func (s *CardService) ListForUser(ctx context.Context, userID uuid.UUID, page, perPage int) (*repository.PaginatedResult[models.Card], error) {
	if perPage > 0 {
		return s.GetUserCardsPaginated(ctx, userID, page, perPage)
	}
	cards, err := s.GetUserCards(ctx, userID)
	if err != nil {
		return nil, err
	}
	return &repository.PaginatedResult[models.Card]{Items: cards, Total: int64(len(cards))}, nil
}

// GetForUser returns a card the user may view, with the user's permissions.
// Errors: ErrForbidden, ErrCardNotFound.
func (s *CardService) GetForUser(ctx context.Context, userID, cardID uuid.UUID) (*models.Card, *ResourcePermissions, error) {
	perms, err := s.authz.CheckCardAccess(ctx, userID, cardID)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", ErrForbidden, err)
	}
	card, err := s.GetCard(ctx, cardID)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", ErrCardNotFound, err)
	}
	return card, perms, nil
}

// CreateForUser validates the input and creates a card owned by the user.
// Errors: *ValidationError, *DuplicateCardError, *ServerError. If only the
// reload after the insert fails, the result (with the unreloaded card) is
// returned together with the *ServerError.
func (s *CardService) CreateForUser(ctx context.Context, userID uuid.UUID, in CardCreateInput) (*CardCreateResult, error) {
	if err := validateCardCreateInput(in); err != nil {
		return nil, err
	}

	// An existing merchant is resolved before the duplicate checks to preserve
	// merchant errors. Only a new merchant has to wait until they have passed.
	var merchantID *uuid.UUID
	var merchantName string
	if in.MerchantID != nil && *in.MerchantID != "" {
		merchant, err := existingMerchant(ctx, s.merchants, *in.MerchantID, "Invalid merchant ID")
		if err != nil {
			if errors.Is(err, ErrInvalidMerchantID) {
				slog.WarnContext(ctx, "failed to parse merchant ID")
			}
			return nil, err
		}
		merchantID, merchantName = &merchant.ID, merchant.Name
	}

	if dup := s.activeDuplicate(ctx, in.CardNumber, userID); dup != nil {
		return nil, dup
	}
	if dup := s.deletedDuplicate(ctx, in.CardNumber, userID); dup != nil {
		return nil, dup
	}

	if merchantID == nil {
		// Validation guarantees a name here: a non-empty merchant ID was resolved above.
		merchant, err := s.merchants.GetOrCreateByName(ctx, *in.NewMerchantName)
		if err != nil {
			slog.ErrorContext(ctx, "failed to create merchant", "name", logsafe.String(*in.NewMerchantName), "error", logsafe.Error(err))
			return nil, &ServerError{Message: "Failed to create merchant", Err: err}
		}
		merchantID, merchantName = &merchant.ID, merchant.Name
	}

	shared, err := s.CheckSharedDuplicate(ctx, in.CardNumber, merchantID, userID)
	if err != nil {
		slog.ErrorContext(ctx, "failed to check shared duplicate", "error", err)
	}

	card := &models.Card{
		UserID:       &userID,
		MerchantID:   merchantID,
		MerchantName: merchantName,
		Program:      valueOr(in.Program, ""),
		CardNumber:   in.CardNumber,
		BarcodeType:  valueOr(in.BarcodeType, "CODE128"),
		Status:       valueOr(in.Status, "active"),
		Notes:        valueOr(in.Notes, ""),
	}

	if err := s.CreateCard(ctx, card); err != nil {
		if database.IsDuplicateError(err) {
			// TOCTOU race: a concurrent request inserted the same number.
			if dup := s.activeDuplicate(ctx, in.CardNumber, userID); dup != nil {
				return nil, dup
			}
		}
		slog.ErrorContext(ctx, "failed to create card", "error", err)
		return nil, &ServerError{Message: "Failed to create card", Err: err}
	}

	reloaded, err := s.GetCard(ctx, card.ID)
	if err != nil {
		slog.ErrorContext(ctx, "failed to reload card after creation", "card_id", card.ID, "error", err)
		return &CardCreateResult{Card: card, SharedDuplicate: shared},
			&ServerError{Message: "Card created but failed to reload", Err: err}
	}

	return &CardCreateResult{Card: reloaded, SharedDuplicate: shared}, nil
}

// UpdateForUser applies a partial update to a card the user may edit.
// Errors: ErrForbidden, ErrCardNotFound, *ValidationError, *ServerError. The
// *ServerError wraps ErrDuplicate if the owner already has a card with the number.
func (s *CardService) UpdateForUser(ctx context.Context, userID, cardID uuid.UUID, in CardUpdateInput) (*CardUpdateResult, error) {
	perms, err := s.authz.CheckCardAccess(ctx, userID, cardID)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrForbidden, err)
	}
	if !perms.CanEdit {
		return nil, ErrForbidden
	}

	if err := validateLengths(
		lengthCheck{in.CardNumber, "card_number"},
		lengthCheck{in.Notes, "notes"},
		lengthCheck{in.Program, "program"},
		lengthCheck{in.NewMerchantName, "name"},
	); err != nil {
		return nil, err
	}

	card, err := s.GetCard(ctx, cardID)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCardNotFound, err)
	}

	columns, err := s.applyCardUpdate(ctx, card, in)
	if err != nil {
		return nil, err
	}

	var duplicate *models.Card
	if in.CardNumber != nil && *in.CardNumber != "" {
		duplicate, err = s.CheckDuplicate(ctx, card.CardNumber, userID, &cardID)
		if err != nil {
			slog.WarnContext(ctx, "failed to check duplicate", "error", err)
		}
		if duplicate != nil {
			slog.InfoContext(ctx, "duplicate card detected during update", "existing_id", duplicate.ID)
		}
	}

	// Only the columns of this request are written: a full save would undo a
	// concurrent change to another field (notes edited in the browser while
	// an agent sets the status).
	if len(columns) > 0 {
		err = checkCardForSave(card)
		if err == nil {
			err = s.repo.UpdateFields(ctx, card, columns...)
		}
		if database.IsDuplicateError(err) {
			err = fmt.Errorf("%w: %w", ErrDuplicate, err)
		}
		if err != nil {
			slog.ErrorContext(ctx, "failed to update card", "card_id", cardID, "error", err)
			return nil, &ServerError{Message: "Failed to update card", Err: err}
		}
	}

	card, err = s.GetCard(ctx, cardID)
	if err != nil {
		slog.ErrorContext(ctx, "failed to reload card after update", "card_id", cardID, "error", err)
		return nil, &ServerError{Message: "Card updated but failed to reload", Err: err}
	}

	return &CardUpdateResult{Card: card, Permissions: perms, Duplicate: duplicate}, nil
}

// applyCardUpdate sets the fields given in in and returns their columns.
func (s *CardService) applyCardUpdate(ctx context.Context, card *models.Card, in CardUpdateInput) ([]string, error) {
	var columns []string
	if in.MerchantID != nil {
		card.MerchantID, card.MerchantName = nil, ""
		if *in.MerchantID != "" {
			merchant, err := existingMerchant(ctx, s.merchants, *in.MerchantID, "Invalid merchant ID format")
			if err != nil {
				return nil, err
			}
			card.MerchantID, card.MerchantName = &merchant.ID, merchant.Name
		}
		// Drop the old preloaded relation; the reload after the update
		// fetches the new one.
		card.Merchant = nil
		columns = append(columns, "merchant_id", "merchant_name")
	} else if name := strings.TrimSpace(valueOr(in.NewMerchantName, "")); name != "" {
		// Lookup only: an update never creates a merchant.
		merchant, err := merchantByName(ctx, s.merchants, name)
		if err != nil {
			return nil, err
		}
		card.MerchantID, card.MerchantName = &merchant.ID, merchant.Name
		card.Merchant = nil
		columns = append(columns, "merchant_id", "merchant_name")
	}
	if in.Program != nil {
		card.Program = *in.Program
		columns = append(columns, "program")
	}
	if in.CardNumber != nil {
		card.CardNumber = *in.CardNumber
		columns = append(columns, "card_number")
	}
	if in.BarcodeType != nil {
		if err := checkEnum(*in.BarcodeType, validation.ValidBarcodeTypes, "barcode_type"); err != nil {
			return nil, err
		}
		card.BarcodeType = *in.BarcodeType
		columns = append(columns, "barcode_type")
	}
	if in.Notes != nil {
		card.Notes = *in.Notes
		columns = append(columns, "notes")
	}
	if in.Status != nil {
		if err := checkEnum(*in.Status, validation.ValidCardStatuses, "status"); err != nil {
			return nil, err
		}
		card.Status = *in.Status
		columns = append(columns, "status")
	}
	return columns, nil
}

func existingMerchant(ctx context.Context, merchants MerchantServiceInterface, rawID, invalidMessage string) (*models.Merchant, error) {
	id, err := uuid.Parse(rawID)
	if err != nil {
		return nil, &ValidationError{Code: "invalid_merchant_id", Message: invalidMessage, Err: ErrInvalidMerchantID}
	}
	merchant, err := merchants.GetMerchantByID(ctx, id)
	if err != nil {
		slog.ErrorContext(ctx, "failed to get merchant", "merchant_id", id, "error", err)
		return nil, &ValidationError{Code: "invalid_merchant", Message: "Merchant not found", Err: ErrMerchantNotFound}
	}
	return merchant, nil
}

// merchantByName looks up an existing merchant; it never creates one.
func merchantByName(ctx context.Context, merchants MerchantServiceInterface, name string) (*models.Merchant, error) {
	merchant, err := merchants.GetMerchantByName(ctx, name)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, &ValidationError{Code: "invalid_merchant", Message: "Merchant not found", Err: ErrMerchantNotFound}
		}
		slog.ErrorContext(ctx, "failed to load merchant", "name", logsafe.String(name), "error", logsafe.Error(err))
		return nil, &ServerError{Message: "Failed to load merchant", Err: err}
	}
	return merchant, nil
}

// activeDuplicate and deletedDuplicate log and ignore lookup errors, leaving the
// database constraint as the fallback.
func (s *CardService) activeDuplicate(ctx context.Context, cardNumber string, userID uuid.UUID) *DuplicateCardError {
	card, err := s.CheckDuplicate(ctx, cardNumber, userID, nil)
	if err != nil {
		slog.ErrorContext(ctx, "failed to check duplicate", "error", err)
	}
	if card == nil {
		return nil
	}
	slog.InfoContext(ctx, "duplicate card blocked", "existing_id", card.ID)
	return duplicateCardError(card, false, "A card with this number already exists")
}

func (s *CardService) deletedDuplicate(ctx context.Context, cardNumber string, userID uuid.UUID) *DuplicateCardError {
	card, err := s.FindDeletedDuplicate(ctx, cardNumber, userID)
	if err != nil {
		slog.ErrorContext(ctx, "failed to check deleted duplicate", "error", err)
	}
	if card == nil {
		return nil
	}
	return duplicateCardError(card, true, "A soft-deleted card with this number exists and can be restored")
}

func duplicateCardError(card *models.Card, deleted bool, message string) *DuplicateCardError {
	return &DuplicateCardError{
		Deleted:      deleted,
		ExistingID:   card.ID,
		MerchantName: card.MerchantName,
		CardNumber:   card.CardNumber,
		Message:      message,
	}
}

func validateCardCreateInput(in CardCreateInput) error {
	if strings.TrimSpace(in.CardNumber) == "" {
		return &ValidationError{Code: "missing_fields", Message: "Card number is required"}
	}
	if err := validateLengths(
		lengthCheck{&in.CardNumber, "card_number"},
		lengthCheck{in.Notes, "notes"},
		lengthCheck{in.Program, "program"},
		lengthCheck{in.NewMerchantName, "name"},
	); err != nil {
		return err
	}
	if strings.TrimSpace(valueOr(in.MerchantID, "")) == "" && strings.TrimSpace(valueOr(in.NewMerchantName, "")) == "" {
		return &ValidationError{Code: "missing_merchant", Message: "Merchant is required: select an existing merchant or enter a new merchant name"}
	}
	if err := checkEnum(valueOr(in.BarcodeType, "CODE128"), validation.ValidBarcodeTypes, "barcode_type"); err != nil {
		return err
	}
	return checkEnum(valueOr(in.Status, "active"), validation.ValidCardStatuses, "status")
}

type lengthCheck struct {
	value *string
	field string
}

func validateLengths(checks ...lengthCheck) error {
	for _, c := range checks {
		if err := validation.ValidateStringLengthPtr(c.value, c.field); err != nil {
			return &ValidationError{Code: "field_too_long", Message: err.Error()}
		}
	}
	return nil
}

func checkEnum(value string, allowed map[string]bool, field string) error {
	if !allowed[value] {
		return &ValidationError{Code: "invalid_" + field, Message: fmt.Sprintf("Invalid %s value: %q", field, value)}
	}
	return nil
}

func valueOr(s *string, fallback string) string {
	if s == nil {
		return fallback
	}
	return *s
}
