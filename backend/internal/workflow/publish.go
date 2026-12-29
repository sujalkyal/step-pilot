package workflow

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/sujalkyal/step-pilot/backend/internal/identity"
	"github.com/sujalkyal/step-pilot/backend/internal/postgres"
)

func (s *Store) Publish(
	ctx context.Context,
	actor identity.Actor,
	workflowID string,
	expectedRevision int,
) (Version, error) {
	if err := identity.RequireOwner(actor); err != nil {
		return Version{}, err
	}

	if expectedRevision < 1 {
		return Version{}, ErrInvalidRevision
	}

	var result Version

	err := postgres.WriteTx(
		ctx,
		s.pool,
		func(ctx context.Context, tx pgx.Tx) error {
			var rawDraft json.RawMessage
			var revision int

			// Freeze the draft against concurrent edits and publishes.
			err := tx.QueryRow(ctx, `
				SELECT draft, draft_revision
				FROM steppilot.workflows
				WHERE project_id = $1
				  AND id = $2
				FOR UPDATE
			`, actor.ProjectID, workflowID).Scan(
				&rawDraft,
				&revision,
			)

			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}

			if err != nil {
				return postgres.DBError(
					"lock workflow draft", err,
				)
			}

			if revision != expectedRevision {
				return ErrConflict
			}

			definition, err := DecodeDraft(rawDraft)

			if err != nil {
				return ErrUnavailable
			}

			issues := Validate(
				definition,
				s.registry,
			)

			if len(issues) != 0 {
				return &PublicationError{
					Issues: issues,
				}
			}

			// Allocate a version number after acquiring the lock,
			// using a subsequent READ COMMITTED statement.
			var versionNo int

			err = tx.QueryRow(ctx, `
				SELECT COALESCE(max(version_no), 0) + 1
				FROM steppilot.workflow_versions
				WHERE project_id = $1
				  AND workflow_id = $2
			`, actor.ProjectID, workflowID).Scan(&versionNo)

			if err != nil {
				return postgres.DBError(
					"allocate workflow version", err,
				)
			}

			// Publishing the same source revision twice is a conflict.
			err = tx.QueryRow(ctx, `
				INSERT INTO steppilot.workflow_versions (
				    project_id,
				    workflow_id,
				    version_no,
				    source_revision,
				    definition
				)
				VALUES ($1, $2, $3, $4, $5::jsonb)
				ON CONFLICT (workflow_id, source_revision)
				DO NOTHING
				RETURNING
				    id::text,
				    workflow_id::text,
				    version_no,
				    source_revision,
				    published_at,
				    definition
			`,
				actor.ProjectID,
				workflowID,
				versionNo,
				revision,
				definition,
			).Scan(
				&result.ID,
				&result.WorkflowID,
				&result.VersionNo,
				&result.SourceRevision,
				&result.PublishedAt,
				&result.Definition,
			)

			if errors.Is(err, pgx.ErrNoRows) {
				return ErrConflict
			}

			if err != nil {
				return postgres.DBError(
					"publish workflow version", err,
				)
			}

			return nil
		},
	)

	if err != nil {
		return Version{}, err
	}

	return result, nil
}
