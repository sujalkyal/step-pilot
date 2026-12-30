package worker

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/sujalkyal/step-pilot/backend/internal/engine"
	"github.com/sujalkyal/step-pilot/backend/internal/run"
)

const (
	pollInterval    = 250 * time.Millisecond
	cleanupInterval = time.Minute
)

type Worker struct {
	store    *run.Store
	executor *engine.Engine
}

func New(
	store *run.Store,
	executor *engine.Engine,
) *Worker {
	return &Worker{
		store:    store,
		executor: executor,
	}
}

// Run processes one claimed workflow at a time.
//
// Cancellation prevents new claims. An already claimed execution
// is allowed to finish within its execution and persistence deadlines.
func (w *Worker) Run(
	ctx context.Context,
) error {
	slog.Info("Execution worker started")

	defer slog.Info("Execution worker stopped")

	// A zero time makes the first cleanup eligible immediately.
	var nextCleanup time.Time

	for {
		if ctx.Err() != nil {
			return nil
		}

		// Perform bounded cleanup between executions,
		// including periods when the queue is empty.
		if !time.Now().Before(nextCleanup) {
			stats, err := w.store.CleanupExpiredVisitors(
				context.WithoutCancel(ctx),
			)

			if err != nil {
				return fmt.Errorf(
					"clean expired sandbox data: %w",
					err,
				)
			}

			nextCleanup = time.Now().Add(cleanupInterval)

			if stats.RunsDeleted > 0 ||
				stats.SessionsDeleted > 0 {
				slog.Info(
					"Expired sandbox data cleaned",
					"runs_deleted", stats.RunsDeleted,
					"sessions_deleted", stats.SessionsDeleted,
				)
			}
		}

		// Shutdown may have been requested during cleanup.
		if ctx.Err() != nil {
			return nil
		}

		// A claim already in flight may finish during shutdown.
		// WriteTx supplies its own bounded database context.
		claimed, err := w.store.Claim(
			context.WithoutCancel(ctx),
		)

		if err != nil {
			// A failed or uncertain database transition is not
			// a normal workflow failure. Stop the worker.
			return fmt.Errorf("claim execution: %w", err)
		}

		if claimed == nil {
			select {
			case <-ctx.Done():
				return nil

			case <-time.After(pollInterval):
				continue
			}
		}

		runCtx, cancelRun := context.WithDeadline(
			context.WithoutCancel(ctx),
			claimed.StartedAt.Add(
				engine.DefaultRunTimeout,
			),
		)

		outcome, err := w.executor.Execute(
			runCtx,
			claimed.Definition,
			claimed.Input,
			claimed.Scenario,
			w.store.Recorder(
				claimed.ProjectID,
				claimed.ID,
			),
		)

		cancelRun()

		if err != nil {
			// Do not claim another run after uncertain
			// execution persistence.
			return fmt.Errorf("execute workflow: %w", err)
		}

		slog.Info(
			"Workflow execution finished",
			"run_id", claimed.ID,
			"status", outcome.Status,
		)

		// A normal business failure has a persisted outcome
		// and is not a fatal worker error.
	}
}
