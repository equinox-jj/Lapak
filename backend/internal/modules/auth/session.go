package auth

import (
	"context"
	"crypto/subtle"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
)

const (
	refreshTTL       = 30 * 24 * time.Hour
	maxDeviceNameLen = 100
)

// Login starts a session.
func (s *Service) Login(ctx context.Context, in LoginInput) (Tokens, error) {
	in.Email = strings.TrimSpace(in.Email)
	in.DeviceName = strings.TrimSpace(in.DeviceName)
	if utf8.RuneCountInString(in.DeviceName) > maxDeviceNameLen || strings.ContainsFunc(in.DeviceName, unicode.IsControl) {
		return Tokens{}, apperr.Validation(apperr.Field{
			Name: "deviceName", Code: "INVALID_FORMAT", Message: "Must be at most 100 characters, without control characters.",
		})
	}

	creds, err := s.checkPassword(ctx, in.Email, in.Password)
	if err != nil {
		return Tokens{}, err
	}
	if creds.Status == statusSuspended {
		return Tokens{}, ErrAccountSuspended
	}

	now := time.Now()
	sessionID := uuid.New()
	secret, hash := newToken()
	if err := s.repo.InsertPasswordSession(ctx, sessionID, creds, hash, in.DeviceName, now.Add(refreshTTL)); err != nil {
		return Tokens{}, err
	}
	return s.tokens(creds.UserID, sessionID, secret, now)
}

// checkPassword does the same work whether or not the account exists.
func (s *Service) checkPassword(ctx context.Context, email, password string) (Credentials, error) {
	var creds Credentials
	var found bool
	if isEmail(email) {
		var err error
		if creds, found, err = s.repo.CredentialsByEmail(ctx, email); err != nil {
			return Credentials{}, err
		}
	}
	usable := found && creds.PasswordHash != "" && creds.Status != "deleted"
	hash := s.dummyHash
	if usable {
		hash = creds.PasswordHash
	}
	ok, err := verifyPassword(password, hash)
	if err != nil {
		return Credentials{}, err
	}
	if !ok || !usable {
		return Credentials{}, ErrInvalidCredentials
	}
	return creds, nil
}

// Refresh replaces a session's refresh token. A secret that does not match was
// already replaced, so someone may have stolen it: the session ends.
func (s *Service) Refresh(ctx context.Context, refreshToken string) (Tokens, error) {
	id, secret, _ := strings.Cut(refreshToken, ".")
	sessionID, err := uuid.Parse(id)
	if err != nil {
		return Tokens{}, ErrUnauthorized
	}

	now := time.Now()
	newSecret, newHash := newToken()
	var session Session
	reused := false
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if session, err = s.repo.LockSession(ctx, tx, sessionID); err != nil {
			return err
		}
		if err := session.check(); err != nil {
			return err
		}
		if subtle.ConstantTimeCompare([]byte(hashToken(secret)), []byte(session.SecretHash)) == 0 {
			reused = true // not an error here, which would roll back the revocation
			return s.repo.RevokeSessionTx(ctx, tx, sessionID)
		}
		return s.repo.RotateSession(ctx, tx, sessionID, newHash, now.Add(refreshTTL))
	})
	if err != nil {
		return Tokens{}, err
	}
	if reused {
		return Tokens{}, ErrTokenReused
	}
	return s.tokens(session.UserID, sessionID, newSecret, now)
}

func (s *Service) tokens(userID, sessionID uuid.UUID, secret string, now time.Time) (Tokens, error) {
	access, err := s.signer.sign(userID, sessionID, now)
	if err != nil {
		return Tokens{}, err
	}
	return Tokens{Access: access, Refresh: sessionID.String() + "." + secret, ExpiresIn: accessTTL}, nil
}

// Authenticate returns the session behind an access token. It reads the
// session each time, so logging out or suspending a user takes effect at once.
func (s *Service) Authenticate(ctx context.Context, accessToken string) (Session, error) {
	id, err := s.signer.sessionID(accessToken)
	if err != nil {
		return Session{}, err
	}
	session, err := s.repo.Session(ctx, id)
	if err != nil {
		return Session{}, err
	}
	return session, session.check()
}

func (s *Service) Logout(ctx context.Context, sessionID uuid.UUID) error {
	return s.repo.RevokeSession(ctx, sessionID)
}
