// Package order takes paid orders to the buyer.
package order

import (
	"go.uber.org/fx"

	"github.com/equinox-jj/Lapak/backend/internal/platform/schedule"
)

var (
	// Module serves the API.
	Module = fx.Module("order", fx.Provide(NewRepository, NewService, NewHandler))

	// WorkerModule delivers and completes orders when their time comes.
	WorkerModule = fx.Module("order", fx.Provide(NewRepository, NewClock, schedule.AsJob(newClockJob)))
)
