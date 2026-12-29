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
