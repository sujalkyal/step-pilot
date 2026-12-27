package run

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/sujalkyal/step-pilot/backend/internal/engine"
	"github.com/sujalkyal/step-pilot/backend/internal/postgres"
	"github.com/sujalkyal/step-pilot/backend/internal/workflow"
)

// Recorder persists execution evidence for one claimed run.
//
// Only trusted internal execution code should construct a Recorder.
type Recorder struct {
	store     *Store
	projectID string
	runID     string
}

// Compile-time verification that Recorder implements engine.Recorder.
var _ engine.Recorder = (*Recorder)(nil)

func (s *Store) Recorder(
	projectID string,
	runID string,
) *Recorder {
	return &Recorder{
		store:     s,
		projectID: projectID,
		runID:     runID,
	}
}

type stepState struct {
	ID       string
	Key      string
	Status   string
	Position int16
}

// StartStep records the beginning of a logical step and attempt.
func (r *Recorder) StartStep(
	ctx context.Context,
	stepKey string,
	resolvedInput map[string]string,
) error {
	return postgres.WriteTx(
		ctx,
		r.store.pool,
		func(ctx context.Context, tx pgx.Tx) error {
			if err := r.lockRunningRun(ctx, tx); err != nil {
				return err
			}

			step, err := r.firstUnfinishedStep(ctx, tx)
			if err != nil {
				return err
			}

			if step.Key != stepKey ||
				step.Status != "waiting" {
				return ErrInvalidTransition
			}

			// A resolution failure may legitimately leave
			// the resolved input absent. Use SQL NULL in that case.
			var input any

			if resolvedInput != nil {
				input = resolvedInput
			}

			var startedAt time.Time

			err = tx.QueryRow(ctx, `
				UPDATE steppilot.step_runs
				SET status = 'running',
				    resolved_input = $2::jsonb,
				    started_at = statement_timestamp()
				WHERE id = $1
				  AND status = 'waiting'
				RETURNING started_at
			`, step.ID, input).Scan(&startedAt)

			if errors.Is(err, pgx.ErrNoRows) {
				return ErrInvalidTransition
			}

			if err != nil {
				return postgres.DBError(
					"start logical step",
					err,
				)
			}

			tag, err := tx.Exec(ctx, `
				INSERT INTO steppilot.step_attempts (
					step_run_id,
					attempt_no,
					status,
					started_at
				)
				VALUES ($1, 1, 'running', $2)
			`, step.ID, startedAt)

			if err := expectOne(
				tag,
				err,
				"insert step attempt",
			); err != nil {
				return err
			}

			return appendEvent(
				ctx,
				tx,
				r.projectID,
				r.runID,
				"step.started",
				&stepKey,
				"Step execution started.",
			)
		},
	)
}

// FinishStep commits the result of an active step.
//
// A terminal result also completes the overall workflow run
// in the same transaction.
func (r *Recorder) FinishStep(
	ctx context.Context,
	stepKey string,
	outcome engine.Outcome,
	terminal bool,
) error {
	if err := validateOutcome(outcome); err != nil {
		return err
	}

	return postgres.WriteTx(
		ctx,
		r.store.pool,
		func(ctx context.Context, tx pgx.Tx) error {
			if err := r.lockRunningRun(ctx, tx); err != nil {
				return err
			}

			step, err := r.firstUnfinishedStep(ctx, tx)
			if err != nil {
				return err
			}

			if step.Key != stepKey ||
				step.Status != "running" {
				return ErrInvalidTransition
			}

			remaining, err := r.remainingSteps(
				ctx,
				tx,
				step.Position,
			)
			if err != nil {
				return err
			}

			failed := outcome.Status == engine.StatusFailed

			expectedTerminal := failed || len(remaining) == 0

			if terminal != expectedTerminal {
				return ErrInvalidTransition
			}

			var output any
			var errorCode any
			var errorMessage any

			if failed {
				errorCode = outcome.ErrorCode
				errorMessage = outcome.ErrorMessage
			} else {
				output = outcome.Output
			}

			// Close the active attempt.
			tag, err := tx.Exec(ctx, `
				UPDATE steppilot.step_attempts
				SET status = $2,
				    error_code = $3,
				    error_message = $4,
				    finished_at = statement_timestamp()
				WHERE step_run_id = $1
				  AND attempt_no = 1
				  AND status = 'running'
			`,
				step.ID,
				outcome.Status,
				errorCode,
				errorMessage,
			)

			if err := expectOne(
				tag,
				err,
				"finish step attempt",
			); err != nil {
				return err
			}

			// Close the logical step.
			tag, err = tx.Exec(ctx, `
				UPDATE steppilot.step_runs
				SET status = $2,
				    output = $3::jsonb,
				    error_code = $4,
				    error_message = $5,
				    finished_at = statement_timestamp()
				WHERE id = $1
				  AND status = 'running'
			`,
				step.ID,
				outcome.Status,
				output,
				errorCode,
				errorMessage,
			)

			if err := expectOne(
				tag,
				err,
				"finish logical step",
			); err != nil {
				return err
			}

			eventType := "step.succeeded"
			message := "Step completed successfully."

			if failed {
				eventType = "step.failed"
				message = "Step execution failed."
			}

			if err := appendEvent(
				ctx,
				tx,
				r.projectID,
				r.runID,
				eventType,
				&stepKey,
				message,
			); err != nil {
				return err
			}

			if !terminal {
				// Intermediate success. The run remains running.
				return nil
			}

			if failed {
				// Sequential execution stops after the first failure.
				// Every untouched step must be explicitly closed.
				for _, key := range remaining {
					tag, err := tx.Exec(ctx, `
						UPDATE steppilot.step_runs
						SET status = 'not_run',
						    finished_at = statement_timestamp()
						WHERE run_id = $1
						  AND step_key = $2
						  AND status = 'waiting'
					`, r.runID, key)

					if err := expectOne(
						tag,
						err,
						"close unstarted step",
					); err != nil {
						return err
					}

					if err := appendEvent(
						ctx,
						tx,
						r.projectID,
						r.runID,
						"step.not_run",
						&key,
						"Step did not execute because an earlier step failed.",
					); err != nil {
						return err
					}
				}
			}

			// Complete the parent run atomically with the final step.
			tag, err = tx.Exec(ctx, `
				UPDATE steppilot.runs
				SET status = $3,
				    output = $4::jsonb,
				    error_code = $5,
				    error_message = $6,
				    finished_at = statement_timestamp()
				WHERE project_id = $1
				  AND id = $2
				  AND status = 'running'
			`,
				r.projectID,
				r.runID,
				outcome.Status,
				output,
				errorCode,
				errorMessage,
			)

			if err := expectOne(
				tag,
				err,
				"finish workflow run",
			); err != nil {
				return err
			}

			eventType = "run.succeeded"
			message = "Workflow execution completed successfully."

			if failed {
				eventType = "run.failed"
				message = "Workflow execution failed."
			}

			return appendEvent(
				ctx,
				tx,
				r.projectID,
				r.runID,
				eventType,
				nil,
				message,
			)
		},
	)
}

