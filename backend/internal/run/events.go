package run

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/sujalkyal/step-pilot/backend/internal/postgres"
)

// appendEvent allocates and inserts the next event for a run.
//
// The event and its corresponding state transition must
// always be recorded in the same transaction.
func appendEvent(
	ctx context.Context,
	tx pgx.Tx,
	projectID string,
	runID string,
	eventType string,
	stepKey *string,
	message string,
) error {
	var sequence int64

	err := tx.QueryRow(ctx, `
		UPDATE steppilot.runs
		SET next_event_seq = next_event_seq + 1
		WHERE project_id = $1
		  AND id = $2
		RETURNING next_event_seq - 1
	`, projectID, runID).Scan(&sequence)

	if err != nil {
		return postgres.DBError(
			"allocate run event sequence",
			err,
		)
	}

	tag, err := tx.Exec(ctx, `
		INSERT INTO steppilot.run_events (
			run_id,
			seq,
			event_type,
			step_key,
			message
		)
		VALUES ($1, $2, $3, $4, $5)
	`, runID, sequence, eventType, stepKey, message)

	return expectOne(
		tag,
		err,
		"append run event",
	)
}
