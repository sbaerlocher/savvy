package services

import (
	"context"
	"log/slog"
	"savvy/internal/database"
	"savvy/internal/logsafe"
	"savvy/internal/models"
	"savvy/internal/validation"
	"slices"
	"time"

	"github.com/google/uuid"
)

// VoucherCreateInput is the input for CreateForUser. Nil optional fields take their defaults.
type VoucherCreateInput struct {
	MerchantID        *string // existing merchant; blank counts as not set
	NewMerchantName   *string
	Code              string
	Type              string
	Value             float64 // ignored for type free
	Currency          *string // default CHF
	MinPurchaseAmount *float64
	ValidFrom         time.Time
	ValidUntil        time.Time
	UsageLimitType    *string // default single_use
	BarcodeType       *string // default CODE128
	Description       *string
}

// VoucherUpdateInput is a partial update; nil fields keep their current value.
type VoucherUpdateInput struct {
	MerchantID        *string
	MerchantName      *string // existing merchant by name, only used without MerchantID
	Code              *string
	Type              *string
	Value             *float64
	Currency          *string
	MinPurchaseAmount *float64
	ValidFrom         *time.Time
	ValidUntil        *time.Time
	UsageLimitType    *string
	BarcodeType       *string
	Description       *string // empty removes it
}

// GetForUser returns a voucher the user may view, with the user's permissions.
// Errors: ErrForbidden, ErrVoucherNotFound, *ServerError.
func (s *VoucherService) GetForUser(ctx context.Context, userID, voucherID uuid.UUID) (*models.Voucher, *ResourcePermissions, error) {
	perms, err := s.authz.CheckVoucherAccess(ctx, userID, voucherID)
	if err != nil {
		return nil, nil, loadError(ctx, err, ErrVoucherNotFound)
	}
	voucher, err := s.GetVoucher(ctx, voucherID)
	if err != nil {
		return nil, nil, loadError(ctx, err, ErrVoucherNotFound)
	}
	return voucher, perms, nil
}

// CreateForUser validates the input and creates a voucher owned by the user.
// Errors: *ValidationError, ErrDuplicate, *ServerError. If only the reload
// after the insert fails, the voucher is returned without its relations.
func (s *VoucherService) CreateForUser(ctx context.Context, userID uuid.UUID, in VoucherCreateInput) (*models.Voucher, error) {
	if err := requireText(in.Code, "code"); err != nil {
		return nil, err
	}
	if err := validateLengths(
		lengthCheck{&in.Code, "code"},
		lengthCheck{in.Description, "description"},
		lengthCheck{in.NewMerchantName, "name"},
	); err != nil {
		return nil, err
	}
	voucher := &models.Voucher{
		UserID:         &userID,
		Code:           in.Code,
		Type:           in.Type,
		Value:          in.Value,
		Currency:       valueOr(in.Currency, "CHF"),
		ValidFrom:      in.ValidFrom,
		ValidUntil:     in.ValidUntil,
		UsageLimitType: valueOr(in.UsageLimitType, "single_use"),
		BarcodeType:    valueOr(in.BarcodeType, "CODE128"),
		Description:    valueOr(in.Description, ""),
	}
	if in.MinPurchaseAmount != nil {
		voucher.MinPurchaseAmount = *in.MinPurchaseAmount
	}
	if err := validateVoucherFields(voucher); err != nil {
		return nil, err
	}

	merchant, err := merchantForCreate(ctx, s.merchants, in.MerchantID, in.NewMerchantName, func() error {
		return rejectDuplicate(ctx,
			func() (*models.Voucher, error) { return s.CheckDuplicate(ctx, in.Code, userID, nil) },
			func() (*models.Voucher, error) { return s.FindDeletedDuplicate(ctx, in.Code, userID) })
	})
	if err != nil {
		return nil, err
	}
	voucher.MerchantID, voucher.MerchantName = &merchant.ID, merchant.Name

	if err := s.CreateVoucher(ctx, voucher); err != nil {
		if database.IsDuplicateError(err) {
			return nil, ErrDuplicate
		}
		slog.ErrorContext(ctx, "failed to create voucher", "error", logsafe.Error(err))
		return nil, &ServerError{Message: "Failed to create voucher", Err: err}
	}

	reloaded, err := s.GetVoucher(ctx, voucher.ID)
	if err != nil {
		slog.ErrorContext(ctx, "failed to reload voucher after creation", "voucher_id", voucher.ID, "error", logsafe.Error(err))
		return voucher, nil
	}
	return reloaded, nil
}

// UpdateForUser applies a partial update to a voucher the user may edit.
// Errors: ErrForbidden, ErrVoucherNotFound, *ValidationError, ErrDuplicate, *ServerError.
func (s *VoucherService) UpdateForUser(ctx context.Context, userID, voucherID uuid.UUID, in VoucherUpdateInput) (*models.Voucher, *ResourcePermissions, error) {
	voucher, perms, err := s.GetForUser(ctx, userID, voucherID)
	if err != nil {
		return nil, nil, err
	}
	if !perms.CanEdit {
		return nil, nil, ErrForbidden
	}
	if err := s.checkNewCode(ctx, voucher, in.Code); err != nil {
		return nil, nil, err
	}
	if err := validateLengths(lengthCheck{in.Description, "description"}); err != nil {
		return nil, nil, err
	}

	merchant, err := merchantForUpdate(ctx, s.merchants, in.MerchantID, in.MerchantName)
	if err != nil {
		return nil, nil, err
	}
	columns := applyVoucherUpdate(voucher, merchant, in)
	if len(columns) == 0 {
		return voucher, perms, nil
	}
	if err := validateVoucherFields(voucher, columns...); err != nil {
		return nil, nil, err
	}

	// Only the columns of this request are written, see CardService.UpdateForUser.
	if err := s.repo.UpdateFields(ctx, voucher, columns...); err != nil {
		if database.IsDuplicateError(err) {
			return nil, nil, ErrDuplicate
		}
		slog.ErrorContext(ctx, "failed to update voucher", "voucher_id", voucherID, "error", logsafe.Error(err))
		return nil, nil, &ServerError{Message: "Failed to update voucher", Err: err}
	}
	voucher, err = s.GetVoucher(ctx, voucherID)
	if err != nil {
		slog.ErrorContext(ctx, "failed to reload voucher after update", "voucher_id", voucherID, "error", logsafe.Error(err))
		return nil, nil, &ServerError{Message: "Voucher updated but failed to reload", Err: err}
	}
	return voucher, perms, nil
}

