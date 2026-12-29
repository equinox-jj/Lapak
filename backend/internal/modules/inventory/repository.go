package inventory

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

type Repository struct{ queries *db.Queries }

func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{queries: db.New(pool)} }

// List returns at most maxRows variants by product name.
func (r *Repository) List(ctx context.Context, storeID uuid.UUID, f Filter, maxRows int) ([]Stock, error) {
	rows, err := r.queries.ListStock(ctx, db.ListStockParams{
		StoreID: storeID,
		OnlyLow: f.OnlyLow,
		AfterID: f.AfterID,
		MaxRows: int64(maxRows),
	})
	if err != nil {
		return nil, fmt.Errorf("list stock: %w", err)
	}

	list := make([]Stock, len(rows))
	for i, row := range rows {
		if list[i], err = toStock(db.GetStockRow(row)); err != nil {
			return nil, err
		}
	}

	return list, nil
}

// Stock returns ErrVariantNotFound for variants of other stores too.
func (r *Repository) Stock(ctx context.Context, tx pgx.Tx, storeID, variantID uuid.UUID) (Stock, error) {
	row, err := r.queries.WithTx(tx).GetStock(ctx, db.GetStockParams{VariantID: variantID, StoreID: storeID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Stock{}, ErrVariantNotFound
	}
	if err != nil {
		return Stock{}, fmt.Errorf("get stock: %w", err)
	}

	return toStock(row)
}

// Insert returns the low-stock threshold that the variant starts with.
func (r *Repository) Insert(ctx context.Context, tx pgx.Tx, variantID uuid.UUID) (int, error) {
	threshold, err := r.queries.WithTx(tx).InsertStock(ctx, variantID)
	if err != nil {
		return 0, fmt.Errorf("insert stock: %w", err)
	}

	return int(threshold), nil
}

func (r *Repository) SetLowStockThreshold(
	ctx context.Context,
	tx pgx.Tx,
	variantID uuid.UUID,
	threshold int,
) error {
	err := r.queries.WithTx(tx).SetLowStockThreshold(ctx, db.SetLowStockThresholdParams{
		VariantID:         variantID,
		LowStockThreshold: int64(threshold),
	})
	if err != nil {
		return fmt.Errorf("set low-stock threshold: %w", err)
	}

	return nil
}

// ChangeOnHand returns ErrStockReserved when too few units would be left, and
// ErrTooMuchStock when there would be too many.
func (r *Repository) ChangeOnHand(ctx context.Context, tx pgx.Tx, variantID uuid.UUID, delta int) (Level, error) {
	row, err := r.queries.WithTx(tx).ChangeOnHand(ctx, db.ChangeOnHandParams{
		VariantID: variantID,
		Delta:     int64(delta),
		MaxOnHand: maxOnHand,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		if delta < 0 {
			return Level{}, ErrStockReserved
		}

		return Level{}, ErrTooMuchStock
	}
	if err != nil {
		return Level{}, fmt.Errorf("change stock: %w", err)
	}

	return toLevel(row), nil
}

// Reserve returns ErrInsufficientStock when fewer units are available.
func (r *Repository) Reserve(ctx context.Context, tx pgx.Tx, item Item) (Level, error) {
	row, err := r.queries.WithTx(tx).ReserveStock(ctx, db.ReserveStockParams{
		VariantID: item.VariantID,
		Quantity:  int64(item.Quantity),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Level{}, ErrInsufficientStock
	}
	if err != nil {
		return Level{}, fmt.Errorf("reserve stock: %w", err)
	}

	return toLevel(row), nil
}

func (r *Repository) Release(ctx context.Context, tx pgx.Tx, item Item) error {
	n, err := r.queries.WithTx(tx).ReleaseStock(ctx, db.ReleaseStockParams{
		VariantID: item.VariantID,
		Quantity:  int64(item.Quantity),
	})
	return reservedError("release", item, n, err)
}

func (r *Repository) Consume(ctx context.Context, tx pgx.Tx, item Item) error {
	n, err := r.queries.WithTx(tx).ConsumeStock(ctx, db.ConsumeStockParams{
		VariantID: item.VariantID,
		Quantity:  int64(item.Quantity),
	})
	return reservedError("consume", item, n, err)
}

func (r *Repository) Return(ctx context.Context, tx pgx.Tx, item Item) error {
	err := r.queries.WithTx(tx).ReturnStock(ctx, db.ReturnStockParams{
		VariantID: item.VariantID,
		Quantity:  int64(item.Quantity),
	})
	if err != nil {
		return fmt.Errorf("return stock: %w", err)
	}

	return nil
}

// InsertMovement records units that came in, or went out when negative.
func (r *Repository) InsertMovement(
	ctx context.Context,
	tx pgx.Tx,
	variantID uuid.UUID,
	quantity int,
	reason string,
	refID *uuid.UUID,
) error {
	err := r.queries.WithTx(tx).InsertStockMovement(ctx, db.InsertStockMovementParams{
		VariantID: variantID,
		Quantity:  int64(quantity),
		Reason:    reason,
		RefID:     refID,
	})
	if err != nil {
		return fmt.Errorf("insert stock movement: %w", err)
	}

	return nil
}

// reservedError is not for clients: units that are released or consumed without
// a reservation are a mistake in the caller.
func reservedError(action string, item Item, changed int64, err error) error {
	if err == nil && changed == 0 {
		err = errors.New("not that many are reserved")
	}
	if err != nil {
		return fmt.Errorf("%s %d of variant %s: %w", action, item.Quantity, item.VariantID, err)
	}

	return nil
}

func toStock(row db.GetStockRow) (Stock, error) {
	s := Stock{
		VariantID:         row.VariantID,
		SKU:               row.Sku,
		IsActive:          row.IsActive,
		ProductID:         row.ProductID,
		ProductName:       row.ProductName,
		OnHand:            int(row.OnHand),
		Reserved:          int(row.Reserved),
		LowStockThreshold: int(row.LowStockThreshold),
	}
	if err := json.Unmarshal(row.Attributes, &s.Attributes); err != nil {
		return Stock{}, fmt.Errorf("decode attributes of variant %s: %w", row.VariantID, err)
	}

	return s, nil
}

func toLevel(row db.Inventory) Level {
	return Level{
		OnHand:            int(row.OnHand),
		Reserved:          int(row.Reserved),
		LowStockThreshold: int(row.LowStockThreshold),
	}
}
