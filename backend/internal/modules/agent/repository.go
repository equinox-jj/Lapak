package agent

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/gen/db"
)

type Repository struct{ queries *db.Queries }

func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{queries: db.New(pool)} }

func (r *Repository) Insert(ctx context.Context, userID uuid.UUID, in Input, hash string) (Token, error) {
	row, err := r.queries.InsertAgentToken(ctx, db.InsertAgentTokenParams{
		UserID:    userID,
		Name:      in.Name,
		TokenHash: hash,
		Scopes:    in.Scopes,
		Days:      int32(in.Days), //nolint:gosec // the service checks the range
	})
	if err != nil {
		return Token{}, fmt.Errorf("insert agent token: %w", err)
	}

	return toToken(row), nil
}

// Active returns the tokens that still work, newest first.
func (r *Repository) Active(ctx context.Context, userID uuid.UUID) ([]Token, error) {
	rows, err := r.queries.ListAgentTokens(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list agent tokens: %w", err)
	}

	tokens := make([]Token, len(rows))
	for i, row := range rows {
		tokens[i] = toToken(row)
	}

	return tokens, nil
}

// Revoke returns ErrTokenNotFound unless the user has this token and it still works.
func (r *Repository) Revoke(ctx context.Context, userID, id uuid.UUID) error {
	n, err := r.queries.RevokeAgentToken(ctx, db.RevokeAgentTokenParams{ID: id, UserID: userID})
	if err != nil {
		return fmt.Errorf("revoke agent token: %w", err)
	}

	if n == 0 {
		return ErrTokenNotFound
	}

	return nil
}

// Access returns ErrUnauthorized for a secret that nobody has.
func (r *Repository) Access(ctx context.Context, hash string) (Access, error) {
	row, err := r.queries.GetAgentToken(ctx, hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return Access{}, ErrUnauthorized
	}
	if err != nil {
		return Access{}, fmt.Errorf("get agent token: %w", err)
	}

	return Access{UserID: row.UserID, UserStatus: row.UserStatus, Scopes: row.Scopes, Active: row.Active}, nil
}

func toToken(row db.AgentToken) Token {
	return Token{
		ID:        row.ID,
		Name:      row.Name,
		Scopes:    row.Scopes,
		ExpiresAt: row.ExpiresAt,
		CreatedAt: row.CreatedAt,
	}
}
