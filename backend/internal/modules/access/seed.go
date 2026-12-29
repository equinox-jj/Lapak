package access

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"go.uber.org/fx"

	"github.com/equinox-jj/Lapak/backend/internal/platform/audit"
	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
)

// Accounts is the part of the auth module that seeding needs.
type Accounts interface {
	// EnsureAccount returns the account with these credentials, creating it if
	// the address is free.
	EnsureAccount(ctx context.Context, email, password, fullName string) (uuid.UUID, error)
}

func seedAdmin(lc fx.Lifecycle, cfg config.Config, s *Service, accounts Accounts) {
	if cfg.AdminEmail == "" {
		return
	}

	lc.Append(fx.StartHook(func(ctx context.Context) error {
		if err := s.seedAdmin(ctx, accounts, cfg.AdminEmail, cfg.AdminPassword); err != nil {
			return fmt.Errorf("create the admin in ADMIN_EMAIL: %w", err)
		}

		return nil
	}))
}

// seedAdmin gives the account the admin role when no user can manage roles.
// Several API processes may start at once.
func (s *Service) seedAdmin(ctx context.Context, accounts Accounts, email, password string) error {
	var found bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		found, err = s.repo.HasRoleManager(ctx, tx)
		return err
	})
	if err != nil || found {
		return err
	}

	userID, err := accounts.EnsureAccount(ctx, email, password, "Admin")
	if err != nil {
		return err
	}

	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.repo.LockRoleManagers(ctx, tx); err != nil {
			return err
		}

		found, err = s.repo.HasRoleManager(ctx, tx)
		if err != nil || found {
			return err
		}

		if err := s.repo.AssignAdmin(ctx, tx, userID); err != nil {
			return err
		}

		return audit.Write(ctx, tx, audit.Entry{
			Action:     "user.seed_admin",
			EntityType: "user",
			EntityID:   userID.String(),
		})
	})
	if err != nil || found {
		return err
	}

	s.cache.clear(ctx)
	slog.InfoContext(ctx, "admin created", "userId", userID)
	return nil
}
