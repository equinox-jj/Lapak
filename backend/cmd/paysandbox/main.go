// Command paysandbox runs a payment provider that moves no money, for local use
// and demos.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/equinox-jj/Lapak/backend/internal/paysandbox"
)

func main() {
	if err := run(); err != nil {
		slog.Error("payment sandbox failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg := paysandbox.Config{
		Secret:     os.Getenv("PAYMENT_SECRET"),
		PublicURL:  os.Getenv("PAYMENT_PUBLIC_URL"),
		WebhookURL: os.Getenv("PAYMENT_WEBHOOK_URL"),
	}
	if cfg.Secret == "" || cfg.PublicURL == "" || cfg.WebhookURL == "" {
		return errors.New("PAYMENT_SECRET, PAYMENT_PUBLIC_URL and PAYMENT_WEBHOOK_URL are required")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	sandbox := paysandbox.New(cfg)
	defer sandbox.Close()

	server := &http.Server{Addr: ":8080", Handler: sandbox, ReadHeaderTimeout: 5 * time.Second}
	failed := make(chan error, 1)
	go func() { failed <- server.ListenAndServe() }()

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}

	stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	return server.Shutdown(stopCtx)
}
