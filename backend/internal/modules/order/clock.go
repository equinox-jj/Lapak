package order

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/platform/schedule"
)

const batchSize = 100

// Clock moves orders on when nobody does. It is apart from Service because the
// worker needs only this.
type Clock struct {
	pool *pgxpool.Pool
	repo *Repository
}

func NewClock(pool *pgxpool.Pool, repo *Repository) *Clock { return &Clock{pool: pool, repo: repo} }

func newClockJob(c *Clock) schedule.Job {
	return schedule.Job{Name: "deliver and complete orders", Every: time.Minute, Run: c.MoveDue}
}

// MoveDue delivers orders that were shipped 7 days ago (BR-ORD-3) and completes
// those that were delivered 3 days ago (BR-ORD-4).
func (c *Clock) MoveDue(ctx context.Context) error {
	return errors.Join(
		c.moveAll(ctx, Shipped, Delivered, "7 days passed since shipping."),
		c.moveAll(ctx, Delivered, Completed, ""),
	)
}

func (c *Clock) moveAll(ctx context.Context, from, to Status, note string) error {
	total := 0
	for moved := batchSize; moved == batchSize; {
		err := pgx.BeginFunc(ctx, c.pool, func(tx pgx.Tx) error {
			ids, err := c.repo.LockDue(ctx, tx, from, batchSize)
			if err != nil {
				return err
			}

			for _, id := range ids {
				if err := c.repo.Move(ctx, tx, id, from, to, nil, note); err != nil {
					return err
				}
			}

			moved = len(ids)
			return nil
		})
		if err != nil {
			return err
		}

		total += moved
	}

	if total > 0 {
		slog.InfoContext(ctx, "moved orders that were due", "to", to, "count", total)
	}

	return nil
}
