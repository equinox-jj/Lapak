// Package review handles what buyers think of products, and the answers of stores.
package review

import "go.uber.org/fx"

var Module = fx.Module("review", fx.Provide(NewRepository, NewService, NewHandler))
