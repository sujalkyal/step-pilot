package run

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/sujalkyal/step-pilot/backend/internal/postgres"
	"github.com/sujalkyal/step-pilot/backend/internal/workflow"
)

// Claim selects the oldest queued run and marks it running.
//
// A nil claim and nil error means the queue is empty.
//
// Phase 1 assumes exactly one worker in one application
// process. This is not a distributed leasing mechanism.
func (s *Store) Claim(
	ctx context.Context,
) (*Claimed, error) {
	var claimed *Claimed

	err := postgres.WriteTx(
		ctx,
		s.pool,
		func(ctx context.Context, tx pgx.Tx) error {
			var item Claimed
			var inputJSON []byte
			var definitionJSON []byte

			err := tx.QueryRow(ctx, `
				SELECT
					r.id::text,
					r.project_id::text,
					r.version_id::text,
					r.scenario,
					r.input,
					v.definition
				FROM steppilot.runs AS r
				JOIN steppilot.workflow_versions AS v
				  ON v.id = r.version_id
				 AND v.project_id = r.project_id
				WHERE r.status = 'queued'
				ORDER BY r.accepted_at, r.id
				LIMIT 1
				FOR UPDATE OF r
			`).Scan(
				&item.ID,
				&item.ProjectID,
				&item.VersionID,
				&item.Scenario,
				&inputJSON,
				&definitionJSON,
			)

			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}

			if err != nil {
				return postgres.DBError(
					"select queued run",
					err,
				)
			}

			item.Definition, err = s.decodeDefinition(
				definitionJSON,
			)
			if err != nil {
				return err
			}

			if err := json.Unmarshal(
				inputJSON,
				&item.Input,
			); err != nil {
				return ErrUnavailable
			}

			if err := workflow.ValidateInput(
				item.Definition,
				item.Input,
			); err != nil {
				return ErrUnavailable
			}

			err = tx.QueryRow(ctx, `
				UPDATE steppilot.runs
				SET status = 'running',
				    started_at = statement_timestamp()
				WHERE project_id = $1
				  AND id = $2
				  AND status = 'queued'
				RETURNING started_at
			`,
				item.ProjectID,
				item.ID,
			).Scan(&item.StartedAt)

			if err != nil {
				return postgres.DBError(
					"claim queued run",
					err,
				)
			}

			if err := appendEvent(
				ctx,
				tx,
				item.ProjectID,
				item.ID,
				"run.started",
				nil,
				"Workflow execution started.",
			); err != nil {
				return err
			}

			claimed = &item

			return nil
		},
	)

	if err != nil {
		return nil, err
	}

	return claimed, nil
}
