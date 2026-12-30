// Package voucher handles the discounts of stores and the platform.
package voucher

import "go.uber.org/fx"

var (
	// Module serves the API.
	Module = fx.Module("voucher", fx.Provide(NewRepository, NewService, NewHandler))

	// WorkerModule returns the vouchers of checkouts that expire.
	WorkerModule = fx.Module("voucher", fx.Provide(NewRepository, NewService))
)
