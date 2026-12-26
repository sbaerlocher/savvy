package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"savvy/internal/logsafe"
	"savvy/internal/models"
	"savvy/internal/validation"
	"strings"

	"gorm.io/gorm"
)

// Helpers shared by the voucher and gift card use cases. Their error messages
// name fields and limits, never the submitted value: it may be a code.

// loadError keeps a denied access, maps a missing record to notFound and turns
// everything else into a ServerError, so an outage does not read as "not found".
func loadError(ctx context.Context, err, notFound error) error {
	switch {
	case errors.Is(err, ErrForbidden):
		return err
	case errors.Is(err, gorm.ErrRecordNotFound):
		return fmt.Errorf("%w: %w", notFound, err)
	default:
		slog.ErrorContext(ctx, "failed to load entry", "error", logsafe.Error(err))
		return &ServerError{Message: "Failed to load entry", Err: err}
	}
}

// merchantForCreate resolves the merchant of a new entry: an existing one by ID,
// or by name, creating it if unknown. checkDuplicate runs before a merchant is
// created, so a rejected entry leaves none behind.
func merchantForCreate(ctx context.Context, merchants MerchantServiceInterface, id, name *string, checkDuplicate func() error) (*models.Merchant, error) {
	rawID, newName := strings.TrimSpace(valueOr(id, "")), strings.TrimSpace(valueOr(name, ""))
	if rawID == "" && newName == "" {
		return nil, &ValidationError{Code: "missing_merchant", Message: "Merchant is required: select an existing merchant or enter a new merchant name"}
	}
	if rawID != "" {
		merchant, err := existingMerchant(ctx, merchants, rawID, "Invalid merchant ID")
		if err != nil {
			return nil, err
		}
		return merchant, checkDuplicate()
	}
	if err := checkDuplicate(); err != nil {
		return nil, err
	}
	merchant, err := merchants.GetOrCreateByName(ctx, newName)
	if err != nil {
		slog.ErrorContext(ctx, "failed to create merchant", "name", logsafe.String(newName), "error", logsafe.Error(err))
		return nil, &ServerError{Message: "Failed to create merchant", Err: err}
	}
	return merchant, nil
}

// merchantForUpdate resolves an existing merchant by ID or name. It returns nil
// when neither is given and never creates a merchant.
func merchantForUpdate(ctx context.Context, merchants MerchantServiceInterface, id, name *string) (*models.Merchant, error) {
	if rawID := strings.TrimSpace(valueOr(id, "")); rawID != "" {
		return existingMerchant(ctx, merchants, rawID, "Invalid merchant ID format")
	}
	if n := strings.TrimSpace(valueOr(name, "")); n != "" {
		return merchantByName(ctx, merchants, n)
	}
	return nil, nil
}

// rejectDuplicate returns ErrDuplicate if one of the lookups finds an entry.
// Lookup errors are logged and ignored; the unique index is the fallback.
func rejectDuplicate[T any](ctx context.Context, lookups ...func() (*T, error)) error {
	for _, lookup := range lookups {
		found, err := lookup()
		if err != nil {
			slog.ErrorContext(ctx, "failed to check duplicate", "error", logsafe.Error(err))
		}
		if found != nil {
			return ErrDuplicate
		}
	}
	return nil
}

// requireText checks a number or code, which an entry cannot do without.
func requireText(value, field string) error {
	if strings.TrimSpace(value) == "" {
		return &ValidationError{Code: "missing_fields", Message: field + " is required"}
	}
	return nil
}

func requireEnum(value string, allowed map[string]bool, field string) error {
	if !allowed[value] {
		return &ValidationError{Code: "invalid_" + field, Message: "Invalid " + field + " value"}
	}
	return nil
}

func requireAmount(value float64, field string) error {
	if err := validation.ValidateMonetaryAmount(value, field); err != nil {
		return &ValidationError{Code: "invalid_amount", Message: err.Error()}
	}
	return nil
}

// requirePositiveMoney checks a positive amount in whole cents.
func requirePositiveMoney(value float64, field string) error {
	if err := requireAmount(value, field); err != nil {
		return err
	}
	if value <= 0 {
		return &ValidationError{Code: "invalid_amount", Message: field + " must be greater than 0"}
	}
	// Exact on purpose: a rest far below a cent would keep a spent card "active".
	if math.Round(value*100)/100 != value {
		return &ValidationError{Code: "invalid_amount", Message: field + " must have at most two decimals"}
	}
	return nil
}
