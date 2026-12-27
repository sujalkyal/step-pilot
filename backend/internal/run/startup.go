package run

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/sujalkyal/step-pilot/backend/internal/postgres"
	"github.com/sujalkyal/step-pilot/backend/internal/workflow"
)

const interruptionCode = "process_interrupted"

const interruptionMessage = "The application stopped before execution completed."

// CheckDemoPin verifies that the project has an executable
// pinned demonstration.
func (s *Store) CheckDemoPin(
	ctx context.Context,
) (bool, error) {
	var versionID *string
	var definitionJSON []byte

	err := s.pool.QueryRow(ctx, `
		SELECT
		    p.demo_version_id::text,
		    v.definition
		FROM steppilot.projects AS p
		LEFT JOIN steppilot.workflow_versions AS v
		  ON v.id = p.demo_version_id
		 AND v.project_id = p.id
	`).Scan(
		&versionID,
		&definitionJSON,
	)

	if errors.Is(err, pgx.ErrNoRows) {
		// The database has not been initialized yet.
		return false, nil
	}

	if err != nil {
		return false, postgres.DBError(
			"verify demonstration pin",
			err,
		)
	}

	if versionID == nil {
		return false, nil
	}

	definition, err := s.decodeDefinition(
		definitionJSON,
	)
	if err != nil {
		return false, err
	}

	if err := workflow.ValidateInput(
		definition,
		demoInput(),
	); err != nil {
		return false, ErrUnavailable
	}

	return true, nil
}

// Reconcile closes unfinished executions from an earlier process.
//
// It must run before the worker starts and before new admissions
// are enabled. Phase 1 does not replay interrupted work.
func (s *Store) Reconcile(
	ctx context.Context,
) (int, error) {
	total := 0

	for {
		changed, err := s.reconcileOne(ctx)

		if err != nil {
			return total, err
		}

		if !changed {
			return total, nil
		}

		total++
	}
}

func (s *Store) reconcileOne(
	ctx context.Context,
) (bool, error) {
	changed := false

	err := postgres.WriteTx(
		ctx,
		s.pool,
		func(ctx context.Context, tx pgx.Tx) error {
			var runID string
			var projectID string
			var status string

			err := tx.QueryRow(ctx, `
				SELECT
				    id::text,
				    project_id::text,
				    status
				FROM steppilot.runs
				WHERE status IN ('queued', 'running')
				ORDER BY accepted_at, id
				LIMIT 1
				FOR UPDATE
			`).Scan(
				&runID,
				&projectID,
				&status,
			)

			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}

			if err != nil {
				return postgres.DBError(
					"find unfinished execution",
					err,
				)
			}

			steps, err := loadUnfinishedSteps(
				ctx,
				tx,
				runID,
			)
			if err != nil {
				return err
			}

			if err := validateInterruptedState(
				status,
				steps,
			); err != nil {
				return err
			}

			for _, step := range steps {
				switch step.Status {
				case "succeeded":
					// Preserve committed successful evidence.
					continue

				case "running":
					if err := interruptStep(
						ctx,
						tx,
						projectID,
						runID,
						step,
					); err != nil {
						return err
					}

				case "waiting":
					tag, err := tx.Exec(ctx, `
						UPDATE steppilot.step_runs
						SET status = 'not_run',
						    finished_at = statement_timestamp()
						WHERE id = $1
						  AND status = 'waiting'
					`, step.ID)

					if err := expectOne(
						tag,
						err,
						"close interrupted waiting step",
					); err != nil {
						return err
					}

					if err := appendEvent(
						ctx,
						tx,
						projectID,
						runID,
						"step.not_run",
						&step.Key,
						"Step did not execute before interruption.",
					); err != nil {
						return err
					}
				}
			}

			tag, err := tx.Exec(ctx, `
				UPDATE steppilot.runs
				SET status = 'interrupted',
				    error_code = $3,
				    error_message = $4,
				    finished_at = statement_timestamp()
				WHERE project_id = $1
				  AND id = $2
				  AND status IN ('queued', 'running')
			`,
				projectID,
				runID,
				interruptionCode,
				interruptionMessage,
			)

			if err := expectOne(
				tag,
				err,
				"interrupt unfinished run",
			); err != nil {
				return err
			}

			if err := appendEvent(
				ctx,
				tx,
				projectID,
				runID,
				"run.interrupted",
				nil,
				"Unfinished execution closed during startup.",
			); err != nil {
				return err
			}

			changed = true

			return nil
		},
	)

	if err != nil {
		return false, err
	}

	return changed, nil
}

