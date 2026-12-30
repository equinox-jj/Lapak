// Package agent gives AI assistants limited access to the API.
package agent

import "go.uber.org/fx"

var Module = fx.Module("agent", fx.Provide(NewRepository, NewService, NewHandler))
