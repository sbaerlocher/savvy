package services

import (
	"errors"

	"github.com/google/uuid"
)

// Sentinels for the card use cases. ErrForbidden lives in authz_service.go.
var (
	// ErrCardNotFound is returned when the card cannot be loaded.
	ErrCardNotFound = errors.New("card not found")
	// ErrCardGone is wrapped by GetForUser when the card does not exist or is
	// not (or no longer) shared with the user, as opposed to a failed lookup.
	ErrCardGone = errors.New("card deleted or not shared")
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
