package auth

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

type (
	// GoogleAccount is what a checked ID token says.
	GoogleAccount struct {
		Subject string // never changes, unlike the email
		Email   string // verified by Google
		Name    string // may be empty
	}

	// lockedUser cannot change until the transaction ends.
	lockedUser struct {
		User
		Status string
	}
)

// GoogleAccount returns ErrGoogleFailed for a token that is not valid.
func (s *Service) GoogleAccount(ctx context.Context, idToken string) (GoogleAccount, error) {
	return s.google.account(ctx, idToken)
}

// LoginWithGoogle starts a session for the user of this Google account. The first
// time, it links the user with the same email or creates one.
func (s *Service) LoginWithGoogle(ctx context.Context, account GoogleAccount, deviceName string) (Tokens, error) {
	deviceName = strings.TrimSpace(deviceName)

	var v validate.Fields
	v.OptionalText("deviceName", deviceName, maxDeviceNameLen)
	if err := v.Err(); err != nil {
		return Tokens{}, err
	}

	var user lockedUser
	now := time.Now()
	sessionID := uuid.New()
	secret, hash := newToken()

	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var (
			linked bool
			err    error
		)

		if user, linked, err = s.repo.GoogleUser(ctx, tx, account.Subject); err != nil {
			return err
		}

		if !linked {
			if user, err = s.linkGoogle(ctx, tx, account); err != nil {
				return err
			}
		}

		if err := user.check(); err != nil {
			return err
		}

		return s.repo.InsertSession(ctx, tx, sessionID, user.ID, hash, deviceName, now.Add(refreshTTL))
	})
	if err != nil {
		return Tokens{}, err
	}

	return s.tokens(user.ID, sessionID, secret, now)
}

// linkGoogle finds or creates the user with the email of a new Google account.
func (s *Service) linkGoogle(ctx context.Context, tx pgx.Tx, account GoogleAccount) (lockedUser, error) {
	created, err := s.repo.InsertUser(ctx, tx, account.Email, "", account.fullName())
	user := lockedUser{User: created, Status: statusActive}

	switch {
	case err == nil:
		if err := s.repo.AssignPlatformRole(ctx, tx, user.ID, "customer"); err != nil {
			return lockedUser{}, err
		}
	case !errors.Is(err, ErrEmailTaken):
		return lockedUser{}, err
	default:
		if user, err = s.repo.LockUserByEmail(ctx, tx, account.Email); err != nil {
			return lockedUser{}, err
		}

		if err := user.check(); err != nil {
			return lockedUser{}, err
		}
	}

	// Anyone could have registered this address and be waiting for its owner, so
	// whoever did loses access.
	if !user.EmailVerified {
		if err := s.repo.RemovePassword(ctx, tx, user.ID); err != nil {
			return lockedUser{}, err
		}

		if err := s.repo.RevokeAccess(ctx, tx, user.ID); err != nil {
			return lockedUser{}, err
		}

		if err := s.repo.SetEmailVerified(ctx, tx, user.ID); err != nil {
			return lockedUser{}, err
		}
	}

	return user, s.repo.LinkGoogle(ctx, tx, user.ID, account.Subject)
}

func (u lockedUser) check() error {
	switch u.Status {
	case statusActive:
		return nil
	case statusSuspended:
		return ErrAccountSuspended
	default:
		return ErrGoogleFailed
	}
}

// fullName is the start of the email when the name cannot be used.
func (a GoogleAccount) fullName() string {
	name := strings.TrimSpace(a.Name)

	var v validate.Fields
	v.Text("name", name, maxNameLen)
	if v.Err() != nil {
		name, _, _ = strings.Cut(a.Email, "@")
	}

	return name
}