// All execution transitions acquire the parent lock first.
func (r *Recorder) lockRunningRun(
	ctx context.Context,
	tx pgx.Tx,
) error {
	var status string

	err := tx.QueryRow(ctx, `
		SELECT status
		FROM steppilot.runs
		WHERE project_id = $1
		  AND id = $2
		FOR UPDATE
	`, r.projectID, r.runID).Scan(&status)

	if errors.Is(err, pgx.ErrNoRows) {
		return ErrInvalidTransition
	}

	if err != nil {
		return postgres.DBError(
			"lock running workflow",
			err,
		)
	}

	if status != StatusRunning {
		return ErrInvalidTransition
	}

	return nil
}

func (r *Recorder) firstUnfinishedStep(
	ctx context.Context,
	tx pgx.Tx,
) (stepState, error) {
	var step stepState

	err := tx.QueryRow(ctx, `
		SELECT
		    id::text,
		    step_key,
		    status,
		    position
		FROM steppilot.step_runs
		WHERE run_id = $1
		  AND status <> 'succeeded'
		ORDER BY position
		LIMIT 1
		FOR UPDATE
	`, r.runID).Scan(
		&step.ID,
		&step.Key,
		&step.Status,
		&step.Position,
	)

	if errors.Is(err, pgx.ErrNoRows) {
		return stepState{}, ErrInvalidTransition
	}

	if err != nil {
		return stepState{}, postgres.DBError(
			"find next logical step",
			err,
		)
	}

	return step, nil
}

func (r *Recorder) remainingSteps(
	ctx context.Context,
	tx pgx.Tx,
	position int16,
) ([]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT step_key, status
		FROM steppilot.step_runs
		WHERE run_id = $1
		  AND position > $2
		ORDER BY position
		FOR UPDATE
	`, r.runID, position)

	if err != nil {
		return nil, postgres.DBError(
			"load remaining steps",
			err,
		)
	}
	defer rows.Close()

	var keys []string

	for rows.Next() {
		var key string
		var status string

		if err := rows.Scan(&key, &status); err != nil {
			return nil, postgres.DBError(
				"read remaining step",
				err,
			)
		}

		if status != "waiting" {
			return nil, ErrInvalidTransition
		}

		keys = append(keys, key)
	}

	if err := rows.Err(); err != nil {
		return nil, postgres.DBError(
			"read remaining steps",
			err,
		)
	}

	return keys, nil
}

func validateOutcome(outcome engine.Outcome) error {
	switch outcome.Status {
	case engine.StatusSucceeded:
		if outcome.ErrorCode != "" ||
			outcome.ErrorMessage != "" {
			return ErrInvalidTransition
		}

		if err := workflow.ValidateValueObject(
			outcome.Output,
		); err != nil {
			return ErrInvalidTransition
		}

	case engine.StatusFailed:
		if outcome.Output != nil ||
			strings.TrimSpace(outcome.ErrorCode) == "" ||
			strings.TrimSpace(outcome.ErrorMessage) == "" {
			return ErrInvalidTransition
		}

	default:
		return ErrInvalidTransition
	}

	return nil
}

// Guard every write that is expected to affect exactly one row.
func expectOne(
	tag pgconn.CommandTag,
	err error,
	operation string,
) error {
	if err != nil {
		return postgres.DBError(operation, err)
	}

	if tag.RowsAffected() != 1 {
		return ErrInvalidTransition
	}

	return nil
}
