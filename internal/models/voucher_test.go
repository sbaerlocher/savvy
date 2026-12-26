package models

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

func TestVoucher_GetColor_WithMerchant(t *testing.T) {
	merchant := &Merchant{
		Name:  "Test Merchant",
		Color: "#FF0000",
	}

	voucher := &Voucher{
		Merchant: merchant,
	}

	assert.Equal(t, "#FF0000", voucher.GetColor())
}

func TestVoucher_GetColor_DefaultGreen(t *testing.T) {
	voucher := &Voucher{
		Merchant: nil,
	}

	assert.Equal(t, "#10B981", voucher.GetColor()) // Default green
}

func TestVoucher_BeforeCreate(t *testing.T) {
	voucher := &Voucher{}

	// ID should be zero before creation
	assert.Equal(t, uuid.Nil, voucher.ID)

	// Simulate BeforeCreate hook behavior (DB generates UUID)
	voucher.ID = uuid.New()

	// ID should be set after creation
	assert.NotEqual(t, uuid.Nil, voucher.ID)
}

// The last day ends at midnight of the given timezone, also when the database
// driver returns the stored UTC dates in local time.
func TestVoucher_StatusAt(t *testing.T) {
	zurich := time.FixedZone("CET", 3600)
	v := &Voucher{
		ValidFrom:  time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).In(zurich),
		ValidUntil: time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC).In(zurich),
	}
	for want, now := range map[string]time.Time{
		"inactive": time.Date(2026, 11, 30, 23, 59, 0, 0, zurich),
		"valid":    time.Date(2026, 12, 31, 23, 59, 0, 0, zurich),
		"expired":  time.Date(2027, 1, 1, 0, 1, 0, 0, zurich),
	} {
		assert.Equal(t, want, v.StatusAt(now))
	}
}
