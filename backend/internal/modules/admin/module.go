// Package admin serves admin tools that belong to no other module.
package admin

import "go.uber.org/fx"

var Module = fx.Module("admin", fx.Provide(NewRepository, NewService, NewHandler))
