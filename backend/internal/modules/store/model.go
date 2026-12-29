package store

import (
	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
)

var (
	ErrEmailNotVerified = apperr.New("EMAIL_NOT_VERIFIED", "Verify your email before opening a store.")
	ErrStoreNotFound    = apperr.New("STORE_NOT_FOUND", "This store does not exist.")
	ErrHasStore         = apperr.New("CONFLICT", "You already have a store.")
	ErrNameTaken        = apperr.New("CONFLICT", "Another store has this name.")
	ErrNotRejected      = apperr.New("INVALID_TRANSITION", "Only a rejected store can be resubmitted.")
	ErrWrongStatus      = apperr.New("INVALID_TRANSITION", "The store's status does not allow this action.")
	ErrUnknownAction    = apperr.New("BAD_REQUEST", "The action must be approve, reject, suspend or reinstate.")
)

// Values of stores.status.
const (
	statusPending   = "pending"
	statusApproved  = "approved"
	statusRejected  = "rejected"
	statusSuspended = "suspended"
)

type (
	Store struct {
		ID           uuid.UUID
		OwnerID      uuid.UUID
		Name         string
		Slug         string
		Description  string // may be empty
		LogoURL      string // may be empty
		Status       string
		StatusReason string // from the last review, may be empty
	}

	// Changes holds nil for fields that stay the same. An empty description or
	// logo URL removes it.
	Changes struct {
		Name        *string
		Description *string
		LogoURL     *string
	}

	// Filter holds nil for filters that are not used.
	Filter struct {
		Status  *string
		AfterID *uuid.UUID // the last store of the previous page
	}
)
