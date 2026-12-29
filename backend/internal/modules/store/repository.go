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
func (r *Repository) Insert(
	ctx context.Context,
	tx pgx.Tx,
	ownerID uuid.UUID,
	name, slug, description string,
) (Store, error) {
	row, err := r.queries.WithTx(tx).InsertStore(ctx, db.InsertStoreParams{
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

// StoreOf returns the store that the user with this email owns, and reports
// false when there is none.
func (r *Repository) StoreOf(ctx context.Context, email string) (uuid.UUID, bool, error) {
	id, err := r.queries.GetStoreOfOwner(ctx, email)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, false, nil
	}
	if err != nil {
		return uuid.Nil, false, fmt.Errorf("find the owner's store: %w", err)
	}

	return id, true, nil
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

// Approved returns ErrStoreNotFound unless an approved store has this slug.
func (r *Repository) Approved(ctx context.Context, slug string) (Store, error) {
	row, err := r.queries.GetApprovedStore(ctx, slug)
	if errors.Is(err, pgx.ErrNoRows) {
		return Store{}, ErrStoreNotFound
	}
	if err != nil {
		return Store{}, fmt.Errorf("get approved store: %w", err)
	}

	return toStore(row), nil
}

func (r *Repository) ListByUser(ctx context.Context, userID uuid.UUID) ([]Store, error) {
	rows, err := r.queries.ListUserStores(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list user stores: %w", err)
	}

	return toStores(rows), nil
}

// List returns at most maxRows stores, oldest first.
func (r *Repository) List(ctx context.Context, f Filter, maxRows int) ([]Store, error) {
	rows, err := r.queries.ListStores(ctx, db.ListStoresParams{
		Status:  f.Status,
		AfterID: f.AfterID,
		MaxRows: int64(maxRows),
	})
	if err != nil {
		return nil, fmt.Errorf("list stores: %w", err)
	}

	return toStores(rows), nil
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

// SetStatus reports false unless the store exists with the old status.
func (r *Repository) SetStatus(
	ctx context.Context,
	tx pgx.Tx,
	id uuid.UUID,
	oldStatus, newStatus, reason string,
) (Store, bool, error) {
	row, err := r.queries.WithTx(tx).SetStoreStatus(ctx, db.SetStoreStatusParams{
		ID:        id,
		OldStatus: oldStatus,
		NewStatus: newStatus,
		Reason:    reason,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Store{}, false, nil
	}
	if err != nil {
		return Store{}, false, fmt.Errorf("set store status: %w", err)
	}

	return toStore(row), true, nil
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

func toStores(rows []db.Store) []Store {
	stores := make([]Store, len(rows))
	for i, row := range rows {
		stores[i] = toStore(row)
	}

	return stores
}

func toStore(row db.Store) Store {
	s := Store{ID: row.ID, OwnerID: row.OwnerID, Name: row.Name, Slug: row.Slug, Status: row.Status}
	if row.Description != nil {
		s.Description = *row.Description
	}

	if row.LogoUrl != nil {
		s.LogoURL = *row.LogoUrl
	}

	if row.StatusReason != nil {
		s.StatusReason = *row.StatusReason
	}

	return s
}
