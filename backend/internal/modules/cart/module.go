// Package cart keeps what users and guests want to buy.
package cart

import "go.uber.org/fx"

var Module = fx.Module("cart", fx.Provide(NewRepository, NewService, NewHandler))
