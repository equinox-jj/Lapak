package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/gen/db"
)

type Repository struct {
	queries *db.Queries
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{queries: db.New(pool)}
}

// InsertUser returns ErrEmailTaken when the email is in use.
func (r *Repository) InsertUser(ctx context.Context, tx pgx.Tx, email, passwordHash, fullName string) (User, error) {
	row, err := r.queries.WithTx(tx).InsertUser(ctx, db.InsertUserParams{
		Email: email, PasswordHash: &passwordHash, FullName: fullName,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrEmailTaken
	}
	if err != nil {
		return User{}, fmt.Errorf("insert user: %w", err)
	}
	return toUser(row), nil
}

func toUser(row db.User) User {
	return User{
		ID:            row.ID,
		Email:         row.Email,
		FullName:      row.FullName,
		EmailVerified: row.EmailVerifiedAt != nil,
	}
}

// ActiveUser reports false when the user is missing, suspended or deleted.
func (r *Repository) ActiveUser(ctx context.Context, id uuid.UUID) (User, bool, error) {
	row, err := r.queries.GetActiveUser(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, false, nil
	}
	if err != nil {
		return User{}, false, fmt.Errorf("get user: %w", err)
	}
	return toUser(row), true, nil
}

func (r *Repository) InsertToken(ctx context.Context, userID uuid.UUID, purpose, hash string, expiresAt time.Time) error {
	err := r.queries.InsertVerificationToken(ctx, db.InsertVerificationTokenParams{
		UserID: userID, Purpose: purpose, TokenHash: hash, ExpiresAt: expiresAt,
	})
	if err != nil {
		return fmt.Errorf("insert %s token: %w", purpose, err)
	}
	return nil
}

// UseToken marks a token used and returns its owner, or ErrInvalidToken.
func (r *Repository) UseToken(ctx context.Context, tx pgx.Tx, purpose, hash string) (uuid.UUID, error) {
	userID, err := r.queries.WithTx(tx).UseVerificationToken(ctx, db.UseVerificationTokenParams{
		TokenHash: hash, Purpose: purpose,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.UUID{}, ErrInvalidToken
	}
	if err != nil {
		return uuid.UUID{}, fmt.Errorf("use %s token: %w", purpose, err)
	}
	return userID, nil
}

func (r *Repository) SetEmailVerified(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	if err := r.queries.WithTx(tx).SetEmailVerified(ctx, userID); err != nil {
		return fmt.Errorf("set email verified: %w", err)
	}
	return nil
}

func (r *Repository) AssignPlatformRole(ctx context.Context, tx pgx.Tx, userID uuid.UUID, code string) error {
	n, err := r.queries.WithTx(tx).AssignPlatformRole(ctx, db.AssignPlatformRoleParams{UserID: userID, RoleCode: code})
	if err != nil {
		return fmt.Errorf("assign role %s: %w", code, err)
	}
	if n == 0 {
		return fmt.Errorf("assign role %s: no such platform role", code)
	}
	return nil
}

func (r *Repository) InsertEvent(ctx context.Context, tx pgx.Tx, topic string, event any) error {
	payload, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("encode %s event: %w", topic, err)
	}
	if err := r.queries.WithTx(tx).InsertOutboxEvent(ctx, db.InsertOutboxEventParams{Topic: topic, Payload: payload}); err != nil {
		return fmt.Errorf("insert %s event: %w", topic, err)
	}
	return nil
}

// CredentialsByEmail reports false when no account has the email.
func (r *Repository) CredentialsByEmail(ctx context.Context, email string) (Credentials, bool, error) {
	row, err := r.queries.GetUserByEmail(ctx, email)
	if errors.Is(err, pgx.ErrNoRows) {
		return Credentials{}, false, nil
	}
	if err != nil {
		return Credentials{}, false, fmt.Errorf("get user by email: %w", err)
	}
	creds := Credentials{UserID: row.ID, Status: row.Status}
	if row.PasswordHash != nil {
		creds.PasswordHash = *row.PasswordHash
	}
	return creds, true, nil
}

// InsertPasswordSession returns ErrInvalidCredentials when the password changed
// after creds were read.
func (r *Repository) InsertPasswordSession(ctx context.Context, id uuid.UUID, creds Credentials, secretHash, deviceName string, expiresAt time.Time) error {
	params := db.InsertPasswordSessionParams{
		ID: id, UserID: creds.UserID, PasswordHash: creds.PasswordHash,
		RefreshTokenHash: secretHash, ExpiresAt: expiresAt,
	}
	if deviceName != "" {
		params.DeviceName = &deviceName
	}
	n, err := r.queries.InsertPasswordSession(ctx, params)
	if err != nil {
		return fmt.Errorf("insert session: %w", err)
	}
	if n == 0 {
		return ErrInvalidCredentials
	}
	return nil
}

func (r *Repository) SetPassword(ctx context.Context, tx pgx.Tx, userID uuid.UUID, hash string) error {
	if err := r.queries.WithTx(tx).SetPassword(ctx, db.SetPasswordParams{ID: userID, PasswordHash: hash}); err != nil {
		return fmt.Errorf("set password: %w", err)
	}
	return nil
}

func (r *Repository) RevokeUserSessions(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	if err := r.queries.WithTx(tx).RevokeUserSessions(ctx, userID); err != nil {
		return fmt.Errorf("revoke user sessions: %w", err)
	}
	return nil
}

// ExpireTokens cancels the user's unused tokens for a purpose.
func (r *Repository) ExpireTokens(ctx context.Context, tx pgx.Tx, userID uuid.UUID, purpose string) error {
	err := r.queries.WithTx(tx).ExpireVerificationTokens(ctx, db.ExpireVerificationTokensParams{UserID: userID, Purpose: purpose})
	if err != nil {
		return fmt.Errorf("expire %s tokens: %w", purpose, err)
	}
	return nil
}

// Session returns ErrUnauthorized when there is no such session.
func (r *Repository) Session(ctx context.Context, id uuid.UUID) (Session, error) {
	row, err := r.queries.GetSession(ctx, id)
	return toSession(db.LockSessionRow(row), err)
}

// LockSession is Session, holding the row until the transaction ends.
func (r *Repository) LockSession(ctx context.Context, tx pgx.Tx, id uuid.UUID) (Session, error) {
	return toSession(r.queries.WithTx(tx).LockSession(ctx, id))
}

func toSession(row db.LockSessionRow, err error) (Session, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrUnauthorized
	}
	if err != nil {
		return Session{}, fmt.Errorf("get session: %w", err)
	}
	return Session{
		ID:         row.ID,
		UserID:     row.UserID,
		UserStatus: row.UserStatus,
		SecretHash: row.RefreshTokenHash,
		Active:     row.Active,
	}, nil
}

func (r *Repository) RotateSession(ctx context.Context, tx pgx.Tx, id uuid.UUID, secretHash string, expiresAt time.Time) error {
	err := r.queries.WithTx(tx).RotateSession(ctx, db.RotateSessionParams{
		ID: id, RefreshTokenHash: secretHash, ExpiresAt: expiresAt,
	})
	if err != nil {
		return fmt.Errorf("rotate session: %w", err)
	}
	return nil
}

func (r *Repository) RevokeSession(ctx context.Context, id uuid.UUID) error {
	return revokeSession(ctx, r.queries, id)
}

func (r *Repository) RevokeSessionTx(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	return revokeSession(ctx, r.queries.WithTx(tx), id)
}

func revokeSession(ctx context.Context, q *db.Queries, id uuid.UUID) error {
	if err := q.RevokeSession(ctx, id); err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}
	return nil
}
