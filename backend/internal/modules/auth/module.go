// Package auth handles accounts and sessions.
package auth

import (
	"go.uber.org/fx"

	"github.com/equinox-jj/Lapak/backend/internal/platform/outbox"
)

var (
	// Module serves the API.
	Module = fx.Module("auth", fx.Provide(NewRepository, newSigner, newGoogle, NewService, NewHandler))

	// WorkerModule handles account events in the worker.
	WorkerModule = fx.Module("auth", fx.Provide(
		NewRepository,
		NewNotifier,
		outbox.AsHandler(newUserRegisteredHandler),
		outbox.AsHandler(newPasswordResetHandler),
	))
)
