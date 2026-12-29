package workflow

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/sujalkyal/step-pilot/backend/internal/identity"
	"github.com/sujalkyal/step-pilot/backend/internal/page"
	"github.com/sujalkyal/step-pilot/backend/internal/postgres"
)

func cursorValues(options page.Options) (any, any) {
	if options.Cursor == nil {
		return nil, nil
	}

	return options.Cursor.At, options.Cursor.ID
}

func (s *Store) List(
	ctx context.Context,
	actor identity.Actor,
	options page.Options,
) ([]Summary, *page.Cursor, error) {
	if err := identity.RequireOwner(actor); err != nil {
		return nil, nil, err
	}

	if options.Limit < 1 || options.Limit > page.MaxLimit {
		return nil, nil, page.ErrInvalid
	}

	beforeTime, beforeID := cursorValues(options)

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	rows, err := s.pool.Query(ctx, `
		SELECT
		    w.id::text,
		    w.slug,
		    w.draft ->> 'name',
		    w.draft_revision,
		    w.created_at,
		    w.updated_at,
		    (
		        SELECT max(v.version_no)
		        FROM steppilot.workflow_versions AS v
		        WHERE v.project_id = w.project_id
		          AND v.workflow_id = w.id
		    )
		FROM steppilot.workflows AS w
		WHERE w.project_id = $1
		  AND (
		      $2::timestamptz IS NULL
		      OR (w.created_at, w.id) <
		         ($2::timestamptz, $3::uuid)
		  )
		ORDER BY w.created_at DESC, w.id DESC
		LIMIT $4
	`,
		actor.ProjectID,
		beforeTime,
		beforeID,
		options.Limit+1,
	)

	if err != nil {
		return nil, nil, postgres.DBError(
			"list workflows", err,
		)
	}
	defer rows.Close()

	items := make([]Summary, 0)

	for rows.Next() {
		var item Summary

		err := rows.Scan(
			&item.ID,
			&item.Slug,
			&item.Name,
			&item.DraftRevision,
			&item.CreatedAt,
			&item.UpdatedAt,
			&item.LatestVersionNo,
		)

		if err != nil {
			return nil, nil, postgres.DBError(
				"read workflow summary", err,
			)
		}

		items = append(items, item)
	}

	if err := rows.Err(); err != nil {
		return nil, nil, postgres.DBError(
			"read workflow list", err,
		)
	}

	var next *page.Cursor

	if len(items) > options.Limit {
		items = items[:options.Limit]
		last := items[len(items)-1]

		next = &page.Cursor{
			At: last.CreatedAt,
			ID: last.ID,
		}
	}

	return items, next, nil
}

func (s *Store) GetVersion(
	ctx context.Context,
	actor identity.Actor,
	workflowID string,
	versionID string,
) (Version, error) {
	if err := identity.RequireOwner(actor); err != nil {
		return Version{}, err
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var result Version

	err := s.pool.QueryRow(ctx, `
		SELECT
		    id::text,
		    workflow_id::text,
		    version_no,
		    source_revision,
		    published_at,
		    definition
		FROM steppilot.workflow_versions
		WHERE project_id = $1
		  AND workflow_id = $2
		  AND id = $3
	`,
		actor.ProjectID,
		workflowID,
		versionID,
	).Scan(
		&result.ID,
		&result.WorkflowID,
		&result.VersionNo,
		&result.SourceRevision,
		&result.PublishedAt,
		&result.Definition,
	)

	if errors.Is(err, pgx.ErrNoRows) {
		return Version{}, ErrNotFound
	}

	if err != nil {
		return Version{}, postgres.DBError(
			"load workflow version", err,
		)
	}

	return result, nil
}

func (s *Store) ListVersions(
	ctx context.Context,
	actor identity.Actor,
	workflowID string,
	options page.Options,
) ([]VersionSummary, *page.Cursor, error) {
	if err := identity.RequireOwner(actor); err != nil {
		return nil, nil, err
	}

	if options.Limit < 1 || options.Limit > page.MaxLimit {
		return nil, nil, page.ErrInvalid
	}

	beforeTime, beforeID := cursorValues(options)

	items := make([]VersionSummary, 0)

	err := postgres.ReadTx(
		ctx,
		s.pool,
		func(ctx context.Context, tx pgx.Tx) error {
			// Distinguish a missing workflow from an accessible
			// workflow with no published versions.
			var exists bool

			err := tx.QueryRow(ctx, `
				SELECT EXISTS (
				    SELECT 1
				    FROM steppilot.workflows
				    WHERE project_id = $1
				      AND id = $2
				)
			`, actor.ProjectID, workflowID).Scan(&exists)

			if err != nil {
				return postgres.DBError(
					"check workflow existence", err,
				)
			}

			if !exists {
				return ErrNotFound
			}

			rows, err := tx.Query(ctx, `
				SELECT
				    id::text,
				    workflow_id::text,
				    version_no,
				    source_revision,
				    published_at
				FROM steppilot.workflow_versions
				WHERE project_id = $1
				  AND workflow_id = $2
				  AND (
				      $3::timestamptz IS NULL
				      OR (published_at, id) <
				         ($3::timestamptz, $4::uuid)
				  )
				ORDER BY published_at DESC, id DESC
				LIMIT $5
			`,
				actor.ProjectID,
				workflowID,
				beforeTime,
				beforeID,
				options.Limit+1,
			)

			if err != nil {
				return postgres.DBError(
					"list workflow versions", err,
				)
			}
			defer rows.Close()

			for rows.Next() {
				var item VersionSummary

				err := rows.Scan(
					&item.ID,
					&item.WorkflowID,
					&item.VersionNo,
					&item.SourceRevision,
					&item.PublishedAt,
				)

				if err != nil {
					return postgres.DBError(
						"read workflow version summary", err,
					)
				}

				items = append(items, item)
			}

			if err := rows.Err(); err != nil {
				return postgres.DBError(
					"read workflow versions", err,
				)
			}

			return nil
		},
	)

	if err != nil {
		return nil, nil, err
	}

	var next *page.Cursor

	if len(items) > options.Limit {
		items = items[:options.Limit]
		last := items[len(items)-1]

		next = &page.Cursor{
			At: last.PublishedAt,
			ID: last.ID,
		}
	}

	return items, next, nil
}
