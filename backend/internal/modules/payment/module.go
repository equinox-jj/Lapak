// Package payment collects money for checkouts through a payment provider.
package payment

import (
	"go.uber.org/fx"

	"github.com/equinox-jj/Lapak/backend/internal/platform/outbox"
)

var (
	// Module serves the API.
	Module = fx.Module("payment", fx.Provide(NewRepository, newSandbox, NewService, NewHandler))

	// WorkerModule sends refunds to the provider.
	WorkerModule = fx.Module("payment", fx.Provide(NewRepository, newSandbox, outbox.AsHandler(newRefundHandler)))
)
