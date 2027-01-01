package auth

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/platform/outbox"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

const (
	minPasswordLen = 10
	maxPasswordLen = 128
	maxNameLen     = 100
)

type Service struct {
	pool   *pgxpool.Pool
	repo   *Repository
	signer *signer
	google *google

	// dummyHash is checked when there is no account, so that login takes the
	// same time and does not reveal which emails exist.
	dummyHash string
}

func NewService(pool *pgxpool.Pool, repo *Repository, s *signer, g *google) (*Service, error) {
	dummyHash, err := hashPassword(context.Background(), "")
	if err != nil {
		return nil, err
	}

	return &Service{pool: pool, repo: repo, signer: s, google: g, dummyHash: dummyHash}, nil
}

// Register creates a customer and queues their verification email.
func (s *Service) Register(ctx context.Context, in RegisterInput) (User, error) {
	in.Email = strings.TrimSpace(in.Email)
	in.FullName = strings.TrimSpace(in.FullName)

	if err := in.validate(); err != nil {
		return User{}, err
	}

	hash, err := hashPassword(ctx, in.Password) // slow, so before the transaction
	if err != nil {
		return User{}, err
	}

	var user User
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if user, err = s.repo.InsertUser(ctx, tx, in.Email, hash, in.FullName); err != nil {
			return err
		}

		if err := s.repo.AssignPlatformRole(ctx, tx, user.ID, "customer"); err != nil {
			return err
		}

		return outbox.Write(ctx, tx, TopicUserRegistered, UserEvent{UserID: user.ID})
	})
	if err != nil {
		return User{}, err
	}

	return user, nil
}

// EnsureAccount returns the active account with these credentials, creating it
// with a verified email if the address is free. It is for the operator's own
// settings, not for requests.
func (s *Service) EnsureAccount(ctx context.Context, email, password, fullName string) (uuid.UUID, error) {
	in := RegisterInput{Email: strings.TrimSpace(email), Password: password, FullName: fullName}
	if err := in.validate(); err != nil {
		return uuid.UUID{}, err
	}

	hash, err := hashPassword(ctx, password) // slow, so before the transaction
	if err != nil {
		return uuid.UUID{}, err
	}

	var user User
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if user, err = s.repo.InsertUser(ctx, tx, in.Email, hash, in.FullName); err != nil {
			return err
		}

		if err := s.repo.AssignPlatformRole(ctx, tx, user.ID, "customer"); err != nil {
			return err
		}

		return s.repo.SetEmailVerified(ctx, tx, user.ID)
	})
	if !errors.Is(err, ErrEmailTaken) {
		return user.ID, err
	}

	// Anyone could have registered the address first, so the password must match.
	creds, err := s.checkPassword(ctx, in.Email, password)
	if err != nil {
		return uuid.UUID{}, err
	}

	if creds.Status != statusActive {
		return uuid.UUID{}, ErrAccountSuspended
	}

	return creds.UserID, nil
}

// VerifyEmail confirms the address of the token's owner.
func (s *Service) VerifyEmail(ctx context.Context, token string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		userID, err := s.repo.UseToken(ctx, tx, purposeVerifyEmail, hashToken(token))
		if err != nil {
			return err
		}

		return s.repo.SetEmailVerified(ctx, tx, userID)
	})
}

// RequestPasswordReset queues a reset email. It does not report whether the
// account exists.
func (s *Service) RequestPasswordReset(ctx context.Context, email string) error {
	email = strings.TrimSpace(email)
	if !validate.IsEmail(email) {
		return nil
	}

	creds, found, err := s.repo.CredentialsByEmail(ctx, email)
	if err != nil || !found || creds.Status != statusActive {
		return err
	}

	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return outbox.Write(ctx, tx, TopicPasswordResetRequested, UserEvent{UserID: creds.UserID})
	})
}

// ResetPassword also ends every session and agent token, and cancels other reset
// links, in case someone else has access to the account.
func (s *Service) ResetPassword(ctx context.Context, token, password string) error {
	if problem := checkNewPassword(password); problem != nil {
		return apperr.Validation(problem...)
	}

	hash, err := hashPassword(ctx, password) // slow, so before the transaction
	if err != nil {
		return err
	}

	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		userID, err := s.repo.UseToken(ctx, tx, purposeResetPassword, hashToken(token))
		if err != nil {
			return err
		}

		// Before revoking: a login in progress now fails or is revoked too.
		if err := s.repo.SetPassword(ctx, tx, userID, hash); err != nil {
			return err
		}

		if err := s.repo.RevokeAccess(ctx, tx, userID); err != nil {
			return err
		}

		return s.repo.ExpireTokens(ctx, tx, userID, purposeResetPassword)
	})
}

func (in RegisterInput) validate() error {
	var v validate.Fields
	v.Email("email", in.Email)
	v.Add(checkNewPassword(in.Password)...)
	v.Text("fullName", in.FullName, maxNameLen)
	return v.Err()
}

// checkNewPassword returns the problem with a password, if there is one.
func checkNewPassword(password string) []apperr.Field {
	problem := func(code, message string) []apperr.Field {
		return []apperr.Field{{Name: "password", Code: code, Message: message}}
	}

	switch n := utf8.RuneCountInString(password); {
	case n == 0:
		return problem("REQUIRED", "Enter a password.")
	case n < minPasswordLen:
		return problem("TOO_SHORT", "Must be at least 10 characters.")
	case n > maxPasswordLen:
		return problem("TOO_LONG", "Must be at most 128 characters.")
	}

	return nil
}
