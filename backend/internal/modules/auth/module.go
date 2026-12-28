// Package auth handles accounts and sessions.
package auth

import "go.uber.org/fx"

var Module = fx.Module("auth", fx.Provide(NewRepository, NewService, NewHandler))
