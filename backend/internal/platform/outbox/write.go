package outbox

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/equinox-jj/Lapak/backend/internal/gen/db"
)

// Write adds an event in the transaction that makes the change it describes, so
// that neither can happen without the other (BR-NTF-1).
func Write(ctx context.Context, tx pgx.Tx, topic string, event any) error {
	payload, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("encode %s event: %w", topic, err)
	}

	err = db.New(tx).InsertOutboxEvent(ctx, db.InsertOutboxEventParams{Topic: topic, Payload: payload})
	if err != nil {
		return fmt.Errorf("insert %s event: %w", topic, err)
	}

	return nil
}

// Finish marks an event as handled in the transaction that makes its changes, so
// that a repeated delivery cannot make them again. It reports false when that
// was done before, and the handler must then change nothing.
func Finish(ctx context.Context, tx pgx.Tx, event Event) (bool, error) {
	n, err := db.New(tx).FinishOutboxEvent(ctx, event.ID)
	if err != nil {
		return false, fmt.Errorf("finish outbox event %d: %w", event.ID, err)
	}

	return n > 0, nil
}
