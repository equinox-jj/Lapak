// Command worker runs background jobs. It has none yet: outbox delivery
// arrives with accounts and sessions (feature 1).
package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	goredis "github.com/redis/go-redis/v9"
	"go.uber.org/fx"

	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
	"github.com/equinox-jj/Lapak/backend/internal/platform/observability"
	"github.com/equinox-jj/Lapak/backend/internal/platform/postgres"
	"github.com/equinox-jj/Lapak/backend/internal/platform/redis"
)

func main() {
	fx.New(
		fx.StopTimeout(30*time.Second),
		observability.Module,
		config.Module,
		postgres.Module,
		redis.Module,
		fx.Invoke(run),
	).Run()
}

func run(lc fx.Lifecycle, _ *pgxpool.Pool, _ *goredis.Client) {
	lc.Append(fx.StartStopHook(
		func(ctx context.Context) { slog.InfoContext(ctx, "worker started") },
		func(ctx context.Context) { slog.InfoContext(ctx, "worker stopped") },
	))
}
