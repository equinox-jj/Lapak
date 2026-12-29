// Package inventory keeps the stock of every variant.
package inventory

import "go.uber.org/fx"

var (
	// Module serves the API.
	Module = fx.Module("inventory", fx.Provide(NewRepository, NewService, NewHandler))

	// WorkerModule is for jobs that change stock.
	WorkerModule = fx.Module("inventory", fx.Provide(NewRepository, NewService))
)
