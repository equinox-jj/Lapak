package admin

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/equinox-jj/Lapak/backend/internal/gen/db"
)

func (r *Repository) Users(ctx context.Context, q string, beforeID *uuid.UUID, maxRows int) ([]User, error) {
	params := db.ListUsersParams{BeforeID: beforeID, MaxRows: int64(maxRows)}
	if q != "" {
		params.Q = &q
	}

	rows, err := r.queries.ListUsers(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}

	users := make([]User, len(rows))
	for i, row := range rows {
		users[i] = toUser(row)
	}

	return users, nil
}

// LockUser returns ErrUserNotFound for deleted users too.
func (r *Repository) LockUser(ctx context.Context, tx pgx.Tx, id uuid.UUID) (User, error) {
	row, err := r.queries.WithTx(tx).LockUserAccount(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrUserNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("lock user: %w", err)
	}

	return toUser(db.ListUsersRow(row)), nil
}

func (r *Repository) SetUserStatus(ctx context.Context, tx pgx.Tx, id uuid.UUID, status string) error {
	if err := r.queries.WithTx(tx).SetUserStatus(ctx, db.SetUserStatusParams{ID: id, Status: status}); err != nil {
		return fmt.Errorf("set user status: %w", err)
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

func toUser(row db.ListUsersRow) User {
	return User{
		ID:            row.ID,
		Email:         row.Email,
		FullName:      row.FullName,
		EmailVerified: row.EmailVerifiedAt != nil,
		Status:        row.Status,
		CreatedAt:     row.CreatedAt,
	}
}
