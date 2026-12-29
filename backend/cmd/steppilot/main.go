package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/sujalkyal/step-pilot/backend/internal/config"
	"github.com/sujalkyal/step-pilot/backend/internal/postgres"
)

func main() {
	if len(os.Args) != 2 || os.Args[1] != "serve" {
		fmt.Fprintln(os.Stderr, "usage: steppilot serve")
		os.Exit(2)
	}

	if err := serve(); err != nil {
		slog.Error("server stopped with an error", "error", err)
		os.Exit(1)
	}
}

func newHandler(ready func() bool) *http.ServeMux {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /livez", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("{\"status\":\"ok\"}\n"))
	})

	mux.HandleFunc("GET /readyz", func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		w.Header().Set(
			"Content-Type",
			"application/json",
		)

		if ready != nil && ready() {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("{\"status\":\"ok\"}\n"))
			return
		}

		w.WriteHeader(http.StatusServiceUnavailable)

		_, _ = w.Write(
			[]byte("{\"status\":\"unavailable\"}\n"),
		)
	})

	return mux
}

func serve() error {
	cfg, err := config.Load()

	if err != nil {
		return fmt.Errorf(
			"load configuration: %w",
			err,
		)
	}

	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	startupCtx, cancel := context.WithTimeout(
		ctx,
		5*time.Second,
	)

	pool, err := postgres.Open(
		startupCtx,
		cfg,
	)

	cancel()

	if err != nil {
		return fmt.Errorf(
			"initialize database: %w",
			err,
		)
	}

	defer pool.Close()

	slog.Info(
		"PostgreSQL connection verified",
		"max_connections", cfg.DBMaxConns,
	)

	listener, err := net.Listen(
		"tcp",
		cfg.HTTPAddr,
	)

	if err != nil {
		return fmt.Errorf(
			"open HTTP listener: %w",
			err,
		)
	}

	defer listener.Close()

	return serveRuntime(
		ctx,
		listener,
		pool,
	)
}
