package inventory

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/platform/outbox"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

const maxOnHand = 1_000_000 // of one variant

type Service struct {
	pool *pgxpool.Pool
	repo *Repository
}

func NewService(pool *pgxpool.Pool, repo *Repository) *Service {
	return &Service{pool: pool, repo: repo}
}

// List returns one page of a store's stock and whether there is more.
func (s *Service) List(ctx context.Context, storeID uuid.UUID, f Filter, limit int) ([]Stock, bool, error) {
	list, err := s.repo.List(ctx, storeID, f, limit+1)
	if err != nil {
		return nil, false, err
	}

	if len(list) > limit {
		return list[:limit], true, nil
	}

	return list, false, nil
}

// Adjust adds delta units for the seller, or removes them when it is negative.
func (s *Service) Adjust(ctx context.Context, storeID, variantID uuid.UUID, delta int, reason string) (Stock, error) {
	if err := checkAdjustment(delta, reason); err != nil {
		return Stock{}, err
	}

	var stock Stock
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if stock, err = s.repo.Stock(ctx, tx, storeID, variantID); err != nil {
			return err
		}

		stock.Level, err = s.changeOnHand(ctx, tx, variantID, delta, reason)
		return err
	})
	if err != nil {
		return Stock{}, err
	}

	return stock, nil
}

// Open gives a new variant its stock, which starts at zero, and returns the
// low-stock threshold.
func (s *Service) Open(ctx context.Context, tx pgx.Tx, variantID uuid.UUID) (int, error) {
	return s.repo.Insert(ctx, tx, variantID)
}

// Restock adds units outside of a seller's request.
func (s *Service) Restock(ctx context.Context, tx pgx.Tx, variantID uuid.UUID, quantity int) error {
	_, err := s.changeOnHand(ctx, tx, variantID, quantity, reasonRestock)
	return err
}

// SetLowStockThreshold does not alert: only a change of stock does.
func (s *Service) SetLowStockThreshold(ctx context.Context, tx pgx.Tx, variantID uuid.UUID, threshold int) error {
	return s.repo.SetLowStockThreshold(ctx, tx, variantID, threshold)
}

// Reserve holds units for an unpaid checkout. It returns ErrInsufficientStock
// when any item has too few, and the caller must then roll back.
//
// Reserve, Release, Consume and Return lock variants in the order of their IDs. Pass all
// items of a transaction in one call, or two transactions can deadlock.
func (s *Service) Reserve(ctx context.Context, tx pgx.Tx, items []Item) error {
	return inOrder(items, func(item Item) error {
		level, err := s.repo.Reserve(ctx, tx, item)
		if err != nil {
			return err
		}

		return alertIfLow(ctx, tx, item.VariantID, level, item.Quantity)
	})
}

// Release returns reserved units of a checkout that was not paid.
func (s *Service) Release(ctx context.Context, tx pgx.Tx, items []Item) error {
	return inOrder(items, func(item Item) error { return s.repo.Release(ctx, tx, item) })
}

// Consume removes reserved units that were paid for, and records the sale
// (BR-INV-4). The reference says what they were sold in, such as the checkout.
func (s *Service) Consume(ctx context.Context, tx pgx.Tx, refID uuid.UUID, items []Item) error {
	return inOrder(items, func(item Item) error {
		if err := s.repo.Consume(ctx, tx, item); err != nil {
			return err
		}

		return s.repo.InsertMovement(ctx, tx, item.VariantID, -item.Quantity, reasonSale, &refID)
	})
}

// Return puts units back that were sold, such as those of a cancelled order. The
// reference says where they come from.
func (s *Service) Return(ctx context.Context, tx pgx.Tx, refID uuid.UUID, items []Item) error {
	return inOrder(items, func(item Item) error {
		if err := s.repo.Return(ctx, tx, item); err != nil {
			return err
		}

		return s.repo.InsertMovement(ctx, tx, item.VariantID, item.Quantity, reasonReturn, &refID)
	})
}

func (s *Service) changeOnHand(
	ctx context.Context,
	tx pgx.Tx,
	variantID uuid.UUID,
	delta int,
	reason string,
) (Level, error) {
	level, err := s.repo.ChangeOnHand(ctx, tx, variantID, delta)
	if err != nil {
		return Level{}, err
	}

	if err := s.repo.InsertMovement(ctx, tx, variantID, delta, reason, nil); err != nil {
		return Level{}, err
	}

	return level, alertIfLow(ctx, tx, variantID, level, -delta)
}

// alertIfLow writes an event when taking these units made the available stock
// fall to the threshold. Stock that was already low gives no second alert.
func alertIfLow(ctx context.Context, tx pgx.Tx, variantID uuid.UUID, after Level, taken int) error {
	available := after.Available()
	if available > after.LowStockThreshold || available+taken <= after.LowStockThreshold {
		return nil
	}

	return outbox.Write(ctx, tx, TopicLowStock, LowStock{VariantID: variantID, Available: available})
}

func inOrder(items []Item, do func(Item) error) error {
	sorted := slices.SortedFunc(slices.Values(items), func(a, b Item) int {
		return bytes.Compare(a.VariantID[:], b.VariantID[:])
	})

	for _, item := range sorted {
		if item.Quantity < 1 {
			return fmt.Errorf("quantity %d of variant %s", item.Quantity, item.VariantID)
		}

		if err := do(item); err != nil {
			return err
		}
	}

	return nil
}

func checkAdjustment(delta int, reason string) error {
	var v validate.Fields
	if delta == 0 || delta < -maxOnHand || delta > maxOnHand {
		v.Add(apperr.Field{
			Name:    "delta",
			Code:    "OUT_OF_RANGE",
			Message: "Must be from -" + strconv.Itoa(maxOnHand) + " to " + strconv.Itoa(maxOnHand) + ", and not 0.",
		})
	}

	switch {
	case reason != reasonRestock && reason != reasonAdjustment:
		v.Add(apperr.Field{Name: "reason", Code: "INVALID_FORMAT", Message: "Must be restock or adjustment."})
	case reason == reasonRestock && delta < 0:
		v.Add(apperr.Field{Name: "reason", Code: "INVALID_FORMAT", Message: "Must be adjustment to remove units."})
	}

	return v.Err()
}
