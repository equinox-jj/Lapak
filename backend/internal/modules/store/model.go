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
)

// Values of stores.status.
const (
	statusPending  = "pending"
	statusRejected = "rejected"
)

type (
	Store struct {
		ID          uuid.UUID
		OwnerID     uuid.UUID
		Name        string
		Slug        string
		Description string // may be empty
		LogoURL     string // may be empty
		Status      string
	}

	// Changes holds nil for fields that stay the same. An empty description or
	// logo URL removes it.
	Changes struct {
		Name        *string
		Description *string
		LogoURL     *string
	}
)
