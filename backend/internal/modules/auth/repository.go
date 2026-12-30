package auth

import (
	"context"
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

// InsertUser returns ErrEmailTaken when the email is in use. The hash is empty for
// accounts without a password.
func (r *Repository) InsertUser(ctx context.Context, tx pgx.Tx, email, passwordHash, fullName string) (User, error) {
	params := db.InsertUserParams{Email: email, FullName: fullName}
	if passwordHash != "" {
		params.PasswordHash = &passwordHash
	}

	row, err := r.queries.WithTx(tx).InsertUser(ctx, params)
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
	return activeUser(ctx, r.queries, id)
}

func (r *Repository) ActiveUserTx(ctx context.Context, tx pgx.Tx, id uuid.UUID) (User, bool, error) {
	return activeUser(ctx, r.queries.WithTx(tx), id)
}

func activeUser(ctx context.Context, q *db.Queries, id uuid.UUID) (User, bool, error) {
	row, err := q.GetActiveUser(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, false, nil
	}
	if err != nil {
		return User{}, false, fmt.Errorf("get user: %w", err)
	}

	return toUser(row), true, nil
}

func (r *Repository) InsertToken(
	ctx context.Context,
	userID uuid.UUID,
	purpose, hash string,
	expiresAt time.Time,
) error {
	err := r.queries.InsertVerificationToken(ctx, db.InsertVerificationTokenParams{
		UserID:    userID,
		Purpose:   purpose,
		TokenHash: hash,
		ExpiresAt: expiresAt,
	})
	if err != nil {
		return fmt.Errorf("insert %s token: %w", purpose, err)
	}

	return nil
}

// UseToken marks a token used and returns its owner, or ErrInvalidToken.
func (r *Repository) UseToken(ctx context.Context, tx pgx.Tx, purpose, hash string) (uuid.UUID, error) {
	userID, err := r.queries.WithTx(tx).UseVerificationToken(ctx, db.UseVerificationTokenParams{
		TokenHash: hash,
		Purpose:   purpose,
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

// CredentialsByEmail reports false when no account has the email.
func (r *Repository) CredentialsByEmail(ctx context.Context, email string) (Credentials, bool, error) {
	row, err := r.queries.GetUserByEmail(ctx, email)
	if errors.Is(err, pgx.ErrNoRows) {
		return Credentials{}, false, nil
	}
	if err != nil {
		return Credentials{}, false, fmt.Errorf("get user by email: %w", err)
	}

	return Credentials{UserID: row.ID, Status: row.Status, PasswordHash: deref(row.PasswordHash)}, true, nil
}

// InsertPasswordSession returns ErrInvalidCredentials when the password or status
// changed after creds were read.
func (r *Repository) InsertPasswordSession(
	ctx context.Context,
	id uuid.UUID,
	creds Credentials,
	secretHash, deviceName string,
	expiresAt time.Time,
) error {
	params := db.InsertPasswordSessionParams{
		ID:               id,
		UserID:           creds.UserID,
		PasswordHash:     creds.PasswordHash,
		RefreshTokenHash: secretHash,
		ExpiresAt:        expiresAt,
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

// GoogleUser returns the owner of a Google account, and reports false when it is not
// linked. The user cannot change until the transaction ends.
func (r *Repository) GoogleUser(ctx context.Context, tx pgx.Tx, subject string) (lockedUser, bool, error) {
	row, err := r.queries.WithTx(tx).LockGoogleUser(ctx, subject)
	if errors.Is(err, pgx.ErrNoRows) {
		return lockedUser{}, false, nil
	}
	if err != nil {
		return lockedUser{}, false, fmt.Errorf("lock google user: %w", err)
	}

	return lockedUser{User: toUser(row), Status: row.Status}, true, nil
}

// LockUserByEmail returns a user that no other transaction can change.
func (r *Repository) LockUserByEmail(ctx context.Context, tx pgx.Tx, email string) (lockedUser, error) {
	row, err := r.queries.WithTx(tx).LockUserByEmail(ctx, email)
	if err != nil {
		return lockedUser{}, fmt.Errorf("lock user by email: %w", err)
	}

	return lockedUser{User: toUser(row), Status: row.Status}, nil
}

func (r *Repository) LinkGoogle(ctx context.Context, tx pgx.Tx, userID uuid.UUID, subject string) error {
	err := r.queries.WithTx(tx).LinkGoogle(ctx, db.LinkGoogleParams{UserID: userID, Subject: subject})
	if err != nil {
		return fmt.Errorf("link google account: %w", err)
	}

	return nil
}

// InsertSession needs a user that is locked and active.
func (r *Repository) InsertSession(
	ctx context.Context,
	tx pgx.Tx,
	id, userID uuid.UUID,
	secretHash, deviceName string,
	expiresAt time.Time,
) error {
	params := db.InsertSessionParams{ID: id, UserID: userID, RefreshTokenHash: secretHash, ExpiresAt: expiresAt}
	if deviceName != "" {
		params.DeviceName = &deviceName
	}

	if err := r.queries.WithTx(tx).InsertSession(ctx, params); err != nil {
		return fmt.Errorf("insert session: %w", err)
	}

	return nil
}

func (r *Repository) RemovePassword(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	if err := r.queries.WithTx(tx).RemovePassword(ctx, userID); err != nil {
		return fmt.Errorf("remove password: %w", err)
	}

	return nil
}

func (r *Repository) SetPassword(ctx context.Context, tx pgx.Tx, userID uuid.UUID, hash string) error {
	if err := r.queries.WithTx(tx).SetPassword(ctx, db.SetPasswordParams{ID: userID, PasswordHash: hash}); err != nil {
		return fmt.Errorf("set password: %w", err)
	}

	return nil
}

// RevokeAccess ends every session and agent token of a user.
func (r *Repository) RevokeAccess(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	q := r.queries.WithTx(tx)
	if err := q.RevokeUserSessions(ctx, userID); err != nil {
		return fmt.Errorf("revoke user sessions: %w", err)
	}

	if err := q.RevokeAgentTokens(ctx, userID); err != nil {
		return fmt.Errorf("revoke agent tokens: %w", err)
	}

	return nil
}

// ExpireTokens cancels the user's unused tokens for a purpose.
func (r *Repository) ExpireTokens(ctx context.Context, tx pgx.Tx, userID uuid.UUID, purpose string) error {
	err := r.queries.WithTx(tx).ExpireVerificationTokens(ctx, db.ExpireVerificationTokensParams{
		UserID:  userID,
		Purpose: purpose,
	})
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

func (r *Repository) RotateSession(
	ctx context.Context,
	tx pgx.Tx,
	id uuid.UUID,
	secretHash string,
	expiresAt time.Time,
) error {
	err := r.queries.WithTx(tx).RotateSession(ctx, db.RotateSessionParams{
		ID:               id,
		RefreshTokenHash: secretHash,
		ExpiresAt:        expiresAt,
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

// Profile returns ErrUnauthorized when the user is no longer active.
func (r *Repository) Profile(ctx context.Context, userID uuid.UUID) (Profile, error) {
	row, err := r.queries.GetActiveUser(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Profile{}, ErrUnauthorized
	}
	if err != nil {
		return Profile{}, fmt.Errorf("get user: %w", err)
	}

	roles, err := r.queries.ListUserRoles(ctx, userID)
	if err != nil {
		return Profile{}, fmt.Errorf("list user roles: %w", err)
	}

	p := Profile{
		User:      toUser(row),
		Phone:     deref(row.Phone),
		AvatarURL: deref(row.AvatarUrl),
		Roles:     make([]Role, len(roles)),
	}

	for i, role := range roles {
		p.Roles[i] = Role{Code: role.Code, Name: role.Name, StoreID: role.StoreID, Permissions: role.Permissions}
	}

	return p, nil
}

func (r *Repository) UpdateProfile(ctx context.Context, userID uuid.UUID, in ProfileChanges) error {
	err := r.queries.UpdateProfile(ctx, db.UpdateProfileParams{
		ID:        userID,
		FullName:  in.FullName,
		Phone:     in.Phone,
		AvatarUrl: in.AvatarURL,
	})
	if err != nil {
		return fmt.Errorf("update profile: %w", err)
	}

	return nil
}

func (r *Repository) ActiveDevices(ctx context.Context, userID uuid.UUID) ([]Device, error) {
	rows, err := r.queries.ListActiveSessions(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}

	devices := make([]Device, len(rows))
	for i, row := range rows {
		devices[i] = Device{SessionID: row.ID, Name: deref(row.DeviceName), CreatedAt: row.CreatedAt}
	}

	return devices, nil
}

// RevokeOwnSession returns ErrSessionNotFound unless the user has this active
// session.
func (r *Repository) RevokeOwnSession(ctx context.Context, userID, sessionID uuid.UUID) error {
	n, err := r.queries.RevokeOwnSession(ctx, db.RevokeOwnSessionParams{ID: sessionID, UserID: userID})
	if err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}

	if n == 0 {
		return ErrSessionNotFound
	}

	return nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}

	return *s
}
