// Package store handles opening and managing stores.
package store

import "go.uber.org/fx"

var Module = fx.Module("store",
	fx.Provide(NewRepository, NewService, NewHandler),
	fx.Invoke(seedDemoStore),
)
