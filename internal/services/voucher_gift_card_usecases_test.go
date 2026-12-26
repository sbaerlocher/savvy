package services

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"savvy/internal/models"
)

// Rejected input reaches neither the merchant service nor the repository: both
// are nil here. No message repeats the submitted code or number.
func TestVoucherService_CreateForUser_Rejects(t *testing.T) {
	const code = "SECRET-CODE"
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	valid := func() VoucherCreateInput {
		return VoucherCreateInput{
			NewMerchantName: ptr("Shop"), Code: code, Type: "percentage", Value: 10,
			ValidFrom: from, ValidUntil: from.AddDate(0, 1, 0),
		}
	}
	for name, tt := range map[string]struct {
		mutate func(*VoucherCreateInput)
		code   string
	}{
		"no code":          {func(in *VoucherCreateInput) { in.Code = " " }, "missing_fields"},
		"no merchant":      {func(in *VoucherCreateInput) { in.NewMerchantName = nil }, "missing_merchant"},
		"type":             {func(in *VoucherCreateInput) { in.Type = code }, "invalid_type"},
		"currency":         {func(in *VoucherCreateInput) { in.Currency = ptr(code) }, "invalid_currency"},
		"usage limit":      {func(in *VoucherCreateInput) { in.UsageLimitType = ptr(code) }, "invalid_usage_limit_type"},
		"barcode type":     {func(in *VoucherCreateInput) { in.BarcodeType = ptr(code) }, "invalid_barcode_type"},
		"description":      {func(in *VoucherCreateInput) { in.Description = ptr(strings.Repeat(code, 1000)) }, "field_too_long"},
		"zero value":       {func(in *VoucherCreateInput) { in.Value = 0 }, "invalid_value"},
		"value too high":   {func(in *VoucherCreateInput) { in.Value = 1_000_001 }, "invalid_amount"},
		"negative minimum": {func(in *VoucherCreateInput) { in.MinPurchaseAmount = new(-1.0) }, "invalid_amount"},
		"dates swapped":    {func(in *VoucherCreateInput) { in.ValidUntil = from.AddDate(0, 0, -1) }, "invalid_date"},
	} {
		t.Run(name, func(t *testing.T) {
			in := valid()
			tt.mutate(&in)

			_, err := NewVoucherService(nil, nil, nil).CreateForUser(context.Background(), uuid.New(), in)

			var verr *ValidationError
			require.ErrorAs(t, err, &verr)
			assert.Equal(t, tt.code, verr.Code)
			assert.NotContains(t, verr.Message, code)
		})
	}
}

func TestGiftCardService_CreateForUser_Rejects(t *testing.T) {
	const number = "SECRET-NUMBER"
	for name, tt := range map[string]struct {
		mutate func(*GiftCardCreateInput)
		code   string
	}{
		"no number":     {func(in *GiftCardCreateInput) { in.CardNumber = "" }, "missing_fields"},
		"no merchant":   {func(in *GiftCardCreateInput) { in.NewMerchantName = nil }, "missing_merchant"},
		"currency":      {func(in *GiftCardCreateInput) { in.Currency = ptr(number) }, "invalid_currency"},
		"zero balance":  {func(in *GiftCardCreateInput) { in.InitialBalance = 0 }, "invalid_amount"},
		"half a cent":   {func(in *GiftCardCreateInput) { in.InitialBalance = 1.005 }, "invalid_amount"},
		"above maximum": {func(in *GiftCardCreateInput) { in.InitialBalance = 1_000_001 }, "invalid_amount"},
	} {
		t.Run(name, func(t *testing.T) {
			in := GiftCardCreateInput{NewMerchantName: ptr("Shop"), CardNumber: number, InitialBalance: 50}
			tt.mutate(&in)

			_, err := NewGiftCardService(nil, nil, nil).CreateForUser(context.Background(), uuid.New(), in)

			var verr *ValidationError
			require.ErrorAs(t, err, &verr)
			assert.Equal(t, tt.code, verr.Code)
			assert.NotContains(t, verr.Message, number)
		})
	}
}

