// Package access decides what users may do: roles, permissions and checks.
package access

import "go.uber.org/fx"

var Module = fx.Module("access",
	fx.Provide(NewRepository, newCache, NewService, NewHandler),
	fx.Invoke(seedAdmin),
)
