// Package notification tells people what happened to their orders and stores.
package notification

import (
	"go.uber.org/fx"

	"github.com/equinox-jj/Lapak/backend/internal/platform/outbox"
)

var (
	// Module serves the API.
	Module = fx.Module("notification", fx.Provide(NewRepository, NewService, NewHandler))

	// WorkerModule turns events of other modules into notifications.
	WorkerModule = fx.Module("notification", fx.Provide(
		NewRepository,
		newNotifier,
		outbox.AsHandler(newPaidHandler),
		outbox.AsHandler(newExpiredHandler),
		outbox.AsHandler(newDraftedHandler),
		outbox.AsHandler(newOrderHandler),
		outbox.AsHandler(newLowStockHandler),
		outbox.AsHandler(newEmailHandler),
		outbox.AsHandler(newPushHandler),
	))
)
