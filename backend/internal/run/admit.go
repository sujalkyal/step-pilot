package run

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/sujalkyal/step-pilot/backend/internal/action"
	"github.com/sujalkyal/step-pilot/backend/internal/postgres"
	"github.com/sujalkyal/step-pilot/backend/internal/workflow"
)

// AdmitDemo starts the project's pinned demonstration.
// The caller cannot choose its version or input.
func (s *Store) AdmitDemo(
	ctx context.Context,
	actor Actor,
	scenario string,
) (Receipt, error) {
	if scenario != action.ScenarioNormal &&
		scenario != action.ScenarioFailProvision {
		return Receipt{}, ErrInvalidInput
	}

	return s.admit(
		ctx,
		actor,
		nil,
		"",
		demoInput(),
		scenario,
	)
}

// AdmitPrivate starts a specific published workflow version.
// Only an already authenticated owner may use this operation.
func (s *Store) AdmitPrivate(
	ctx context.Context,
	actor Actor,
	workflowID string,
	versionID string,
	input map[string]string,
) (Receipt, error) {
	if !actor.valid() {
		return Receipt{}, ErrInvalidActor
	}

	if actor.Kind != ActorOwner {
		return Receipt{}, ErrForbidden
	}

	if workflowID == "" || versionID == "" {
		return Receipt{}, ErrInvalidInput
	}

	return s.admit(
		ctx,
		actor,
		&workflowID,
		versionID,
		input,
		action.ScenarioNormal,
	)
}

// admit is shared by demonstration and private workflow starts.
func (s *Store) admit(
	ctx context.Context,
	actor Actor,
	workflowID *string,
	versionID string,
	input map[string]string,
	scenario string,
) (Receipt, error) {
	if !actor.valid() {
		return Receipt{}, ErrInvalidActor
	}

	var receipt Receipt

	err := postgres.WriteTx(
		ctx,
		s.pool,
		func(ctx context.Context, tx pgx.Tx) error {
			// Serialize admission decisions through the
			// singleton project row.
			var demoVersionID *string

			err := tx.QueryRow(ctx, `
				SELECT demo_version_id::text
				FROM steppilot.projects
				WHERE id = $1
				FOR UPDATE
			`, actor.ProjectID).Scan(&demoVersionID)

			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}

			if err != nil {
				return postgres.DBError(
					"lock project",
					err,
				)
			}

			if actor.Kind == ActorVisitor {
				if err := checkVisitor(
					ctx,
					tx,
					actor,
				); err != nil {
					return err
				}
			}

			// A nil workflowID means this is a demo start.
			if workflowID == nil {
				if demoVersionID == nil {
					return ErrUnavailable
				}

				versionID = *demoVersionID
			}

			var definitionJSON []byte

			err = tx.QueryRow(ctx, `
				SELECT definition
				FROM steppilot.workflow_versions
				WHERE project_id = $1
				  AND id = $2
				  AND (
				      $3::uuid IS NULL
				      OR workflow_id = $3::uuid
				  )
			`,
				actor.ProjectID,
				versionID,
				workflowID,
			).Scan(&definitionJSON)

			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}

			if err != nil {
				return postgres.DBError(
					"load published definition",
					err,
				)
			}

			definition, err := s.decodeDefinition(
				definitionJSON,
			)
			if err != nil {
				return err
			}

			if err := workflow.ValidateInput(
				definition,
				input,
			); err != nil {
				return ErrInvalidInput
			}

			// These checks occur after acquiring the lock,
			// so competing admission requests cannot both
			// accept the last available queue slot.
			if err := checkLimits(
				ctx,
				tx,
				actor,
			); err != nil {
				return err
			}

			err = tx.QueryRow(ctx, `
				INSERT INTO steppilot.runs (
					project_id,
					version_id,
					actor_kind,
					visitor_session_id,
					scenario,
					input
				)
				VALUES (
					$1, $2, $3,
					NULLIF($4::text, '')::uuid,
					$5, $6::jsonb
				)
				RETURNING
					id::text,
					version_id::text,
					status,
					accepted_at
			`,
				actor.ProjectID,
				versionID,
				actor.Kind,
				actor.VisitorSessionID,
				scenario,
				input,
			).Scan(
				&receipt.ID,
				&receipt.VersionID,
				&receipt.Status,
				&receipt.AcceptedAt,
			)

			if err != nil {
				return postgres.DBError(
					"insert queued run",
					err,
				)
			}

			// Pre-create every logical step so that the
			// complete execution shape is inspectable.
			for index, step := range definition.Steps {
				tag, err := tx.Exec(ctx, `
					INSERT INTO steppilot.step_runs (
						run_id,
						step_key,
						position,
						label
					)
					VALUES ($1, $2, $3, $4)
				`,
					receipt.ID,
					step.Key,
					index+1,
					step.Label,
				)

				if err := expectOne(
					tag,
					err,
					"insert waiting step",
				); err != nil {
					return err
				}
			}

			return appendEvent(
				ctx,
				tx,
				actor.ProjectID,
				receipt.ID,
				"run.queued",
				nil,
				"Workflow execution accepted.",
			)
		},
	)

	if err != nil {
		// Never return a successful receipt if admission
		// failed or the commit could not be confirmed.
		return Receipt{}, err
	}

	return receipt, nil
}

func checkVisitor(
	ctx context.Context,
	tx pgx.Tx,
	actor Actor,
) error {
	var sessionID string

	err := tx.QueryRow(ctx, `
		SELECT id::text
		FROM steppilot.sessions
		WHERE id = $1
		  AND project_id = $2
		  AND kind = 'visitor'
		  AND revoked_at IS NULL
		  AND expires_at > statement_timestamp()
		FOR SHARE
	`,
		actor.VisitorSessionID,
		actor.ProjectID,
	).Scan(&sessionID)

	if errors.Is(err, pgx.ErrNoRows) {
		return ErrInvalidActor
	}

	if err != nil {
		return postgres.DBError(
			"verify visitor session",
			err,
		)
	}

	return nil
}

func checkLimits(
	ctx context.Context,
	tx pgx.Tx,
	actor Actor,
) error {
	if actor.Kind == ActorVisitor {
		var recentRuns int

		err := tx.QueryRow(ctx, `
			SELECT count(*)
			FROM steppilot.runs
			WHERE project_id = $1
			  AND visitor_session_id = $2
			  AND accepted_at >
			      statement_timestamp() - INTERVAL '1 minute'
		`,
			actor.ProjectID,
			actor.VisitorSessionID,
		).Scan(&recentRuns)

		if err != nil {
			return postgres.DBError(
				"check visitor admission limit",
				err,
			)
		}

		if recentRuns >= MaxVisitorRunStarts {
			return ErrVisitorLimit
		}
	}

	var queuedRuns int

	err := tx.QueryRow(ctx, `
		SELECT count(*)
		FROM steppilot.runs
		WHERE status = 'queued'
	`).Scan(&queuedRuns)

	if err != nil {
		return postgres.DBError(
			"check queue capacity",
			err,
		)
	}

	if queuedRuns >= MaxQueuedRuns {
		return ErrQueueFull
	}

	return nil
}

func demoInput() map[string]string {
	return map[string]string{
		"email": "demo@example.invalid",
		"plan":  "Starter",
	}
}