type recoveryStep struct {
	ID               string
	Key              string
	Status           string
	Attempts         int
	MatchingAttempts int
}

func loadUnfinishedSteps(
	ctx context.Context,
	tx pgx.Tx,
	runID string,
) ([]recoveryStep, error) {
	rows, err := tx.Query(ctx, `
		SELECT
		    s.id::text,
		    s.step_key,
		    s.status,
		    (
		        SELECT count(*)
		        FROM steppilot.step_attempts AS a
		        WHERE a.step_run_id = s.id
		    ),
		    (
		        SELECT count(*)
		        FROM steppilot.step_attempts AS a
		        WHERE a.step_run_id = s.id
		          AND a.attempt_no = 1
		          AND a.status = s.status
		    )
		FROM steppilot.step_runs AS s
		WHERE s.run_id = $1
		ORDER BY s.position
		FOR UPDATE OF s
	`, runID)

	if err != nil {
		return nil, postgres.DBError(
			"load unfinished execution steps",
			err,
		)
	}
	defer rows.Close()

	var steps []recoveryStep

	for rows.Next() {
		var step recoveryStep

		err := rows.Scan(
			&step.ID,
			&step.Key,
			&step.Status,
			&step.Attempts,
			&step.MatchingAttempts,
		)

		if err != nil {
			return nil, postgres.DBError(
				"read unfinished execution step",
				err,
			)
		}

		steps = append(steps, step)
	}

	if err := rows.Err(); err != nil {
		return nil, postgres.DBError(
			"read unfinished execution steps",
			err,
		)
	}

	return steps, nil
}

// Reject inconsistent persisted state rather than guessing how to repair it.
func validateInterruptedState(
	runStatus string,
	steps []recoveryStep,
) error {
	if len(steps) == 0 || len(steps) > 8 {
		return ErrInvalidTransition
	}

	if runStatus != StatusQueued &&
		runStatus != StatusRunning {
		return ErrInvalidTransition
	}

	seenUnfinished := false
	seenWaiting := false
	seenRunning := false

	for _, step := range steps {
		if runStatus == StatusQueued &&
			step.Status != "waiting" {
			return ErrInvalidTransition
		}

		switch step.Status {
		case "succeeded":
			if seenUnfinished ||
				step.Attempts != 1 ||
				step.MatchingAttempts != 1 {
				return ErrInvalidTransition
			}

		case "running":
			if seenRunning ||
				seenWaiting ||
				step.Attempts != 1 ||
				step.MatchingAttempts != 1 {
				return ErrInvalidTransition
			}

			seenRunning = true
			seenUnfinished = true

		case "waiting":
			if step.Attempts != 0 {
				return ErrInvalidTransition
			}

			seenWaiting = true
			seenUnfinished = true

		default:
			return ErrInvalidTransition
		}
	}

	// All-successful steps should already have a succeeded parent.
	if !seenUnfinished {
		return ErrInvalidTransition
	}

	return nil
}

func interruptStep(
	ctx context.Context,
	tx pgx.Tx,
	projectID string,
	runID string,
	step recoveryStep,
) error {
	tag, err := tx.Exec(ctx, `
		UPDATE steppilot.step_attempts
		SET status = 'interrupted',
		    error_code = $2,
		    error_message = $3,
		    finished_at = statement_timestamp()
		WHERE step_run_id = $1
		  AND attempt_no = 1
		  AND status = 'running'
	`,
		step.ID,
		interruptionCode,
		interruptionMessage,
	)

	if err := expectOne(
		tag,
		err,
		"interrupt active attempt",
	); err != nil {
		return err
	}

	tag, err = tx.Exec(ctx, `
		UPDATE steppilot.step_runs
		SET status = 'interrupted',
		    error_code = $2,
		    error_message = $3,
		    finished_at = statement_timestamp()
		WHERE id = $1
		  AND status = 'running'
	`,
		step.ID,
		interruptionCode,
		interruptionMessage,
	)

	if err := expectOne(
		tag,
		err,
		"interrupt active step",
	); err != nil {
		return err
	}

	return appendEvent(
		ctx,
		tx,
		projectID,
		runID,
		"step.interrupted",
		&step.Key,
		"Step outcome was not confirmed before interruption.",
	)
}
