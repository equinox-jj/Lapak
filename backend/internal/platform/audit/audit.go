// Package audit records admin actions in audit_logs.
package audit

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/equinox-jj/Lapak/backend/internal/gen/db"
)

// Entry is one admin action. Before and After hold only what the action could
// change, and never secrets.
type Entry struct {
	ActorID    *uuid.UUID // nil when the system acted
	Action     string     // such as "role.update"
	EntityType string
	EntityID   string
	Before     any // nil when the entity is new
	After      any // nil when the entity was deleted
}

// Write records the action in the transaction that performs it, so that
// neither can happen without the other (BR-AUD-1).
func Write(ctx context.Context, tx pgx.Tx, e Entry) error {
	changes, err := json.Marshal(struct {
		Before any `json:"before,omitempty"`
		After  any `json:"after,omitempty"`
	}{e.Before, e.After})
	if err != nil {
		return fmt.Errorf("encode %s audit entry: %w", e.Action, err)
	}

	err = db.New(tx).InsertAuditLog(ctx, db.InsertAuditLogParams{
		ActorID:    e.ActorID,
		Action:     e.Action,
		EntityType: e.EntityType,
		EntityID:   e.EntityID,
		Changes:    changes,
	})
	if err != nil {
		return fmt.Errorf("insert %s audit entry: %w", e.Action, err)
	}

	return nil
}
