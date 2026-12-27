// Package observability sets up structured logging.
package observability

import (
	"log/slog"
	"os"

	"go.uber.org/fx"
	"go.uber.org/fx/fxevent"
)

// Module writes JSON logs, including Fx's own lifecycle events.
var Module = fx.Options(
	fx.Provide(func() *slog.Logger {
		l := slog.New(slog.NewJSONHandler(os.Stdout, nil))
		slog.SetDefault(l)
		return l
	}),
	fx.WithLogger(func(l *slog.Logger) fxevent.Logger {
		f := &fxevent.SlogLogger{Logger: l}
		f.UseLogLevel(slog.LevelDebug) // errors still show; wiring noise does not
		return f
	}),
)
