// Package checkout turns a cart into orders.
package checkout

import (
	"go.uber.org/fx"

	"github.com/equinox-jj/Lapak/backend/internal/platform/schedule"
)

var (
	// Module serves the API.
	Module = fx.Module("checkout", fx.Provide(NewRepository, NewService, NewCanceller, NewHandler))

	// WorkerModule expires unpaid checkouts.
	WorkerModule = fx.Module("checkout", fx.Provide(
		NewRepository,
		NewCanceller,
		schedule.AsJob(newExpiryJob),
	))
)
