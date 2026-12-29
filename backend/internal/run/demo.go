package run

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/sujalkyal/step-pilot/backend/internal/action"
	"github.com/sujalkyal/step-pilot/backend/internal/postgres"
)

func (s *Store) GetDemo(
	ctx context.Context,
	actor Actor,
) (Demo, error) {
	if !actor.Valid() {
		return Demo{}, ErrInvalidActor
	}

	ctx, cancel := context.WithTimeout(
		ctx,
		5*time.Second,
	)
	defer cancel()

	var demo Demo
	var definitionJSON []byte

	err := s.pool.QueryRow(ctx, `
		SELECT
		    v.workflow_id::text,
		    v.id::text,
		    v.version_no,
		    v.definition
		FROM steppilot.projects AS p
		JOIN steppilot.workflow_versions AS v
		  ON v.project_id = p.id
		 AND v.id = p.demo_version_id
		WHERE p.id = $1
	`, actor.ProjectID).Scan(
		&demo.WorkflowID,
		&demo.VersionID,
		&demo.VersionNo,
		&definitionJSON,
	)

	if errors.Is(err, pgx.ErrNoRows) {
		return Demo{}, ErrUnavailable
	}

	if err != nil {
		return Demo{}, postgres.DBError(
			"load pinned demonstration",
			err,
		)
	}

	demo.Definition, err = s.decodeDefinition(
		definitionJSON,
	)
	if err != nil {
		return Demo{}, err
	}

	demo.Input = demoInput()

	demo.Scenarios = []string{
		action.ScenarioNormal,
		action.ScenarioFailProvision,
	}

	return demo, nil
}
