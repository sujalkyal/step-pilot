//go:build integration

package run

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sujalkyal/step-pilot/backend/internal/action"
)

func TestAdmissionAndClaim(t *testing.T) {
	const expectedURL = "postgres://steppilot_app@127.0.0.1:5433/" +
		"steppilot_test?sslmode=disable"

	dsn := os.Getenv("TEST_DATABASE_URL")

	// Intentionally refuse normal development or hosted databases.
	if dsn != expectedURL {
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

	pool, err := pgxpool.New(ctx, dsn)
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

	const projectID = "00000000-0000-4000-8000-000000000001"

	const workflowID = "00000000-0000-4000-8000-000000000002"

	const versionID = "00000000-0000-4000-8000-000000000003"

	owner := Actor{
		ProjectID: projectID,
		Kind:      ActorOwner,
	}

	visitor := Actor{
		ProjectID:        projectID,
		Kind:             ActorVisitor,
		VisitorSessionID: "00000000-0000-4000-8000-000000000004",
	}

	expiredVisitor := Actor{
		ProjectID:        projectID,
		Kind:             ActorVisitor,
		VisitorSessionID: "00000000-0000-4000-8000-000000000005",
	}

	store := New(pool, action.NewRegistry())

	var existingRuns int

	err = pool.QueryRow(ctx, `
		SELECT count(*) FROM steppilot.runs
	`).Scan(&existingRuns)

	if err != nil || existingRuns != 0 {
		t.Fatal("apply the test fixture before running this test")
	}

	empty, err := store.Claim(ctx)

	if err != nil || empty != nil {
		t.Fatal("claiming an empty queue must return no work")
	}

	// Invalid inputs must not produce partial executions.
	_, err = store.AdmitPrivate(
		ctx,
		owner,
		workflowID,
		versionID,
		map[string]string{"email": "test@example.invalid"},
	)

	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected invalid input, got %v", err)
	}

	// Visitors cannot run private workflow versions.
	_, err = store.AdmitPrivate(
		ctx,
		visitor,
		workflowID,
		versionID,
		map[string]string{
			"email": "test@example.invalid",
			"plan":  "Starter",
		},
	)

	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected forbidden, got %v", err)
	}

	_, err = store.AdmitDemo(
		ctx,
		expiredVisitor,
		action.ScenarioNormal,
	)

	if !errors.Is(err, ErrInvalidActor) {
		t.Fatalf("expected expired visitor rejection, got %v", err)
	}

	// A published version must belong to the requested workflow.
	_, err = store.AdmitPrivate(
		ctx,
		owner,
		"00000000-0000-4000-8000-000000000099",
		versionID,
		map[string]string{
			"email": "test@example.invalid",
			"plan":  "Starter",
		},
	)

	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected version mismatch rejection, got %v", err)
	}

	// Accept one valid run.
	receipt, err := store.AdmitPrivate(
		ctx,
		owner,
		workflowID,
		versionID,
		map[string]string{
			"email": "test@example.invalid",
			"plan":  "Starter",
		},
	)

	if err != nil {
		t.Fatalf("admit private run: %v", err)
	}

	if receipt.Status != StatusQueued ||
		receipt.VersionID != versionID ||
		receipt.ID == "" {
		t.Fatal("unexpected admission receipt")
	}

	var runs, waitingSteps, attempts, events int

	err = pool.QueryRow(ctx, `
		SELECT
		    (SELECT count(*) FROM steppilot.runs),
		    (SELECT count(*)
		     FROM steppilot.step_runs
		     WHERE run_id = $1 AND status = 'waiting'),
		    (SELECT count(*)
		     FROM steppilot.step_attempts),
		    (SELECT count(*)
		     FROM steppilot.run_events
		     WHERE run_id = $1
		       AND seq = 1
		       AND event_type = 'run.queued')
	`, receipt.ID).Scan(
		&runs,
		&waitingSteps,
		&attempts,
		&events,
	)

	if err != nil ||
		runs != 1 ||
		waitingSteps != 4 ||
		attempts != 0 ||
		events != 1 {
		t.Fatal("admission did not produce expected persistent state")
	}

	// Accept exactly three visitor runs.
	for i := 0; i < MaxVisitorRunStarts; i++ {
		_, err := store.AdmitDemo(
			ctx,
			visitor,
			action.ScenarioFailProvision,
		)
		if err != nil {
			t.Fatalf("admit visitor run: %v", err)
		}
	}

	_, err = store.AdmitDemo(
		ctx,
		visitor,
		action.ScenarioNormal,
	)

	if !errors.Is(err, ErrVisitorLimit) {
		t.Fatalf("expected visitor limit, got %v", err)
	}

	// Four runs currently exist. Eight competing requests
	// must accept exactly six more, not eight.
	const competitors = 8

	results := make(chan error, competitors)

	var wg sync.WaitGroup

	for i := 0; i < competitors; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			_, err := store.AdmitDemo(
				ctx,
				owner,
				action.ScenarioNormal,
			)
			results <- err
		}()
	}

	wg.Wait()
	close(results)

	accepted := 0
	rejected := 0

	for err := range results {
		switch {
		case err == nil:
			accepted++

		case errors.Is(err, ErrQueueFull):
			rejected++

		default:
			t.Fatalf("unexpected admission error: %v", err)
		}
	}

	if accepted != 6 || rejected != 2 {
		t.Fatalf(
			"expected 6 accepted and 2 rejected, got %d and %d",
			accepted,
			rejected,
		)
	}

	var queued int

	err = pool.QueryRow(ctx, `
		SELECT count(*)
		FROM steppilot.runs
		WHERE status = 'queued'
	`).Scan(&queued)

	if err != nil || queued != MaxQueuedRuns {
		t.Fatal("queue capacity was not enforced")
	}

	// Read the authoritative FIFO position.
	var oldestID string

	err = pool.QueryRow(ctx, `
		SELECT id::text
		FROM steppilot.runs
		WHERE status = 'queued'
		ORDER BY accepted_at, id
		LIMIT 1
	`).Scan(&oldestID)

	if err != nil {
		t.Fatal("could not inspect FIFO order")
	}

	claimed, err := store.Claim(ctx)

	if err != nil || claimed == nil {
		t.Fatalf("claim failed: %v", err)
	}

	if claimed.ID != oldestID ||
		claimed.VersionID != versionID ||
		claimed.StartedAt.IsZero() ||
		len(claimed.Definition.Steps) != 4 {
		t.Fatal("unexpected claimed work")
	}

	var status string
	var nextEventSeq int64

	err = pool.QueryRow(ctx, `
		SELECT status, next_event_seq
		FROM steppilot.runs
		WHERE id = $1
	`, claimed.ID).Scan(
		&status,
		&nextEventSeq,
	)

	if err != nil ||
		status != StatusRunning ||
		nextEventSeq != 3 {
		t.Fatal("claim state was not persisted correctly")
	}

	err = pool.QueryRow(ctx, `
		SELECT count(*)
		FROM steppilot.run_events
		WHERE run_id = $1
		  AND seq = 2
		  AND event_type = 'run.started'
	`, claimed.ID).Scan(&events)

	if err != nil || events != 1 {
		t.Fatal("claim event was not persisted")
	}

	t.Log("admission, actor restrictions and validation verified")
	t.Log("concurrent queue admission limit verified")
	t.Log("FIFO claim and ordered event persistence verified")
}
