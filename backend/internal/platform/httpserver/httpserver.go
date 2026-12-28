// Package httpserver creates the Gin engine and runs it for the life of the app.
package httpserver

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
)

var Module = fx.Module("httpserver",
	fx.Provide(newEngine, NewHealth),
	fx.Invoke(run),
)

func newEngine() (*gin.Engine, error) {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()

	// Trust no proxy until one is deployed, so clients cannot forge their IP.
	if err := r.SetTrustedProxies(nil); err != nil {
		return nil, err
	}

	r.Use(httpx.Recover(), httpx.TraceAndLog())
	r.NoRoute(func(c *gin.Context) {
		httpx.Fail(c, apperr.New("ROUTE_NOT_FOUND", "No such endpoint."))
	})

	return r, nil
}

func run(lc fx.Lifecycle, shutdown fx.Shutdowner, cfg config.Config, engine *gin.Engine) {
	// No WriteTimeout: it would cut off the order event stream.
	srv := &http.Server{
		Handler:           engine,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	lc.Append(fx.Hook{
		OnStart: func(ctx context.Context) error {
			// Listen here so a busy port fails startup.
			ln, err := new(net.ListenConfig).Listen(ctx, "tcp", cfg.HTTPAddr)
			if err != nil {
				return err
			}

			slog.InfoContext(ctx, "api listening", "addr", ln.Addr().String())
			go func() {
				if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
					slog.Error("http server stopped", "error", err)
					_ = shutdown.Shutdown(fx.ExitCode(1))
				}
			}()

			return nil
		},
		OnStop: srv.Shutdown, // drains requests until Fx's stop timeout
	})
}
