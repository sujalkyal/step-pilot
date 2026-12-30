//go:build integration

package run

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sujalkyal/step-pilot/backend/internal/action"
)

func TestRetention(t *testing.T) {
	const expectedURL = "postgres://steppilot_app@127.0.0.1:5433/" +
		"steppilot_test?sslmode=disable"

	if os.Getenv("TEST_DATABASE_URL") != expectedURL {
		t.Fatal("a dedicated local TEST_DATABASE_URL is required")
	}

	if os.Getenv("PGSERVICE") != "" {
		t.Fatal("PGSERVICE must not be set")
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		60*time.Second,
	)
	defer cancel()

	pool, err := pgxpool.New(ctx, expectedURL)

	if err != nil {
		t.Fatal("could not create test connection pool")
	}

	defer pool.Close()

	var database, user string

	err = pool.QueryRow(ctx, `
		SELECT current_database(), current_user
	`).Scan(&database, &user)

	if err != nil ||
		database != "steppilot_test" ||
		user != "steppilot_app" {
		t.Fatal("unexpected test database identity")
	}

	store := New(pool, action.NewRegistry())

	assertCounts := func(
		wantRuns int,
		wantSteps int,
		wantAttempts int,
		wantEvents int,
		wantSessions int,
	) {
		t.Helper()

		var runs, steps, attempts, events, sessions int

		err := pool.QueryRow(ctx, `
			SELECT
			    (SELECT count(*) FROM steppilot.runs),
			    (SELECT count(*) FROM steppilot.step_runs),
			    (SELECT count(*) FROM steppilot.step_attempts),
			    (SELECT count(*) FROM steppilot.run_events),
			    (SELECT count(*) FROM steppilot.sessions)
		`).Scan(
			&runs,
			&steps,
			&attempts,
			&events,
			&sessions,
		)

		if err != nil {
			t.Fatal("could not inspect retention state")
		}

		if runs != wantRuns ||
			steps != wantSteps ||
			attempts != wantAttempts ||
			events != wantEvents ||
			sessions != wantSessions {
			t.Fatalf(
				"expected counts (%d,%d,%d,%d,%d), got (%d,%d,%d,%d,%d)",
				wantRuns,
				wantSteps,
				wantAttempts,
				wantEvents,
				wantSessions,
				runs,
				steps,
				attempts,
				events,
				sessions,
			)
		}
	}

	assertCounts(56, 224, 54, 435, 6)

	// First pass: prove that the cleanup is bounded.
	first, err := store.CleanupExpiredVisitors(ctx)

	if err != nil {
		t.Fatalf("first cleanup failed: %v", err)
	}

	if first.RunsDeleted != 50 ||
		first.SessionsDeleted != 2 {
		t.Fatalf(
			"unexpected first cleanup result: %+v",
			first,
		)
	}

	assertCounts(6, 24, 4, 35, 4)

	t.Log("bounded cleanup and cascading deletion verified")

	// Second pass: remove the remaining eligible runs
	// and the session that is no longer referenced.
	second, err := store.CleanupExpiredVisitors(ctx)

	if err != nil {
		t.Fatalf("second cleanup failed: %v", err)
	}

	if second.RunsDeleted != 2 ||
		second.SessionsDeleted != 1 {
		t.Fatalf(
			"unexpected second cleanup result: %+v",
			second,
		)
	}

	assertCounts(4, 16, 2, 19, 3)

	// Verify exactly which executions survived.
	var ownerRuns int
	var liveVisitorRuns int
	var activeExpiredVisitorRuns int

	err = pool.QueryRow(ctx, `
		SELECT
		    count(*) FILTER (
		        WHERE actor_kind = 'owner'
		          AND status = 'interrupted'
		    ),
		    count(*) FILTER (
		        WHERE visitor_session_id =
		            '00000000-0000-4000-8000-000000000004'
		          AND status = 'interrupted'
		    ),
		    count(*) FILTER (
		        WHERE visitor_session_id =
		            '00000000-0000-4000-8000-000000000006'
		          AND status IN ('queued', 'running')
		    )
		FROM steppilot.runs
	`).Scan(
		&ownerRuns,
		&liveVisitorRuns,
		&activeExpiredVisitorRuns,
	)

	if err != nil ||
		ownerRuns != 1 ||
		liveVisitorRuns != 1 ||
		activeExpiredVisitorRuns != 2 {
		t.Fatal("retention deleted protected execution history")
	}

	var protectedSessions int

	err = pool.QueryRow(ctx, `
		SELECT count(*)
		FROM steppilot.sessions
		WHERE id IN (
		    '00000000-0000-4000-8000-000000000004',
		    '00000000-0000-4000-8000-000000000006',
		    '00000000-0000-4000-8000-000000000009'
		)
	`).Scan(&protectedSessions)

	if err != nil || protectedSessions != 3 {
		t.Fatal("retention deleted a protected session")
	}

	t.Log("owner history and live visitor history preserved")
	t.Log("expired visitor active work preserved")
	t.Log("expired unreferenced sessions deleted")

	// Third pass: repeating cleanup must be harmless.
	third, err := store.CleanupExpiredVisitors(ctx)

	if err != nil {
		t.Fatalf("repeated cleanup failed: %v", err)
	}

	if third != (CleanupStats{}) {
		t.Fatalf(
			"expected no further cleanup, got %+v",
			third,
		)
	}

	assertCounts(4, 16, 2, 19, 3)

	t.Log("repeated cleanup is safe and idempotent")
}
