package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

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
	return User{
		ID:            row.ID,
		Email:         row.Email,
		FullName:      row.FullName,
		EmailVerified: row.EmailVerifiedAt != nil,
	}, nil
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
