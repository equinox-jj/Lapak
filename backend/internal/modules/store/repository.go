package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/gen/db"
)

type Repository struct {
	queries *db.Queries
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{queries: db.New(pool)}
}

// Insert returns ErrHasStore or ErrNameTaken when the store is not unique.
func (r *Repository) Insert(ctx context.Context, ownerID uuid.UUID, name, slug, description string) (Store, error) {
	row, err := r.queries.InsertStore(ctx, db.InsertStoreParams{
		OwnerID:     ownerID,
		Name:        name,
		Slug:        slug,
		Description: description,
	})
	if err != nil {
		return Store{}, uniqueError("insert store", err)
	}

	return toStore(row), nil
}

// Get reports false when there is no such store.
func (r *Repository) Get(ctx context.Context, id uuid.UUID) (Store, bool, error) {
	row, err := r.queries.GetStore(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Store{}, false, nil
	}
	if err != nil {
		return Store{}, false, fmt.Errorf("get store: %w", err)
	}

	return toStore(row), true, nil
}

func (r *Repository) ListByUser(ctx context.Context, userID uuid.UUID) ([]Store, error) {
	rows, err := r.queries.ListUserStores(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list user stores: %w", err)
	}

	stores := make([]Store, len(rows))
	for i, row := range rows {
		stores[i] = toStore(row)
	}

	return stores, nil
}

// Update returns ErrNameTaken when another store has the name. The slug is
// ignored once the store is approved.
func (r *Repository) Update(ctx context.Context, id uuid.UUID, in Changes, slug *string) (Store, error) {
	row, err := r.queries.UpdateStore(ctx, db.UpdateStoreParams{
		ID:          id,
		Name:        in.Name,
		Slug:        slug,
		Description: in.Description,
		LogoUrl:     in.LogoURL,
	})
	if err != nil {
		return Store{}, uniqueError("update store", err)
	}

	return toStore(row), nil
}

// Resubmit returns ErrNotRejected unless the store is rejected.
func (r *Repository) Resubmit(ctx context.Context, id uuid.UUID) (Store, error) {
	row, err := r.queries.ResubmitStore(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Store{}, ErrNotRejected
	}
	if err != nil {
		return Store{}, fmt.Errorf("resubmit store: %w", err)
	}

	return toStore(row), nil
}

func uniqueError(action string, err error) error {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		switch pgErr.ConstraintName {
		case "stores_owner_id_key":
			return ErrHasStore
		case "stores_name_key", "stores_slug_key":
			return ErrNameTaken
		}
	}

	return fmt.Errorf("%s: %w", action, err)
}

func toStore(row db.Store) Store {
	s := Store{ID: row.ID, OwnerID: row.OwnerID, Name: row.Name, Slug: row.Slug, Status: row.Status}
	if row.Description != nil {
		s.Description = *row.Description
	}

	if row.LogoUrl != nil {
		s.LogoURL = *row.LogoUrl
	}

	return s
}
