// Package checkout turns a cart into orders.
package checkout

import "go.uber.org/fx"

var Module = fx.Module("checkout", fx.Provide(NewRepository, NewService, NewHandler))
