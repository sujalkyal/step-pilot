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
	var err error

	switch {
	case len(os.Args) == 2 && os.Args[1] == "serve":
		err = serve()

	case len(os.Args) == 2 && os.Args[1] == "init":
		err = initProject()

	case len(os.Args) == 3 &&
		os.Args[1] == "key" &&
		os.Args[2] == "create":
		err = createAPIKey()

	case len(os.Args) == 4 &&
		os.Args[1] == "key" &&
		os.Args[2] == "revoke":
		err = revokeAPIKey(os.Args[3])

	default:
		fmt.Fprintln(
			os.Stderr,
			"usage: steppilot serve | init | key create | key revoke KEY_ID",
		)

		os.Exit(2)
	}

	if err != nil {
		slog.Error("StepPilot command failed", "error", err)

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
		cfg.PublicOrigin,
		cfg.AppEnv == "hosted",
	)
}
