package auth

import (
	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
)

var (
	ErrEmailTaken   = apperr.New("EMAIL_TAKEN", "An account with this email already exists.")
	ErrInvalidToken = apperr.New("INVALID_TOKEN", "This link is not valid any more.")
)

// purposeVerifyEmail is a value of verification_tokens.purpose.
const purposeVerifyEmail = "verify_email"

type User struct {
	ID            uuid.UUID
	Email         string
	FullName      string
	EmailVerified bool
}

type RegisterInput struct {
	Email    string
	Password string
	FullName string
}

// TopicUserRegistered asks the worker to send a verification email. The worker
// creates the token, so the raw value is never stored.
const TopicUserRegistered = "user.registered"

type UserRegistered struct {
	UserID uuid.UUID `json:"userId"`
}
