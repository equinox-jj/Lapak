package checkout

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/platform/outbox"
	"github.com/equinox-jj/Lapak/backend/internal/platform/schedule"
)

// Canceller ends unpaid checkouts. It is apart from Service because the worker
// needs only this.
type Canceller struct {
	pool     *pgxpool.Pool
	repo     *Repository
	stock    Stock
	vouchers UsedVouchers
}

// UsedVouchers is the part of the voucher module that the end of a checkout needs.
type UsedVouchers interface {
	Return(ctx context.Context, tx pgx.Tx, checkoutID uuid.UUID) error
}

func NewCanceller(pool *pgxpool.Pool, repo *Repository, stock Stock, vouchers UsedVouchers) *Canceller {
	return &Canceller{pool: pool, repo: repo, stock: stock, vouchers: vouchers}
}

func newExpiryJob(c *Canceller) schedule.Job {
	return schedule.Job{Name: "expire checkouts", Every: time.Minute, Run: c.ExpireDue}
}

// Cancel ends the user's draft, or their unpaid checkout with all its orders
// (BR-ORD-2). It does nothing when that was done before. The reason may be empty.
func (c *Canceller) Cancel(ctx context.Context, userID, id uuid.UUID, reason string) error {
	to := cancelled
	if reason != "" {
		to.note = reason
	}

	return pgx.BeginFunc(ctx, c.pool, func(tx pgx.Tx) error {
		locked, err := c.repo.Lock(ctx, tx, userID, id)
		if err != nil {
			return err
		}

		switch locked.Status {
		case statusPending:
			return c.end(ctx, tx, id, to, &userID)
		case statusDraft:
			return c.repo.CancelDraft(ctx, tx, id)
		case statusCancelled:
			return nil
		default:
			return ErrNotPending
		}
	})
}

// ExpireDue ends every checkout that was not paid in time (BR-PAY-2), and every
// draft that was not confirmed in time. Each checkout has its own transaction, so
// one that fails does not stop the others.
func (c *Canceller) ExpireDue(ctx context.Context) error {
	var (
		failed = []uuid.UUID{}
		errs   []error
		count  int
	)

	for {
		id, err := c.expireNext(ctx, failed)
		if err != nil {
			errs = append(errs, err)
			if id == uuid.Nil || ctx.Err() != nil {
				break
			}

			failed = append(failed, id)
			continue
		}

		if id == uuid.Nil {
			break
		}

		count++
	}

	if err := c.repo.ExpireDrafts(ctx, c.pool); err != nil {
		errs = append(errs, err)
	}

	if count > 0 {
		slog.InfoContext(ctx, "expired unpaid checkouts", "count", count)
	}

	return errors.Join(errs...)
}

// expireNext returns the checkout that it ended or failed to end, or zero when
// none is due.
func (c *Canceller) expireNext(ctx context.Context, skip []uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	err := pgx.BeginFunc(ctx, c.pool, func(tx pgx.Tx) error {
		found, userID, err := c.repo.LockExpired(ctx, tx, skip)
		if err != nil || found == uuid.Nil {
			return err
		}

		id = found
		if err := c.end(ctx, tx, id, expired, nil); err != nil {
			return fmt.Errorf("expire checkout %s: %w", id, err)
		}

		return outbox.Write(ctx, tx, TopicExpired, Event{CheckoutID: id, UserID: userID})
	})
	return id, err
}

// end cancels the orders of a locked, pending checkout, and gives back its voucher
// and stock. The voucher comes first, as in Create, so that they cannot block each
// other.
func (c *Canceller) end(ctx context.Context, tx pgx.Tx, id uuid.UUID, to ending, changedBy *uuid.UUID) error {
	items, err := c.repo.End(ctx, tx, id, to, changedBy)
	if err != nil {
		return err
	}

	if err := c.vouchers.Return(ctx, tx, id); err != nil {
		return err
	}

	return c.stock.Release(ctx, tx, items)
}
