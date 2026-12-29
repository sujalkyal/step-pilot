package run

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/sujalkyal/step-pilot/backend/internal/postgres"
)

// GetDetail retrieves one consistent, authorized execution snapshot.
func (s *Store) GetDetail(
	ctx context.Context,
	actor Actor,
	runID string,
) (Detail, error) {
	if !actor.Valid() {
		return Detail{}, ErrInvalidActor
	}

	if runID == "" {
		return Detail{}, ErrNotFound
	}

	var detail Detail

	err := postgres.ReadTx(
		ctx,
		s.pool,
		func(ctx context.Context, tx pgx.Tx) error {
			var definitionJSON []byte

			// Authorization must happen before querying children.
			err := tx.QueryRow(ctx, `
				SELECT
				    r.id::text,
				    v.workflow_id::text,
				    r.version_id::text,
				    v.version_no,
				    r.scenario,
				    r.status,
				    r.accepted_at,
				    r.started_at,
				    r.finished_at,
				    v.definition,
				    r.input,
				    r.output,
				    r.error_code,
				    r.error_message
				FROM steppilot.runs AS r
				JOIN steppilot.workflow_versions AS v
				  ON v.id = r.version_id
				 AND v.project_id = r.project_id
				WHERE r.id = $1
				  AND r.project_id = $2
				  AND r.actor_kind = $3
				  AND r.visitor_session_id IS NOT DISTINCT FROM
				      NULLIF($4::text, '')::uuid
			`,
				runID,
				actor.ProjectID,
				actor.Kind,
				actor.VisitorSessionID,
			).Scan(
				&detail.ID,
				&detail.WorkflowID,
				&detail.VersionID,
				&detail.VersionNo,
				&detail.Scenario,
				&detail.Status,
				&detail.AcceptedAt,
				&detail.StartedAt,
				&detail.FinishedAt,
				&definitionJSON,
				&detail.Input,
				&detail.Output,
				&detail.ErrorCode,
				&detail.ErrorMessage,
			)

			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}

			if err != nil {
				return postgres.DBError(
					"load authorized workflow run",
					err,
				)
			}

			// Reading history does not execute or revalidate
			// the historical definition against today's registry.
			if err := json.Unmarshal(
				definitionJSON,
				&detail.Definition,
			); err != nil {
				return ErrUnavailable
			}

			detail.WorkflowName = detail.Definition.Name

			detail.Steps, err = readSteps(
				ctx,
				tx,
				detail.ID,
			)
			if err != nil {
				return err
			}

			if err := readAttempts(
				ctx,
				tx,
				detail.ID,
				detail.Steps,
			); err != nil {
				return err
			}

			detail.Events, err = readEvents(
				ctx,
				tx,
				detail.ID,
			)
			if err != nil {
				return err
			}

			return nil
		},
	)

	if err != nil {
		return Detail{}, err
	}

	return detail, nil
}

func readSteps(
	ctx context.Context,
	tx pgx.Tx,
	runID string,
) ([]StepDetail, error) {
	rows, err := tx.Query(ctx, `
		SELECT
		    step_key,
		    position,
		    label,
		    status,
		    resolved_input,
		    output,
		    error_code,
		    error_message,
		    started_at,
		    finished_at
		FROM steppilot.step_runs
		WHERE run_id = $1
		ORDER BY position
	`, runID)

	if err != nil {
		return nil, postgres.DBError(
			"load logical steps",
			err,
		)
	}
	defer rows.Close()

	steps := make([]StepDetail, 0)

	for rows.Next() {
		var step StepDetail

		err := rows.Scan(
			&step.StepKey,
			&step.Position,
			&step.Label,
			&step.Status,
			&step.ResolvedInput,
			&step.Output,
			&step.ErrorCode,
			&step.ErrorMessage,
			&step.StartedAt,
			&step.FinishedAt,
		)

		if err != nil {
			return nil, postgres.DBError(
				"read logical step",
				err,
			)
		}

		step.Attempts = make([]AttemptDetail, 0)

		steps = append(steps, step)
	}

	if err := rows.Err(); err != nil {
		return nil, postgres.DBError(
			"read logical steps",
			err,
		)
	}

	return steps, nil
}

func readAttempts(
	ctx context.Context,
	tx pgx.Tx,
	runID string,
	steps []StepDetail,
) error {
	// Map step keys to their corresponding positions
	// in the already loaded result slice.
	indexByKey := make(map[string]int, len(steps))

	for index, step := range steps {
		indexByKey[step.StepKey] = index
	}

	rows, err := tx.Query(ctx, `
		SELECT
		    s.step_key,
		    a.attempt_no,
		    a.status,
		    a.error_code,
		    a.error_message,
		    a.started_at,
		    a.finished_at
		FROM steppilot.step_attempts AS a
		JOIN steppilot.step_runs AS s
		  ON s.id = a.step_run_id
		WHERE s.run_id = $1
		ORDER BY s.position, a.attempt_no
	`, runID)

	if err != nil {
		return postgres.DBError(
			"load step attempts",
			err,
		)
	}
	defer rows.Close()

	for rows.Next() {
		var stepKey string
		var attempt AttemptDetail

		err := rows.Scan(
			&stepKey,
			&attempt.AttemptNo,
			&attempt.Status,
			&attempt.ErrorCode,
			&attempt.ErrorMessage,
			&attempt.StartedAt,
			&attempt.FinishedAt,
		)

		if err != nil {
			return postgres.DBError(
				"read step attempt",
				err,
			)
		}

		index, exists := indexByKey[stepKey]

		if !exists {
			return ErrUnavailable
		}

		steps[index].Attempts = append(
			steps[index].Attempts,
			attempt,
		)
	}

	if err := rows.Err(); err != nil {
		return postgres.DBError(
			"read step attempts",
			err,
		)
	}

	return nil
}

func readEvents(
	ctx context.Context,
	tx pgx.Tx,
	runID string,
) ([]EventDetail, error) {
	rows, err := tx.Query(ctx, `
		SELECT
		    seq,
		    event_type,
		    step_key,
		    COALESCE(
		        message,
		        'Execution state changed.'
		    ),
		    occurred_at
		FROM steppilot.run_events
		WHERE run_id = $1
		ORDER BY seq
	`, runID)

	if err != nil {
		return nil, postgres.DBError(
			"load execution events",
			err,
		)
	}
	defer rows.Close()

	events := make([]EventDetail, 0)

	for rows.Next() {
		var event EventDetail

		err := rows.Scan(
			&event.Seq,
			&event.EventType,
			&event.StepKey,
			&event.Message,
			&event.OccurredAt,
		)

		if err != nil {
			return nil, postgres.DBError(
				"read execution event",
				err,
			)
		}

		events = append(events, event)
	}

	if err := rows.Err(); err != nil {
		return nil, postgres.DBError(
			"read execution events",
			err,
		)
	}

	return events, nil
}
