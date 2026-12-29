// Package inventory keeps the stock of every variant.
package inventory

import "go.uber.org/fx"

var Module = fx.Module("inventory", fx.Provide(NewRepository, NewService, NewHandler))
