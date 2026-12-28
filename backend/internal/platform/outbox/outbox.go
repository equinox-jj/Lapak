// Package outbox delivers rows of outbox_events to handlers in the worker.
package outbox

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/fx"

	"github.com/equinox-jj/Lapak/backend/internal/gen/db"
)

const (
	maxAttempts  = 10
	pollInterval = time.Second

	// Shorter than the first retry delay, so an attempt ends before the next
	// can start, and than the app's stop timeout.
	handleTimeout = 20 * time.Second
)

// Handler processes one topic. Delivery can repeat, so Handle must be
// idempotent. Events whose topic has no handler wait in the table.
type Handler struct {
	Topic  string
	Handle func(ctx context.Context, payload []byte) error
}

// AsHandler registers a constructor that returns a Handler.
func AsHandler(constructor any) any {
	return fx.Annotate(constructor, fx.ResultTags(`group:"outbox"`))
}

var Module = fx.Module("outbox",
	fx.Provide(fx.Annotate(newRelay, fx.ParamTags(``, `group:"outbox"`))),
	fx.Invoke(run),
)

type relay struct {
	queries  *db.Queries
	topics   []string
	handlers map[string]Handler
}

func newRelay(pool *pgxpool.Pool, handlers []Handler) (*relay, error) {
	r := &relay{queries: db.New(pool), handlers: map[string]Handler{}}
	for _, h := range handlers {
		if _, ok := r.handlers[h.Topic]; ok {
			return nil, fmt.Errorf("outbox topic %s has two handlers", h.Topic)
		}

		r.handlers[h.Topic] = h
		r.topics = append(r.topics, h.Topic)
	}

	return r, nil
}

func run(lc fx.Lifecycle, r *relay) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	lc.Append(fx.Hook{
		OnStart: func(context.Context) error {
			go func() {
				defer close(done)
				r.loop(ctx)
			}()

			return nil
		},
		OnStop: func(stopCtx context.Context) error {
			cancel()

			select {
			case <-done: // the event in progress has finished
				return nil
			case <-stopCtx.Done():
				return stopCtx.Err()
			}
		},
	})
}

func (r *relay) loop(ctx context.Context) {
	for ctx.Err() == nil {
		found, err := r.deliverNext(ctx)
		if err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "outbox delivery", "error", err)
		}

		if found && err == nil {
			continue
		}

		select {
		case <-ctx.Done():
		case <-time.After(pollInterval):
		}
	}
}

// deliverNext handles one due event and reports whether there was one. A
// failed event is not an error here: it is logged and tried again later.
func (r *relay) deliverNext(ctx context.Context) (bool, error) {
	event, err := r.queries.ClaimOutboxEvent(ctx, db.ClaimOutboxEventParams{
		MaxAttempts: maxAttempts,
		Topics:      r.topics,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("claim event: %w", err)
	}

	// Shutdown lets the event finish instead of cancelling it.
	ctx = context.WithoutCancel(ctx)
	handleCtx, cancel := context.WithTimeout(ctx, handleTimeout)
	defer cancel()

	if err := r.handlers[event.Topic].Handle(handleCtx, event.Payload); err != nil {
		msg := "outbox event failed, will retry"
		if event.Attempts >= maxAttempts {
			msg = "outbox event is dead"
		}

		slog.ErrorContext(ctx, msg, "error", err,
			"eventId", event.ID, "topic", event.Topic, "attempt", event.Attempts)
		return true, nil
	}

	markCtx, cancelMark := context.WithTimeout(ctx, 5*time.Second)
	defer cancelMark()

	if err := r.queries.MarkOutboxEventPublished(markCtx, event.ID); err != nil {
		return true, fmt.Errorf("mark event %d published: %w", event.ID, err)
	}

	return true, nil
}