func TestRequirePositiveMoney(t *testing.T) {
	for _, ok := range []float64{0.01, 0.07, 19.99, 1.1, 999_999.99, 1_000_000} {
		assert.NoError(t, requirePositiveMoney(ok, "amount"), "%v", ok)
	}
	for _, bad := range []float64{0, -5, 0.001, 1e-9, 10.999, 0.30000000000000004, 1_000_000.01} {
		assert.Error(t, requirePositiveMoney(bad, "amount"), "%v", bad)
	}
}

// A stored top-up must not read as a failed one: a retry would add it twice.
func TestGiftCardService_AddBalanceForUser_ReloadFails(t *testing.T) {
	repo := new(MockGiftCardRepository)
	repo.On("GetByID", mock.Anything, mock.Anything, mock.Anything).Return(nil, errors.New("connection lost"))
	authz := &fakeAuthz{perms: &ResourcePermissions{CanView: true, CanEdit: true, CanEditTransactions: true}}

	_, _, err := NewGiftCardService(repo, nil, authz).AddBalanceForUser(context.Background(), uuid.New(), uuid.New(), 5)

	assert.ErrorIs(t, err, ErrBalanceAddedNotLoaded)
}

type refusingGiftCardRepo struct{ *MockGiftCardRepository }

func (refusingGiftCardRepo) AddBalance(context.Context, uuid.UUID, float64, float64) (bool, error) {
	return false, nil
}

// A card deleted after the access check is reported as missing, not as full.
func TestGiftCardService_AddBalanceForUser_CardGone(t *testing.T) {
	repo := refusingGiftCardRepo{new(MockGiftCardRepository)}
	repo.On("GetByID", mock.Anything, mock.Anything, mock.Anything).Return(nil, gorm.ErrRecordNotFound)
	authz := &fakeAuthz{perms: &ResourcePermissions{CanView: true, CanEdit: true, CanEditTransactions: true}}

	_, _, err := NewGiftCardService(repo, nil, authz).AddBalanceForUser(context.Background(), uuid.New(), uuid.New(), 5)

	assert.ErrorIs(t, err, ErrGiftCardNotFound)
}

// An outage is a server error, not a missing entry.
func TestGetForUser_LookupFails(t *testing.T) {
	authz := &fakeAuthz{err: errors.New("connection lost")}
	_, _, voucherErr := NewVoucherService(nil, nil, authz).GetForUser(context.Background(), uuid.New(), uuid.New())
	_, _, giftCardErr := NewGiftCardService(nil, nil, authz).GetForUser(context.Background(), uuid.New(), uuid.New())
	for _, err := range []error{voucherErr, giftCardErr} {
		var serverErr *ServerError
		require.ErrorAs(t, err, &serverErr)
		assert.NotErrorIs(t, err, ErrForbidden)
	}

	authz.err = ErrForbidden
	_, _, err := NewVoucherService(nil, nil, authz).GetForUser(context.Background(), uuid.New(), uuid.New())
	assert.ErrorIs(t, err, ErrForbidden)
}

// An imported voucher may have no dates; that only matters when a date changes.
func TestValidateVoucherFields_ChecksGivenColumns(t *testing.T) {
	v := &models.Voucher{Type: "percentage", Value: 20, Currency: "CHF", UsageLimitType: "single_use"}
	assert.NoError(t, validateVoucherFields(v, "value"))
	assert.Error(t, validateVoucherFields(v))
	assert.Error(t, validateVoucherFields(v, "valid_until"))

	v.ValidFrom = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	assert.NoError(t, validateVoucherFields(v, "valid_from"))
	v.ValidUntil = v.ValidFrom.AddDate(0, 0, -1)
	assert.Error(t, validateVoucherFields(v, "valid_from"))
	v.Value = 0
	assert.Error(t, validateVoucherFields(v, "type", "value"))
}
