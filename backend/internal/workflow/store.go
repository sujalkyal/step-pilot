package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sujalkyal/step-pilot/backend/internal/action"
	"github.com/sujalkyal/step-pilot/backend/internal/identity"
	"github.com/sujalkyal/step-pilot/backend/internal/postgres"
)

var slugPattern = regexp.MustCompile(
	`^[a-z0-9]+(-[a-z0-9]+)*$`,
)

type Store struct {
	pool     *pgxpool.Pool
	registry *action.Registry
}

func NewStore(
	pool *pgxpool.Pool,
	registry *action.Registry,
) *Store {
	return &Store{
		pool:     pool,
		registry: registry,
	}
}

func (s *Store) Create(
	ctx context.Context,
	actor identity.Actor,
	slug string,
	rawDraft json.RawMessage,
) (Workflow, error) {
	if err := identity.RequireOwner(actor); err != nil {
		return Workflow{}, err
	}

	if len(slug) > 64 ||
		!slugPattern.MatchString(slug) {
		return Workflow{}, ErrInvalidSlug
	}

	draft, err := DecodeDraft(rawDraft)
	if err != nil {
		return Workflow{}, err
	}

	var result Workflow

	err = postgres.WriteTx(
		ctx,
		s.pool,
		func(ctx context.Context, tx pgx.Tx) error {
			var id string

			err := tx.QueryRow(ctx, `
				INSERT INTO steppilot.workflows (
				    project_id, slug, draft
				)
				VALUES ($1, $2, $3::jsonb)
				ON CONFLICT (project_id, slug)
				DO NOTHING
				RETURNING id::text
			`, actor.ProjectID, slug, draft).Scan(&id)

			if errors.Is(err, pgx.ErrNoRows) {
				return ErrConflict
			}

			if err != nil {
				return postgres.DBError(
					"create workflow", err,
				)
			}

			result, err = loadWorkflow(
				ctx, tx, actor.ProjectID, id,
			)

			return err
		},
	)

	if err != nil {
		return Workflow{}, err
	}

	return result, nil
}

func (s *Store) Get(
	ctx context.Context,
	actor identity.Actor,
	id string,
) (Workflow, error) {
	if err := identity.RequireOwner(actor); err != nil {
		return Workflow{}, err
	}

	var result Workflow

	err := postgres.ReadTx(
		ctx,
		s.pool,
		func(ctx context.Context, tx pgx.Tx) error {
			var err error

			result, err = loadWorkflow(
				ctx, tx, actor.ProjectID, id,
			)

			return err
		},
	)

	if err != nil {
		return Workflow{}, err
	}

	return result, nil
}

func loadWorkflow(
	ctx context.Context,
	tx pgx.Tx,
	projectID string,
	id string,
) (Workflow, error) {
	var result Workflow

	err := tx.QueryRow(ctx, `
		SELECT
		    w.id::text,
		    w.slug,
		    w.draft_revision,
		    w.draft,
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
		  AND w.id = $2
	`, projectID, id).Scan(
		&result.ID,
		&result.Slug,
		&result.DraftRevision,
		&result.Draft,
		&result.CreatedAt,
		&result.UpdatedAt,
		&result.LatestVersionNo,
	)

	if errors.Is(err, pgx.ErrNoRows) {
		return Workflow{}, ErrNotFound
	}

	if err != nil {
		return Workflow{}, postgres.DBError(
			"load workflow", err,
		)
	}

	return result, nil
}

func (s *Store) ReplaceDraft(
	ctx context.Context,
	actor identity.Actor,
	id string,
	expectedRevision int,
	rawDraft json.RawMessage,
) (Workflow, error) {
	if err := identity.RequireOwner(actor); err != nil {
		return Workflow{}, err
	}

	if expectedRevision < 1 {
		return Workflow{}, ErrInvalidRevision
	}

	draft, err := DecodeDraft(rawDraft)

	if err != nil {
		return Workflow{}, err
	}

	var result Workflow

	err = postgres.WriteTx(
		ctx,
		s.pool,
		func(ctx context.Context, tx pgx.Tx) error {
			var updatedID string

			err := tx.QueryRow(ctx, `
				UPDATE steppilot.workflows
				SET draft = $3::jsonb,
				    draft_revision = draft_revision + 1,
				    updated_at = statement_timestamp()
				WHERE project_id = $1
				  AND id = $2
				  AND draft_revision = $4
				RETURNING id::text
			`,
				actor.ProjectID,
				id,
				draft,
				expectedRevision,
			).Scan(&updatedID)

			if errors.Is(err, pgx.ErrNoRows) {
				var exists bool

				err := tx.QueryRow(ctx, `
					SELECT EXISTS (
					    SELECT 1
					    FROM steppilot.workflows
					    WHERE project_id = $1
					      AND id = $2
					)
				`, actor.ProjectID, id).Scan(&exists)

				if err != nil {
					return postgres.DBError(
						"check workflow existence", err,
					)
				}

				if !exists {
					return ErrNotFound
				}

				return ErrConflict
			}

			if err != nil {
				return postgres.DBError(
					"replace workflow draft", err,
				)
			}

			result, err = loadWorkflow(
				ctx,
				tx,
				actor.ProjectID,
				updatedID,
			)

			return err
		},
	)

	if err != nil {
		return Workflow{}, err
	}

	return result, nil
}

// CheckDraft validates a specific editable revision without modifying it.
func (s *Store) CheckDraft(
	ctx context.Context,
	actor identity.Actor,
	id string,
	expectedRevision int,
) ([]Issue, error) {
	if expectedRevision < 1 {
		return nil, ErrInvalidRevision
	}

	current, err := s.Get(ctx, actor, id)

	if err != nil {
		return nil, err
	}

	if current.DraftRevision != expectedRevision {
		return nil, ErrConflict
	}

	return Validate(current.Draft, s.registry), nil
}
