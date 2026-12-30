package run

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/sujalkyal/step-pilot/backend/internal/postgres"
)

// CleanupBatchSize limits the number of parent records
// deleted in each cleanup operation.
const CleanupBatchSize = 50

type CleanupStats struct {
	RunsDeleted     int64
	SessionsDeleted int64
}

// CleanupExpiredVisitors removes terminal executions belonging
// to expired visitor sessions, followed by expired sessions
// that no longer have referenced executions.
//
// Owner execution history and nonterminal executions
// must never be deleted by this operation.
func (s *Store) CleanupExpiredVisitors(
	ctx context.Context,
) (CleanupStats, error) {
	var stats CleanupStats

	err := postgres.WriteTx(
		ctx,
		s.pool,
		func(ctx context.Context, tx pgx.Tx) error {
			// Serialize cleanup with new run admission.
			// Both operations acquire the singleton
			// project lock before changing run records.
			var projectID string

			err := tx.QueryRow(ctx, `
				SELECT id::text
				FROM steppilot.projects
				FOR UPDATE
			`).Scan(&projectID)

			if errors.Is(err, pgx.ErrNoRows) {
				// An uninitialized installation has
				// nothing eligible for cleanup.
				return nil
			}

			if err != nil {
				return postgres.DBError(
					"lock project for retention",
					err,
				)
			}

			// Delete eligible parent runs.
			// PostgreSQL cascades each deletion into its
			// steps, attempts and events.
			tag, err := tx.Exec(ctx, `
				DELETE FROM steppilot.runs AS r
				WHERE r.project_id = $1
				  AND r.actor_kind = 'visitor'
				  AND r.status IN (
				      'succeeded',
				      'failed',
				      'interrupted'
				  )
				  AND r.id IN (
				      SELECT candidate.id
				      FROM steppilot.runs AS candidate
				      JOIN steppilot.sessions AS session
				        ON session.project_id =
				           candidate.project_id
				       AND session.id =
				           candidate.visitor_session_id
				      WHERE candidate.project_id = $1
				        AND candidate.actor_kind = 'visitor'
				        AND candidate.status IN (
				            'succeeded',
				            'failed',
				            'interrupted'
				        )
				        AND session.kind = 'visitor'
				        AND session.expires_at <=
				            statement_timestamp()
				      ORDER BY
				          session.expires_at,
				          candidate.accepted_at,
				          candidate.id
				      LIMIT $2
				  )
			`, projectID, CleanupBatchSize)

			if err != nil {
				return postgres.DBError(
					"delete expired visitor executions",
					err,
				)
			}

			stats.RunsDeleted = tag.RowsAffected()

			// Delete expired sessions only when no run
			// still references them.
			//
			// This also removes expired owner sessions,
			// without affecting owner execution history.
			tag, err = tx.Exec(ctx, `
				DELETE FROM steppilot.sessions AS s
				WHERE s.project_id = $1
				  AND s.expires_at <=
				      statement_timestamp()
				  AND NOT EXISTS (
				      SELECT 1
				      FROM steppilot.runs AS r
				      WHERE r.project_id = s.project_id
				        AND r.visitor_session_id = s.id
				  )
				  AND s.id IN (
				      SELECT candidate.id
				      FROM steppilot.sessions AS candidate
				      WHERE candidate.project_id = $1
				        AND candidate.expires_at <=
				            statement_timestamp()
				        AND NOT EXISTS (
				            SELECT 1
				            FROM steppilot.runs AS r
				            WHERE r.project_id =
				                  candidate.project_id
				              AND r.visitor_session_id =
				                  candidate.id
				        )
				      ORDER BY
				          candidate.expires_at,
				          candidate.id
				      LIMIT $2
				  )
			`, projectID, CleanupBatchSize)

			if err != nil {
				return postgres.DBError(
					"delete expired sessions",
					err,
				)
			}

			stats.SessionsDeleted = tag.RowsAffected()

			return nil
		},
	)

	if err != nil {
		// Never report committed deletions unless the
		// transaction successfully committed.
		return CleanupStats{}, err
	}

	return stats, nil
}
