package auth

import (
	"time"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
)

var (
	ErrEmailTaken   = apperr.New("EMAIL_TAKEN", "An account with this email already exists.")
	ErrInvalidToken = apperr.New("INVALID_TOKEN", "This link is not valid any more.")

	// ErrInvalidCredentials does not say which part was wrong.
	ErrInvalidCredentials = apperr.New("INVALID_CREDENTIALS", "The email or password is wrong.")
	ErrAccountSuspended   = apperr.New("ACCOUNT_SUSPENDED", "This account is suspended.")
	ErrUnauthorized       = apperr.New("UNAUTHORIZED", "Log in to continue.")
	ErrTokenReused        = apperr.New("TOKEN_REUSED", "This session has ended. Log in again.")

	ErrGoogleFailed      = apperr.New("INVALID_CREDENTIALS", "Signing in with Google failed. Try again.")
	ErrGoogleUnverified  = apperr.New("EMAIL_NOT_VERIFIED", "Verify your email address with Google first.")
	ErrGoogleUnavailable = apperr.New("SERVICE_UNAVAILABLE", "Signing in with Google does not work right now.")

	ErrSessionNotFound = apperr.New("SESSION_NOT_FOUND", "This session has already ended.")
)

const (
	// Values of verification_tokens.purpose.
	purposeVerifyEmail   = "verify_email"
	purposeResetPassword = "reset_password"

	// Values of users.status.
	statusActive    = "active"
	statusSuspended = "suspended"
)

type (
	User struct {
		ID            uuid.UUID
		Email         string
		FullName      string
		EmailVerified bool
	}

	// Profile is what users see and change about themselves.
	Profile struct {
		User
		Phone     string
		AvatarURL string
		Roles     []Role
	}

	Role struct {
		Code        string
		Name        string
		StoreID     *uuid.UUID // nil for platform roles
		Permissions []string
	}

	// ProfileChanges holds nil for fields that stay the same. An empty phone or
	// avatar URL removes it.
	ProfileChanges struct {
		FullName  *string
		Phone     *string
		AvatarURL *string
	}

	// Device is an active session as its owner sees it.
	Device struct {
		SessionID uuid.UUID
		Name      string
		CreatedAt time.Time
	}
)

type (
	RegisterInput struct {
		Email    string
		Password string
		FullName string
	}

	LoginInput struct {
		Email      string
		Password   string
		DeviceName string
	}

	// Credentials are what login checks.
	Credentials struct {
		UserID       uuid.UUID
		Status       string
		PasswordHash string // empty for Google-only accounts
	}

	Session struct {
		ID         uuid.UUID
		UserID     uuid.UUID
		UserStatus string
		SecretHash string
		Active     bool // neither expired nor revoked
	}
)

// check refuses sessions that may not be used.
func (s Session) check() error {
	switch {
	case s.UserStatus == statusSuspended:
		return ErrAccountSuspended
	case s.UserStatus != statusActive || !s.Active:
		return ErrUnauthorized
	}

	return nil
}

type Tokens struct {
	Access    string
	Refresh   string
	ExpiresIn time.Duration
}

// Outbox topics. Each asks the worker to email the user a link. The worker
// creates the token, so the raw value is never stored.
const (
	TopicUserRegistered         = "user.registered"
	TopicPasswordResetRequested = "user.password_reset_requested"
)

// UserEvent is the payload of every topic above.
type UserEvent struct {
	UserID uuid.UUID `json:"userId"`
}
