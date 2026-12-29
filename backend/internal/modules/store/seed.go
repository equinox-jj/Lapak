package store

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jackc/pgx/v5"
	"go.uber.org/fx"

	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
)

const (
	demoStoreName        = "Lapak Demo"
	demoStoreDescription = "A sample store for trying out Lapak."
)

func seedDemoStore(lc fx.Lifecycle, cfg config.Config, s *Service) {
	if cfg.DemoSellerEmail == "" {
		return
	}

	lc.Append(fx.StartHook(func(ctx context.Context) error {
		if err := s.seedDemoStore(ctx, cfg.DemoSellerEmail, cfg.DemoSellerPassword); err != nil {
			return fmt.Errorf("create the store of DEMO_SELLER_EMAIL: %w", err)
		}

		return nil
	}))
}

// seedDemoStore opens and approves a store for the account, unless it has one.
// Several API processes may start at once.
func (s *Service) seedDemoStore(ctx context.Context, email, password string) error {
	email = strings.TrimSpace(email)

	// Before the password check, so that the seller can change the password.
	found, err := s.repo.OwnerHasStore(ctx, email)
	if err != nil || found {
		return err
	}

	ownerID, err := s.accounts.EnsureAccount(ctx, email, password, "Demo Seller")
	if err != nil {
		return err
	}

	var store Store
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		store, err = s.repo.Insert(ctx, tx, ownerID, demoStoreName, makeSlug(demoStoreName), demoStoreDescription)
		if err != nil {
			return err
		}

		_, err = s.review(ctx, tx, nil, store.ID, actionApprove, "")
		return err
	})
	if errors.Is(err, ErrHasStore) || errors.Is(err, ErrNameTaken) {
		// Another process may have been first. If not, the name is really taken.
		found, findErr := s.repo.OwnerHasStore(ctx, email)
		if findErr != nil {
			return findErr
		}

		if found {
			return nil
		}
	}
	if err != nil {
		return err
	}

	s.access.ClearCache(ctx)
	slog.InfoContext(ctx, "demo store created", "storeId", store.ID)
	return nil
}
