package admin

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Service struct {
	pool *pgxpool.Pool
	repo *Repository
}

func NewService(pool *pgxpool.Pool, repo *Repository) *Service {
	return &Service{pool: pool, repo: repo}
}

// AuditLogs returns one page and whether there are more.
func (s *Service) AuditLogs(ctx context.Context, f AuditFilter, limit int) ([]AuditLog, bool, error) {
	logs, err := s.repo.AuditLogs(ctx, f, limit+1)
	if err != nil {
		return nil, false, err
	}

	if len(logs) > limit {
		return logs[:limit], true, nil
	}

	return logs, false, nil
}
