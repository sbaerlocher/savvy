package services

import (
	"errors"

	"github.com/google/uuid"
)

// Sentinels for the card, voucher and gift card use cases. ErrForbidden lives in authz_service.go.
var (
	// ErrCardNotFound is returned when the card cannot be loaded.
	ErrCardNotFound = errors.New("card not found")
	// ErrVoucherNotFound is returned when the voucher cannot be loaded.
	ErrVoucherNotFound = errors.New("voucher not found")
	// ErrGiftCardNotFound is returned when the gift card cannot be loaded.
	ErrGiftCardNotFound = errors.New("gift card not found")
	// ErrDuplicate means the owner already has an entry with this number or
	// code. Creating also refuses one that was deleted, for a restore.
	ErrDuplicate = errors.New("duplicate")
	// ErrBalanceAddedNotLoaded means a top-up is stored, but the gift card could
	// not be read afterwards. Repeating the call would add the amount again.
	ErrBalanceAddedNotLoaded = errors.New("balance added but gift card not loaded")
	// ErrMerchantNotFound is wrapped by a ValidationError for an unknown merchant ID.
	ErrMerchantNotFound = errors.New("merchant not found")
	// ErrInvalidMerchantID is wrapped by a ValidationError for a malformed merchant ID.
	ErrInvalidMerchantID = errors.New("invalid merchant ID")
)

// ValidationError is rejected client input. Code and Message are what the REST
// API puts into its 400 response.
type ValidationError struct {
	Code    string
	Message string
	Err     error // optional sentinel for errors.Is
}

func (e *ValidationError) Error() string { return e.Code + ": " + e.Message }

// Unwrap returns the sentinel, if any.
func (e *ValidationError) Unwrap() error { return e.Err }

// DuplicateCardError reports that the user already owns a card with this number.
type DuplicateCardError struct {
	Deleted      bool // the twin is soft-deleted and can be restored
	ExistingID   uuid.UUID
	MerchantName string
	CardNumber   string
	Message      string
}

func (e *DuplicateCardError) Error() string { return "duplicate card: " + e.Message }

// ServerError is an internal failure. Message is safe to show to the client;
// the cause is only reachable through Unwrap.
type ServerError struct {
	Message string
	Err     error
}

func (e *ServerError) Error() string { return e.Message + ": " + e.Err.Error() }

// Unwrap returns the cause.
func (e *ServerError) Unwrap() error { return e.Err }
