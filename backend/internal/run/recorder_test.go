//go:build integration

package run

import (
	"context"
	"errors"
	"maps"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sujalkyal/step-pilot/backend/internal/action"
	"github.com/sujalkyal/step-pilot/backend/internal/engine"
)

func TestPersistentExecution(t *testing.T) {
	const expectedURL = "postgres://steppilot_app@127.0.0.1:5433/" +
		"steppilot_test?sslmode=disable"

	dsn := os.Getenv("TEST_DATABASE_URL")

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

	var database string
	var user string

	err = pool.QueryRow(ctx, `
		SELECT current_database(), current_user
	`).Scan(&database, &user)

	if err != nil ||
		database != "steppilot_test" ||
		user != "steppilot_app" {
		t.Fatal("unexpected integration database identity")
	}

	var existing int

	err = pool.QueryRow(ctx, `
		SELECT count(*) FROM steppilot.runs
	`).Scan(&existing)

	if err != nil || existing != 0 {
		t.Fatal("apply the test fixture before running this test")
	}

	const projectID = "00000000-0000-4000-8000-000000000001"

	owner := Actor{
		ProjectID: projectID,
		Kind:      ActorOwner,
	}

	visitor := Actor{
		ProjectID:        projectID,
		Kind:             ActorVisitor,
		VisitorSessionID: "00000000-0000-4000-8000-000000000004",
	}

	registry := action.NewRegistry()
	store := New(pool, registry)
	executor := engine.New(registry)

	// Execute through the real engine using the PostgreSQL recorder.
	execute := func(
		t *testing.T,
		actor Actor,
		scenario string,
	) (Receipt, engine.Outcome, Detail) {
		t.Helper()

		receipt, err := store.AdmitDemo(
			ctx,
			actor,
			scenario,
		)
		if err != nil {
			t.Fatalf("admit run: %v", err)
		}

		claimed, err := store.Claim(ctx)

		if err != nil || claimed == nil {
			t.Fatalf("claim run: %v", err)
		}

		if claimed.ID != receipt.ID {
			t.Fatal("claimed an unexpected run")
		}

		recorder := store.Recorder(
			claimed.ProjectID,
			claimed.ID,
		)

		// Reject execution out of order before the engine begins.
		err = recorder.StartStep(
			ctx,
			"welcome",
			map[string]string{
				"account_id": "unexpected",
				"email":      "demo@example.invalid",
			},
		)

		if !errors.Is(err, ErrInvalidTransition) {
			t.Fatalf(
				"expected out-of-order rejection, got %v",
				err,
			)
		}

		// The run deadline begins at the persisted claim time.
		runCtx, cancelRun := context.WithDeadline(
			ctx,
			claimed.StartedAt.Add(engine.DefaultRunTimeout),
		)
		defer cancelRun()

		outcome, err := executor.Execute(
			runCtx,
			claimed.Definition,
			claimed.Input,
			claimed.Scenario,
			recorder,
		)

		if err != nil {
			t.Fatalf("execute persisted run: %v", err)
		}

		detail, err := store.GetDetail(
			ctx,
			actor,
			receipt.ID,
		)

		if err != nil {
			t.Fatalf("read execution detail: %v", err)
		}

		if detail.FinishedAt == nil ||
			detail.StartedAt == nil ||
			len(detail.Steps) != 4 {
			t.Fatal("unexpected completed execution shape")
		}

		return receipt, outcome, detail
	}

	// Scenario 1: successful owner execution.
	successReceipt, success, successDetail := execute(
		t,
		owner,
		action.ScenarioNormal,
	)

	if success.Status != StatusSucceeded ||
		successDetail.Status != StatusSucceeded {
		t.Fatal("normal onboarding must succeed")
	}

	if !maps.Equal(success.Output, successDetail.Output) {
		t.Fatal("persisted final output differs from engine output")
	}

	if successDetail.Output["notification_id"] == "" {
		t.Fatal("expected a simulated welcome notification")
	}

	for _, step := range successDetail.Steps {
		if step.Status != StatusSucceeded ||
			len(step.Attempts) != 1 ||
			step.Attempts[0].Status != StatusSucceeded ||
			step.Attempts[0].AttemptNo != 1 ||
			step.StartedAt == nil ||
			step.FinishedAt == nil ||
			step.Attempts[0].FinishedAt == nil {
			t.Fatalf(
				"incorrect success evidence for %s",
				step.StepKey,
			)
		}
	}

	provision := successDetail.Steps[2]

	if provision.ResolvedInput["customer_id"] != "C17" ||
		provision.ResolvedInput["receipt_id"] != "P43" ||
		provision.Output["account_id"] != "A08" {
		t.Fatal("incorrect persisted provisioning values")
	}

	checkEventSequence(
		t,
		successDetail.Events,
		[]string{
			"run.queued",
			"run.started",
			"step.started",
			"step.succeeded",
			"step.started",
			"step.succeeded",
			"step.started",
			"step.succeeded",
			"step.started",
			"step.succeeded",
			"run.succeeded",
		},
	)

	t.Log("successful onboarding persistence verified")

	// Scenario 2: controlled provisioning failure.
	failReceipt, failure, failDetail := execute(
		t,
		visitor,
		action.ScenarioFailProvision,
	)

	if failure.Status != StatusFailed ||
		failDetail.Status != StatusFailed ||
		failDetail.Output != nil ||
		failDetail.ErrorCode == nil ||
		failDetail.ErrorMessage == nil {
		t.Fatal("expected persisted provisioning failure")
	}

	expectedStatuses := []string{
		"succeeded",
		"succeeded",
		"failed",
		"not_run",
	}

	for index, expected := range expectedStatuses {
		step := failDetail.Steps[index]

		if step.Status != expected {
			t.Fatalf(
				"step %s: expected %s, got %s",
				step.StepKey,
				expected,
				step.Status,
			)
		}
	}

	if failDetail.Steps[0].Output["customer_id"] != "C17" ||
		failDetail.Steps[1].Output["receipt_id"] != "P43" {
		t.Fatal("previous successful outputs were not preserved")
	}

	failedStep := failDetail.Steps[2]

	if failedStep.ResolvedInput["customer_id"] != "C17" ||
		failedStep.ResolvedInput["receipt_id"] != "P43" ||
		failedStep.Output != nil ||
		failedStep.ErrorCode == nil ||
		*failedStep.ErrorCode != failure.ErrorCode ||
		len(failedStep.Attempts) != 1 ||
		failedStep.Attempts[0].Status != StatusFailed {
		t.Fatal("incorrect provisioning failure evidence")
	}

	welcome := failDetail.Steps[3]

	if len(welcome.Attempts) != 0 ||
		welcome.ResolvedInput != nil ||
		welcome.Output != nil ||
		welcome.StartedAt != nil ||
		welcome.FinishedAt == nil {
		t.Fatal("welcome must remain unexecuted")
	}

	checkEventSequence(
		t,
		failDetail.Events,
		[]string{
			"run.queued",
			"run.started",
			"step.started",
			"step.succeeded",
			"step.started",
			"step.succeeded",
			"step.started",
			"step.failed",
			"step.not_run",
			"run.failed",
		},
	)

	t.Log("failed onboarding and not_run evidence verified")

	// Owners cannot inspect visitor-owned executions.
	_, err = store.GetDetail(
		ctx,
		owner,
		failReceipt.ID,
	)

	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("owner accessed visitor-owned run: %v", err)
	}

	// Visitors cannot inspect owner-owned executions.
	_, err = store.GetDetail(
		ctx,
		visitor,
		successReceipt.ID,
	)

	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("visitor accessed owner-owned run: %v", err)
	}

	t.Log("execution detail actor isolation verified")

	// A completed run cannot start another step.
	recorder := store.Recorder(
		projectID,
		successReceipt.ID,
	)

	err = recorder.StartStep(
		ctx,
		"verify",
		map[string]string{
			"email": "demo@example.invalid",
		},
	)

	if !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("terminal run transition was accepted: %v", err)
	}

	t.Log("invalid execution transitions rejected")
}

func checkEventSequence(
	t *testing.T,
	events []EventDetail,
	expected []string,
) {
	t.Helper()

	if len(events) != len(expected) {
		t.Fatalf(
			"expected %d events, got %d",
			len(expected),
			len(events),
		)
	}

	for index, event := range events {
		if event.Seq != int64(index+1) ||
			event.EventType != expected[index] {
			t.Fatalf(
				"event %d: expected %s, got seq=%d type=%s",
				index+1,
				expected[index],
				event.Seq,
				event.EventType,
			)
		}
	}
}
