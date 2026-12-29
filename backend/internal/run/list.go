package run

import (
	"context"
	"time"

	"github.com/sujalkyal/step-pilot/backend/internal/page"
	"github.com/sujalkyal/step-pilot/backend/internal/postgres"
)

func (s *Store) List(
	ctx context.Context,
	actor Actor,
	filter ListFilter,
	options page.Options,
) ([]Summary, *page.Cursor, error) {
	if !actor.Valid() {
		return nil, nil, ErrInvalidActor
	}

	if options.Limit < 1 ||
		options.Limit > page.MaxLimit {
		return nil, nil, ErrInvalidInput
	}

	if filter.Status != "" &&
		!ValidStatus(filter.Status) {
		return nil, nil, ErrInvalidInput
	}

	if filter.WorkflowID != "" &&
		!page.ValidUUID(filter.WorkflowID) {
		return nil, nil, ErrInvalidInput
	}

	var beforeTime any
	var beforeID any

	if options.Cursor != nil {
		beforeTime = options.Cursor.At
		beforeID = options.Cursor.ID
	}

	ctx, cancel := context.WithTimeout(
		ctx,
		5*time.Second,
	)
	defer cancel()

	rows, err := s.pool.Query(ctx, `
		SELECT
		    r.id::text,
		    v.workflow_id::text,
		    v.definition ->> 'name',
		    r.version_id::text,
		    v.version_no,
		    r.scenario,
		    r.status,
		    r.accepted_at,
		    r.started_at,
		    r.finished_at
		FROM steppilot.runs AS r
		JOIN steppilot.workflow_versions AS v
		  ON v.project_id = r.project_id
		 AND v.id = r.version_id
		WHERE r.project_id = $1
		  AND r.actor_kind = $2
		  AND r.visitor_session_id IS NOT DISTINCT FROM
		      NULLIF($3::text, '')::uuid
		  AND (
		      $4::text = ''
		      OR v.workflow_id = NULLIF($4::text, '')::uuid
		  )
		  AND (
		      $5::text = ''
		      OR r.status = $5
		  )
		  AND (
		      $6::timestamptz IS NULL
		      OR (r.accepted_at, r.id) <
		         ($6::timestamptz, $7::uuid)
		  )
		ORDER BY r.accepted_at DESC, r.id DESC
		LIMIT $8
	`,
		actor.ProjectID,
		actor.Kind,
		actor.VisitorSessionID,
		filter.WorkflowID,
		filter.Status,
		beforeTime,
		beforeID,
		options.Limit+1,
	)

	if err != nil {
		return nil, nil, postgres.DBError(
			"list execution history",
			err,
		)
	}
	defer rows.Close()

	items := make([]Summary, 0)

	for rows.Next() {
		var item Summary

		err := rows.Scan(
			&item.ID,
			&item.WorkflowID,
			&item.WorkflowName,
			&item.VersionID,
			&item.VersionNo,
			&item.Scenario,
			&item.Status,
			&item.AcceptedAt,
			&item.StartedAt,
			&item.FinishedAt,
		)

		if err != nil {
			return nil, nil, postgres.DBError(
				"read execution summary",
				err,
			)
		}

		items = append(items, item)
	}

	if err := rows.Err(); err != nil {
		return nil, nil, postgres.DBError(
			"read execution history",
			err,
		)
	}

	var next *page.Cursor

	if len(items) > options.Limit {
		items = items[:options.Limit]

		last := items[len(items)-1]

		next = &page.Cursor{
			At: last.AcceptedAt,
			ID: last.ID,
		}
	}

	return items, next, nil
}
