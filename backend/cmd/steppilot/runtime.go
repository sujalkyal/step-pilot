package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sujalkyal/step-pilot/backend/internal/action"
	"github.com/sujalkyal/step-pilot/backend/internal/auth"
	"github.com/sujalkyal/step-pilot/backend/internal/engine"
	"github.com/sujalkyal/step-pilot/backend/internal/httpapi"
	"github.com/sujalkyal/step-pilot/backend/internal/run"
	"github.com/sujalkyal/step-pilot/backend/internal/worker"
	"github.com/sujalkyal/step-pilot/backend/internal/workflow"
)

// serveRuntime owns the lifetime of the HTTP server and worker.
// The caller owns the listener and PostgreSQL pool.
func serveRuntime(
	ctx context.Context,
	listener net.Listener,
	pool *pgxpool.Pool,
	publicOrigin string,
	secureCookies bool,
) error {
	registry := action.NewRegistry()
	store := run.New(pool, registry)
	executor := engine.New(registry)
	workflowStore := workflow.NewStore(pool, registry)

	var ready atomic.Bool
	var storageFailed atomic.Bool

	startupCtx, cancelStartup := context.WithTimeout(
		ctx,
		30*time.Second,
	)
	defer cancelStartup()

	initialized, err := store.CheckDemoPin(
		startupCtx,
	)
	if err != nil {
		return err
	}

	if initialized {
		count, err := store.Reconcile(startupCtx)

		if err != nil {
			return err
		}

		slog.Info(
			"Startup reconciliation completed",
			"interrupted_runs", count,
		)
	} else {
		slog.Warn(
			"Project demonstration is not initialized; execution disabled",
		)
	}

	cancelStartup()

	workerCtx, stopWorker := context.WithCancel(ctx)
	defer stopWorker()

	// A nil channel disables its select case.
	var workerDone chan error

	if initialized {
		executionWorker := worker.New(
			store,
			executor,
		)

		workerDone = make(chan error, 1)

		ready.Store(true)

		go func(done chan<- error) {
			err := executionWorker.Run(workerCtx)

			ready.Store(false)

			done <- err
		}(workerDone)
	}

	checkReady := func() bool {
		if ctx.Err() != nil || !ready.Load() {
			return false
		}

		// Readiness must not remain healthy when database
		// connectivity is lost.
		probeCtx, cancelProbe := context.WithTimeout(
			context.Background(),
			time.Second,
		)
		defer cancelProbe()

		if err := pool.Ping(probeCtx); err != nil {
			storageFailed.Store(true)
			ready.Store(false)
			stopWorker()

			return false
		}

		return ready.Load() && ctx.Err() == nil
	}

	handler := newHandler(checkReady)

	handler.Handle(
		"/api/v1/",
		httpapi.NewAuthenticated(
			store,
			workflowStore,
			registry,
			checkReady,
			auth.NewStore(pool),
			publicOrigin,
			secureCookies,
		),
	)

	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
	}

	serverErrors := make(chan error, 1)

	go func() {
		serverErrors <- server.Serve(listener)
	}()

	slog.Info(
		"StepPilot server listening",
		"address", listener.Addr().String(),
	)

	var serverErr error
	serverFinished := false
	workerFailed := false

waitLoop:
	for {
		select {
		case <-ctx.Done():
			break waitLoop

		case err := <-serverErrors:
			serverErr = err
			serverFinished = true

			break waitLoop

		case err := <-workerDone:
			workerDone = nil

			ready.Store(false)

			if err != nil || storageFailed.Load() || ctx.Err() == nil {
				workerFailed = true

				slog.Error(
					"Execution worker halted; controlled restart required",
				)
			}

			// Keep liveness available, but never restart
			// the worker automatically in Phase 1.
		}
	}

	// Stop new execution work before shutting down the HTTP server.
	ready.Store(false)
	stopWorker()

	// Existing actions are cooperative and bounded by the
	// engine's execution and database-write deadlines.
	if workerDone != nil {
		if err := <-workerDone; err != nil {
			workerFailed = true
		}
	}

	shutdownCtx, cancelShutdown := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancelShutdown()

	if err := server.Shutdown(shutdownCtx); err != nil {
		_ = server.Close()

		return errors.New(
			"HTTP server shutdown did not complete cleanly",
		)
	}

	if !serverFinished {
		serverErr = <-serverErrors
	}

	if serverErr != nil &&
		!errors.Is(serverErr, http.ErrServerClosed) {
		return errors.New(
			"HTTP server stopped unexpectedly",
		)
	}

	slog.Info("StepPilot server stopped")

	if workerFailed || storageFailed.Load() {
		return errors.New(
			"execution worker halted; restart required",
		)
	}

	return nil
}
