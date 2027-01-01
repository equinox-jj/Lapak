// Command worker delivers outbox events and runs background jobs.
package main

import (
	"time"

	"go.uber.org/fx"

	"github.com/equinox-jj/Lapak/backend/internal/modules/auth"
	"github.com/equinox-jj/Lapak/backend/internal/modules/checkout"
	"github.com/equinox-jj/Lapak/backend/internal/modules/inventory"
	"github.com/equinox-jj/Lapak/backend/internal/modules/notification"
	"github.com/equinox-jj/Lapak/backend/internal/modules/order"
	"github.com/equinox-jj/Lapak/backend/internal/modules/payment"
	"github.com/equinox-jj/Lapak/backend/internal/modules/voucher"
	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
	"github.com/equinox-jj/Lapak/backend/internal/platform/idempotency"
	"github.com/equinox-jj/Lapak/backend/internal/platform/mailer"
	"github.com/equinox-jj/Lapak/backend/internal/platform/observability"
	"github.com/equinox-jj/Lapak/backend/internal/platform/outbox"
	"github.com/equinox-jj/Lapak/backend/internal/platform/postgres"
	"github.com/equinox-jj/Lapak/backend/internal/platform/push"
	"github.com/equinox-jj/Lapak/backend/internal/platform/schedule"
)

func options() fx.Option {
	return fx.Options(
		fx.StopTimeout(30*time.Second),
		observability.Module,
		config.Module,
		postgres.Module,
		mailer.Module,
		push.Module,
		auth.WorkerModule,
		inventory.WorkerModule,
		voucher.WorkerModule,
		checkout.WorkerModule,
		payment.WorkerModule,
		order.WorkerModule,
		notification.WorkerModule,
		idempotency.WorkerModule,
		fx.Provide(
			func(s *inventory.Service) checkout.Stock { return s },
			func(s *voucher.Service) checkout.UsedVouchers { return s },
		),
		outbox.Module,
		schedule.Module,
	)
}

func main() { fx.New(options()).Run() }
