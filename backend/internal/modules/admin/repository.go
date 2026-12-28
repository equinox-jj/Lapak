package admin

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/gen/db"
)

type Repository struct {
	queries *db.Queries
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{queries: db.New(pool)}
}

// AuditLogs returns at most maxRows entries, newest first.
func (r *Repository) AuditLogs(ctx context.Context, f AuditFilter, maxRows int) ([]AuditLog, error) {
	rows, err := r.queries.ListAuditLogs(ctx, db.ListAuditLogsParams{
		ActorID:    f.ActorID,
		EntityType: f.EntityType,
		EntityID:   f.EntityID,
		BeforeID:   f.BeforeID,
		MaxRows:    int64(maxRows),
	})
	if err != nil {
		return nil, fmt.Errorf("list audit logs: %w", err)
	}

	logs := make([]AuditLog, len(rows))
	for i, row := range rows {
		logs[i] = AuditLog{
			ID:         row.ID,
			ActorID:    row.ActorID,
			Action:     row.Action,
			EntityType: row.EntityType,
			EntityID:   row.EntityID,
			Changes:    row.Changes,
			CreatedAt:  row.CreatedAt,
		}
		if row.ActorName != nil {
			logs[i].ActorName = *row.ActorName
		}
	}

	return logs, nil
}
