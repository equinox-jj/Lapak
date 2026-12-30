// Command seed fills the demo store with products, then exits. It does nothing
// when DEMO_SELLER_EMAIL is empty or the store already has products.
package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"time"

	"go.uber.org/fx"

	"github.com/equinox-jj/Lapak/backend/internal/modules/access"
	"github.com/equinox-jj/Lapak/backend/internal/modules/auth"
	"github.com/equinox-jj/Lapak/backend/internal/modules/catalog"
	"github.com/equinox-jj/Lapak/backend/internal/modules/inventory"
	"github.com/equinox-jj/Lapak/backend/internal/modules/store"
	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
	"github.com/equinox-jj/Lapak/backend/internal/platform/observability"
	"github.com/equinox-jj/Lapak/backend/internal/platform/postgres"
	"github.com/equinox-jj/Lapak/backend/internal/platform/ratelimit"
	"github.com/equinox-jj/Lapak/backend/internal/platform/redis"
	"github.com/equinox-jj/Lapak/backend/internal/platform/storage"
)

const timeout = 5 * time.Minute

func main() {
	if err := run(); err != nil {
		slog.Error("seed failed", "error", err)
		os.Exit(1)
	}
}

func run() (err error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	var (
		cfg    config.Config
		stores *store.Service
		goods  *catalog.Service
	)

	app := fx.New(
		observability.Module,
		config.Module,
		postgres.Module,
		redis.Module,
		ratelimit.Module,
		storage.Module,
		auth.Module,
		access.Module,
		store.Module, // opens the demo store on start
		inventory.Module,
		catalog.Module,
		fx.Provide(
			func(s *auth.Service) access.Accounts { return s },
			func(s *auth.Service) store.Accounts { return s },
			func(s *access.Service) store.Access { return s },
			func(s *store.Service) catalog.Stores { return s },
			func(s *inventory.Service) catalog.Stock { return s },
		),
		fx.Populate(&cfg, &stores, &goods),
	)
	if err := app.Start(ctx); err != nil {
		return err
	}

	defer func() { err = errors.Join(err, app.Stop(ctx)) }()

	if cfg.DemoSellerEmail == "" {
		slog.InfoContext(ctx, "no demo seller, nothing to seed")
		return nil
	}

	storeID, found, err := stores.StoreOf(ctx, cfg.DemoSellerEmail)
	if err != nil {
		return err
	}

	if !found {
		return errors.New("the demo seller has no store")
	}

	return goods.SeedDemoProducts(ctx, storeID)
}
