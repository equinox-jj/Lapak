// Package payment collects money for checkouts through a payment provider.
package payment

import (
	"go.uber.org/fx"

	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
	"github.com/equinox-jj/Lapak/backend/internal/platform/outbox"
)

var (
	// Module serves the API.
	Module = fx.Module("payment", fx.Provide(NewRepository, newProvider, NewService, NewHandler))

	// WorkerModule sends refunds to the provider.
	WorkerModule = fx.Module("payment", fx.Provide(NewRepository, newProvider, outbox.AsHandler(newRefundHandler)))
)

// newProvider returns Midtrans when it has a key, and otherwise the sandbox.
func newProvider(cfg config.Config) (Provider, error) {
	if cfg.MidtransServerKey != "" {
		return newMidtrans(cfg)
	}

	return newSandbox(cfg)
}
