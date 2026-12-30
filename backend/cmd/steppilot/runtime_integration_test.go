//go:build integration

package main

import (
	"context"
	"net"
	"net/http"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sujalkyal/step-pilot/backend/internal/action"
	"github.com/sujalkyal/step-pilot/backend/internal/engine"
	"github.com/sujalkyal/step-pilot/backend/internal/run"
)

func TestRuntimeLifecycle(t *testing.T) {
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
		90*time.Second,
	)
	defer cancel()

	openPool := func() *pgxpool.Pool {
		t.Helper()

		pool, err := pgxpool.New(ctx, expectedURL)
		if err != nil {
			t.Fatal("could not create test pool")
		}

		var database string
		var user string

		err = pool.QueryRow(ctx, `
			SELECT current_database(), current_user
		`).Scan(&database, &user)

		if err != nil ||
			database != "steppilot_test" ||
			user != "steppilot_app" {
			pool.Close()
			t.Fatal("unexpected test database identity")
		}

		return pool
	}

	firstPool := openPool()
	defer firstPool.Close()

	var count int

	err := firstPool.QueryRow(ctx, `
		SELECT count(*) FROM steppilot.runs
	`).Scan(&count)

	if err != nil || count != 0 {
		t.Fatal("apply the integration fixture first")
	}

	owner := run.Actor{
		Kind:      run.ActorOwner,
		ProjectID: "00000000-0000-4000-8000-000000000001",
	}

	visitor := run.Actor{
		Kind:             run.ActorVisitor,
		ProjectID:        owner.ProjectID,
		VisitorSessionID: "00000000-0000-4000-8000-000000000004",
	}

	registry := action.NewRegistry()
	store := run.New(firstPool, registry)
	executor := engine.New(registry)

	admit := func(
		store *run.Store,
		actor run.Actor,
		scenario string,
	) run.Receipt {
		t.Helper()

		receipt, err := store.AdmitDemo(
			ctx,
			actor,
			scenario,
		)

		if err != nil {
			t.Fatalf("admit workflow: %v", err)
		}

		return receipt
	}

	detail := func(
		store *run.Store,
		actor run.Actor,
		id string,
	) run.Detail {
		t.Helper()

		result, err := store.GetDetail(
			ctx,
			actor,
			id,
		)

		if err != nil {
			t.Fatalf("read workflow detail: %v", err)
		}

		return result
	}

	claim := func(id string) *run.Claimed {
		t.Helper()

		item, err := store.Claim(ctx)

		if err != nil ||
			item == nil ||
			item.ID != id {
			t.Fatalf("claim expected workflow: %v", err)
		}

		return item
	}

	// Run A: finish an execution before the simulated restart.
	completed := admit(
		store,
		owner,
		action.ScenarioNormal,
	)

	item := claim(completed.ID)

	runCtx, cancelRun := context.WithDeadline(
		ctx,
		item.StartedAt.Add(engine.DefaultRunTimeout),
	)

	outcome, err := executor.Execute(
		runCtx,
		item.Definition,
		item.Input,
		item.Scenario,
		store.Recorder(item.ProjectID, item.ID),
	)

	cancelRun()

	if err != nil ||
		outcome.Status != run.StatusSucceeded {
		t.Fatalf("prepare completed execution: %v", err)
	}

	beforeRestart := detail(
		store,
		owner,
		completed.ID,
	)

	// Run B: persist one successful step and an active attempt.
	unfinished := admit(
		store,
		owner,
		action.ScenarioNormal,
	)

	item = claim(unfinished.ID)

	recorder := store.Recorder(
		item.ProjectID,
		item.ID,
	)

	verifyInput := map[string]string{
		"email": "demo@example.invalid",
	}

	err = recorder.StartStep(
		ctx,
		"verify",
		verifyInput,
	)

	if err != nil {
		t.Fatalf("start verification: %v", err)
	}

	verifyOutput, err := registry.Execute(
		ctx,
		"demo",
		"verify_email",
		verifyInput,
		action.ScenarioNormal,
	)

	if err != nil {
		t.Fatalf("execute verification: %v", err)
	}

	err = recorder.FinishStep(
		ctx,
		"verify",
		engine.Outcome{
			Status: engine.StatusSucceeded,
			Output: verifyOutput,
		},
		false,
	)

	if err != nil {
		t.Fatalf("finish verification: %v", err)
	}

	err = recorder.StartStep(
		ctx,
		"pay",
		map[string]string{
			"customer_id": "C17",
			"plan":        "Starter",
		},
	)

	if err != nil {
		t.Fatalf("prepare active attempt: %v", err)
	}

	// Do not invoke the payment action or finish its attempt.
	// We are constructing persisted interrupted execution state.

	// Run C: accepted but never claimed.
	queued := admit(
		store,
		owner,
		action.ScenarioNormal,
	)

	// Simulate the earlier process disappearing by closing
	// its database pool and opening a fresh one.
	firstPool.Close()

	pool := openPool()
	defer pool.Close()

	store = run.New(pool, registry)

	listener, err := net.Listen(
		"tcp",
		"127.0.0.1:0",
	)

	if err != nil {
		t.Fatal("could not open integration HTTP listener")
	}
	defer listener.Close()

	runtimeCtx, stopRuntime := context.WithCancel(ctx)
	defer stopRuntime()

	done := make(chan error, 1)

	go func() {
		done <- serveRuntime(
			runtimeCtx,
			listener,
			pool,
			"http://"+listener.Addr().String(),
			false,
		)
	}()

	runtimeFinished := false

	defer func() {
		stopRuntime()

		if !runtimeFinished {
			select {
			case <-done:
			case <-time.After(45 * time.Second):
				t.Error("runtime did not stop")
			}
		}
	}()

	baseURL := "http://" + listener.Addr().String()

	client := &http.Client{
		Timeout: 2 * time.Second,
	}

	defer client.CloseIdleConnections()

	waitHealth := func(path string, expected int) {
		t.Helper()

		deadline := time.Now().Add(10 * time.Second)

		for time.Now().Before(deadline) {
			response, err := client.Get(baseURL + path)

			if err == nil {
				_ = response.Body.Close()

				if response.StatusCode == expected {
					return
				}
			}

			time.Sleep(50 * time.Millisecond)
		}

		t.Fatalf(
			"%s did not return expected status %d",
			path,
			expected,
		)
	}

	waitHealth(
		"/readyz",
		http.StatusOK,
	)

	// Completed execution evidence must be unchanged.
	afterRestart := detail(
		store,
		owner,
		completed.ID,
	)

	if !reflect.DeepEqual(
		beforeRestart,
		afterRestart,
	) {
		t.Fatal("completed history changed during startup")
	}

	// The running execution is interrupted, not replayed.
	interrupted := detail(
		store,
		owner,
		unfinished.ID,
	)

	if interrupted.Status != run.StatusInterrupted ||
		interrupted.StartedAt == nil ||
		interrupted.FinishedAt == nil ||
		len(interrupted.Steps) != 4 {
		t.Fatal("running execution was not reconciled")
	}

	expectedStatuses := []string{
		"succeeded",
		"interrupted",
		"not_run",
		"not_run",
	}

	for index, status := range expectedStatuses {
		if interrupted.Steps[index].Status != status {
			t.Fatal("incorrect interrupted step state")
		}
	}

	if interrupted.Steps[0].Output["customer_id"] != "C17" ||
		len(interrupted.Steps[0].Attempts) != 1 ||
		interrupted.Steps[0].Attempts[0].Status != "succeeded" {
		t.Fatal("committed successful evidence was lost")
	}

	if len(interrupted.Steps[1].Attempts) != 1 ||
		interrupted.Steps[1].Attempts[0].Status != "interrupted" {
		t.Fatal("active attempt was not interrupted")
	}

	for _, step := range interrupted.Steps[2:] {
		if len(step.Attempts) != 0 ||
			step.StartedAt != nil {
			t.Fatal("an unstarted step gained fake execution evidence")
		}
	}

	// The queued execution must never gain a fake start time.
	notStarted := detail(
		store,
		owner,
		queued.ID,
	)

	if notStarted.Status != run.StatusInterrupted ||
		notStarted.StartedAt != nil ||
		notStarted.FinishedAt == nil {
		t.Fatal("incorrect previously queued run state")
	}

	for _, step := range notStarted.Steps {
		if step.Status != "not_run" ||
			len(step.Attempts) != 0 ||
			step.StartedAt != nil {
			t.Fatal("queued execution was incorrectly started")
		}
	}

	t.Log("startup reconciliation preserved completed history")
	t.Log("running and queued executions interrupted without replay")

	// Admit two new runs. From here, the real background
	// worker is solely responsible for claiming and execution.
	normal := admit(
		store,
		owner,
		action.ScenarioNormal,
	)

	failed := admit(
		store,
		visitor,
		action.ScenarioFailProvision,
	)

	waitTerminal := func(
		actor run.Actor,
		id string,
		expected string,
	) run.Detail {
		t.Helper()

		deadline := time.Now().Add(10 * time.Second)

		for time.Now().Before(deadline) {
			result := detail(store, actor, id)

			switch result.Status {
			case run.StatusQueued, run.StatusRunning:
				time.Sleep(50 * time.Millisecond)

			default:
				if result.Status != expected {
					t.Fatalf(
						"expected %s, got %s",
						expected,
						result.Status,
					)
				}

				return result
			}
		}

		t.Fatal("workflow did not reach its terminal state")

		return run.Detail{}
	}

	normalDetail := waitTerminal(
		owner,
		normal.ID,
		run.StatusSucceeded,
	)

	failedDetail := waitTerminal(
		visitor,
		failed.ID,
		run.StatusFailed,
	)

	if normalDetail.Output["notification_id"] != "N91" {
		t.Fatal("worker did not produce normal workflow output")
	}

	if len(failedDetail.Steps) != 4 ||
		failedDetail.Steps[3].Status != "not_run" ||
		len(failedDetail.Steps[3].Attempts) != 0 {
		t.Fatal("worker did not preserve stop-on-failure semantics")
	}

	t.Log("background worker executed both new workflows")

	// The worker performs its first cleanup before claiming
	// new executions. The base fixture's expired, unreferenced
	// session must therefore have been removed.
	var expiredSessionCount int

	err = pool.QueryRow(ctx, `
		SELECT count(*)
		FROM steppilot.sessions
		WHERE id = '00000000-0000-4000-8000-000000000005'
	`).Scan(&expiredSessionCount)

	if err != nil || expiredSessionCount != 0 {
		t.Fatal("worker did not clean expired session")
	}

	t.Log("automatic worker retention cleanup verified")

	waitHealth(
		"/readyz",
		http.StatusOK,
	)

	// Inject a storage-unavailable condition by closing the pool.
	// This is not a real network-outage test.
	pool.Close()

	waitHealth(
		"/readyz",
		http.StatusServiceUnavailable,
	)

	waitHealth(
		"/livez",
		http.StatusOK,
	)

	t.Log("storage unavailability disables readiness")

	stopRuntime()

	select {
	case err := <-done:
		runtimeFinished = true

		if err == nil {
			t.Fatal("expected runtime to report worker failure")
		}

	case <-time.After(45 * time.Second):
		t.Fatal("runtime did not shut down")
	}

	t.Log("worker failure required a controlled shutdown")
}
