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
	pool  *pgxpool.Pool
	repo  *Repository
	stock Stock
}

func NewCanceller(pool *pgxpool.Pool, repo *Repository, stock Stock) *Canceller {
	return &Canceller{pool: pool, repo: repo, stock: stock}
}

func newExpiryJob(c *Canceller) schedule.Job {
	return schedule.Job{Name: "expire checkouts", Every: time.Minute, Run: c.ExpireDue}
}

// Cancel ends the user's unpaid checkout with all its orders (BR-ORD-2). It does
// nothing when that was done before.
func (c *Canceller) Cancel(ctx context.Context, userID, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, c.pool, func(tx pgx.Tx) error {
		status, err := c.repo.Lock(ctx, tx, userID, id)
		if err != nil {
			return err
		}

		switch status {
		case statusPending:
			return c.end(ctx, tx, id, statusCancelled, &userID, "The buyer cancelled before paying.")
		case statusCancelled:
			return nil
		default:
			return ErrNotPending
		}
	})
}

// ExpireDue ends every checkout that was not paid in time (BR-PAY-2). Each has
// its own transaction, so one that fails does not stop the others.
func (c *Canceller) ExpireDue(ctx context.Context) error {
	var (
		failed  = []uuid.UUID{}
		errs    []error
		expired int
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

		expired++
	}

	if expired > 0 {
		slog.InfoContext(ctx, "expired unpaid checkouts", "count", expired)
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
		if err := c.end(ctx, tx, id, statusExpired, nil, "The payment time ran out."); err != nil {
			return fmt.Errorf("expire checkout %s: %w", id, err)
		}

		return outbox.Write(ctx, tx, TopicExpired, Expired{CheckoutID: id, UserID: userID})
	})
	return id, err
}

// end releases the stock of a locked, pending checkout and cancels its orders.
// changedBy is nil when the system does it.
func (c *Canceller) end(
	ctx context.Context,
	tx pgx.Tx,
	id uuid.UUID,
	status string,
	changedBy *uuid.UUID,
	note string,
) error {
	items, err := c.repo.End(ctx, tx, id, status, changedBy, note)
	if err != nil {
		return err
	}

	return c.stock.Release(ctx, tx, items)
}
