// Command worker delivers outbox events and runs background jobs.
package main

import (
	"time"

	"go.uber.org/fx"

	"github.com/equinox-jj/Lapak/backend/internal/modules/auth"
	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
	"github.com/equinox-jj/Lapak/backend/internal/platform/mailer"
	"github.com/equinox-jj/Lapak/backend/internal/platform/observability"
	"github.com/equinox-jj/Lapak/backend/internal/platform/outbox"
	"github.com/equinox-jj/Lapak/backend/internal/platform/postgres"
)

func options() fx.Option {
	return fx.Options(
		fx.StopTimeout(30*time.Second),
		observability.Module,
		config.Module,
		postgres.Module,
		mailer.Module,
		auth.WorkerModule,
		outbox.Module,
	)
}

func main() { fx.New(options()).Run() }