// checkNewCode validates a changed code. The code is unique per owner.
func (s *VoucherService) checkNewCode(ctx context.Context, voucher *models.Voucher, code *string) error {
	if code == nil {
		return nil
	}
	if err := requireText(*code, "code"); err != nil {
		return err
	}
	if err := validateLengths(lengthCheck{code, "code"}); err != nil || voucher.UserID == nil {
		return err
	}
	return rejectDuplicate(ctx, func() (*models.Voucher, error) {
		return s.CheckDuplicate(ctx, *code, *voucher.UserID, &voucher.ID)
	})
}

// applyVoucherUpdate sets the given fields and returns their columns.
func applyVoucherUpdate(voucher *models.Voucher, merchant *models.Merchant, in VoucherUpdateInput) []string {
	var columns []string
	if merchant != nil {
		// Drop the preloaded relation: GORM would write its ID back.
		voucher.MerchantID, voucher.MerchantName, voucher.Merchant = &merchant.ID, merchant.Name, nil
		columns = append(columns, "merchant_id", "merchant_name")
	}
	for _, text := range []struct {
		value  *string
		field  *string
		column string
	}{
		{in.Code, &voucher.Code, "code"},
		{in.Description, &voucher.Description, "description"},
		{in.BarcodeType, &voucher.BarcodeType, "barcode_type"},
	} {
		if text.value != nil {
			*text.field = *text.value
			columns = append(columns, text.column)
		}
	}
	if in.Type != nil {
		voucher.Type = *in.Type
		columns = append(columns, "type")
	}
	if in.Value != nil {
		voucher.Value = *in.Value
	}
	if in.Type != nil || in.Value != nil {
		// The type decides whether there is a value; free resets it to 0.
		columns = append(columns, "value")
	}
	if in.Currency != nil {
		voucher.Currency = *in.Currency
		columns = append(columns, "currency")
	}
	if in.MinPurchaseAmount != nil {
		voucher.MinPurchaseAmount = *in.MinPurchaseAmount
		columns = append(columns, "min_purchase_amount")
	}
	if in.ValidFrom != nil {
		voucher.ValidFrom = *in.ValidFrom
		columns = append(columns, "valid_from")
	}
	if in.ValidUntil != nil {
		voucher.ValidUntil = *in.ValidUntil
		columns = append(columns, "valid_until")
	}
	if in.UsageLimitType != nil {
		voucher.UsageLimitType = *in.UsageLimitType
		columns = append(columns, "usage_limit_type")
	}
	return columns
}

// validateVoucherFields checks the fields an agent can set and resets the value
// of a free voucher. Given columns limit the checks to these: an imported
// voucher may miss a date, which must not block a change to another field.
func validateVoucherFields(v *models.Voucher, columns ...string) error {
	check := func(column string) bool { return len(columns) == 0 || slices.Contains(columns, column) }
	for _, enum := range []struct {
		column, value string
		allowed       map[string]bool
	}{
		{"type", v.Type, validation.ValidVoucherTypes},
		{"currency", v.Currency, validation.ValidCurrencies},
		{"usage_limit_type", v.UsageLimitType, validation.ValidUsageLimitTypes},
		{"barcode_type", v.BarcodeType, validation.ValidBarcodeTypes},
	} {
		if !check(enum.column) {
			continue
		}
		if err := requireEnum(enum.value, enum.allowed, enum.column); err != nil {
			return err
		}
	}
	if check("value") {
		if err := validateVoucherValue(v); err != nil {
			return err
		}
	}
	if check("min_purchase_amount") {
		if err := requireAmount(v.MinPurchaseAmount, "min_purchase_amount"); err != nil {
			return err
		}
	}
	return validateVoucherDates(v, check("valid_from"), check("valid_until"))
}

func validateVoucherValue(v *models.Voucher) error {
	if !validation.VoucherValueRequired(v.Type) {
		v.Value = 0
		return nil
	}
	if v.Value <= 0 {
		return &ValidationError{Code: "invalid_value", Message: "value must be greater than 0"}
	}
	return requireAmount(v.Value, "value")
}

func validateVoucherDates(v *models.Voucher, checkFrom, checkUntil bool) error {
	if (checkFrom && v.ValidFrom.IsZero()) || (checkUntil && v.ValidUntil.IsZero()) {
		return &ValidationError{Code: "missing_fields", Message: "valid_from and valid_until are required"}
	}
	// A date missing in storage has nothing to compare with.
	if (checkFrom || checkUntil) && !v.ValidUntil.IsZero() && v.ValidFrom.After(v.ValidUntil) {
		return &ValidationError{Code: "invalid_date", Message: "valid_from must be before valid_until"}
	}
	return nil
}
