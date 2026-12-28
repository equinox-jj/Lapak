package admin

import "context"

type Service struct {
	repo *Repository
}

func NewService(repo *Repository) *Service { return &Service{repo: repo} }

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
