//go:build integration

package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sujalkyal/step-pilot/backend/internal/action"
	"github.com/sujalkyal/step-pilot/backend/internal/engine"
	"github.com/sujalkyal/step-pilot/backend/internal/run"
	"github.com/sujalkyal/step-pilot/backend/internal/worker"
)

func TestExecutionAPI(t *testing.T) {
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
		t.Fatal("could not create integration pool")
	}
	defer pool.Close()

	var database string
	var user string
	var count int

	err = pool.QueryRow(ctx, `
		SELECT current_database(), current_user
	`).Scan(&database, &user)

	if err != nil ||
		database != "steppilot_test" ||
		user != "steppilot_app" {
		t.Fatal("unexpected integration database identity")
	}

	err = pool.QueryRow(ctx, `
		SELECT count(*) FROM steppilot.runs
	`).Scan(&count)

	if err != nil || count != 0 {
		t.Fatal("apply the integration fixture first")
	}

	const projectID = "00000000-0000-4000-8000-000000000001"

	owner := run.Actor{
		ProjectID: projectID,
		Kind:      run.ActorOwner,
	}

	visitor := run.Actor{
		ProjectID:        projectID,
		Kind:             run.ActorVisitor,
		VisitorSessionID: "00000000-0000-4000-8000-000000000004",
	}

	registry := action.NewRegistry()
	store := run.New(pool, registry)

	// These identities are supplied directly by trusted Go tests,
	// not read from client-controlled HTTP headers or bodies.
	handlerFor := func(actor run.Actor) http.Handler {
		return New(
			store,
			nil,
			nil,
			func() bool { return true },
			func(*http.Request) (run.Actor, error) {
				return actor, nil
			},
		)
	}

	ownerHandler := handlerFor(owner)
	visitorHandler := handlerFor(visitor)

	call := func(
		handler http.Handler,
		method string,
		path string,
		body string,
		contentType string,
	) *httptest.ResponseRecorder {
		t.Helper()

		request := httptest.NewRequest(
			method,
			path,
			strings.NewReader(body),
		).WithContext(ctx)

		if contentType != "" {
			request.Header.Set(
				"Content-Type",
				contentType,
			)
		}

		response := httptest.NewRecorder()

		handler.ServeHTTP(response, request)

		return response
	}

	expectStatus := func(
		response *httptest.ResponseRecorder,
		expected int,
	) {
		t.Helper()

		if response.Code != expected {
			t.Fatalf(
				"expected status %d, got %d: %s",
				expected,
				response.Code,
				response.Body.String(),
			)
		}
	}

	// Retrieve the pinned demonstration.
	response := call(
		visitorHandler,
		http.MethodGet,
		"/api/v1/demo",
		"",
		"",
	)

	expectStatus(response, http.StatusOK)

	var demo demoDTO

	if err := json.Unmarshal(
		response.Body.Bytes(),
		&demo,
	); err != nil {
		t.Fatal(err)
	}

	if demo.VersionNo != 1 ||
		len(demo.Definition.Steps) != 4 ||
		demo.Input["email"] != "demo@example.invalid" ||
		len(demo.Scenarios) != 2 {
		t.Fatal("unexpected pinned demonstration")
	}

	// Reject invalid HTTP requests before admitting runs.
	badCases := []struct {
		body        string
		contentType string
		status      int
	}{
		{
			`{"scenario":"normal"}`,
			"text/plain",
			http.StatusUnsupportedMediaType,
		},
		{
			`{"scenario":"normal","actor_kind":"owner"}`,
			"application/json",
			http.StatusBadRequest,
		},
		{
			`{"scenario":"normal"} {}`,
			"application/json",
			http.StatusBadRequest,
		},
		{
			`{"scenario":`,
			"application/json",
			http.StatusBadRequest,
		},
		{
			`{"scenario":"unsupported"}`,
			"application/json",
			http.StatusUnprocessableEntity,
		},
		{
			`{"scenario":"` + strings.Repeat("x", 2048) + `"}`,
			"application/json",
			http.StatusRequestEntityTooLarge,
		},
	}

	for _, item := range badCases {
		response := call(
			visitorHandler,
			http.MethodPost,
			"/api/v1/demo/runs",
			item.body,
			item.contentType,
		)

		expectStatus(response, item.status)
	}

	err = pool.QueryRow(ctx, `
		SELECT count(*) FROM steppilot.runs
	`).Scan(&count)

	if err != nil || count != 0 {
		t.Fatal("rejected requests created execution records")
	}

	// Simulate unavailable readiness.
	notReadyHandler := New(
		store,
		nil,
		nil,
		func() bool { return false },
		func(*http.Request) (run.Actor, error) {
			return owner, nil
		},
	)

	response = call(
		notReadyHandler,
		http.MethodPost,
		"/api/v1/demo/runs",
		`{"scenario":"normal"}`,
		"application/json",
	)

	expectStatus(response, http.StatusServiceUnavailable)

	start := func(
		handler http.Handler,
		scenario string,
	) runReceiptDTO {
		t.Helper()

		response := call(
			handler,
			http.MethodPost,
			"/api/v1/demo/runs",
			`{"scenario":"`+scenario+`"}`,
			"application/json",
		)

		expectStatus(response, http.StatusAccepted)

		var receipt runReceiptDTO

		if err := json.Unmarshal(
			response.Body.Bytes(),
			&receipt,
		); err != nil {
			t.Fatal(err)
		}

		if receipt.ID == "" ||
			receipt.Status != run.StatusQueued ||
			receipt.VersionID != demo.VersionID ||
			response.Header().Get("Location") !=
				"/api/v1/runs/"+receipt.ID {
			t.Fatal("invalid execution receipt")
		}

		return receipt
	}

	first := start(
		ownerHandler,
		action.ScenarioNormal,
	)

	second := start(
		ownerHandler,
		action.ScenarioNormal,
	)

	failed := start(
		visitorHandler,
		action.ScenarioFailProvision,
	)

	if first.ID == second.ID {
		t.Fatal("distinct admissions received the same ID")
	}

	getDetail := func(
		handler http.Handler,
		id string,
	) runDetailDTO {
		t.Helper()

		response := call(
			handler,
			http.MethodGet,
			"/api/v1/runs/"+id,
			"",
			"",
		)

		expectStatus(response, http.StatusOK)

		var detail runDetailDTO

		if err := json.Unmarshal(
			response.Body.Bytes(),
			&detail,
		); err != nil {
			t.Fatal(err)
		}

		return detail
	}

	queued := getDetail(ownerHandler, first.ID)

	if queued.Status != run.StatusQueued ||
		queued.StartedAt != nil ||
		len(queued.Steps) != 4 ||
		len(queued.Events) != 1 {
		t.Fatal("incorrect queued execution detail")
	}

	for _, step := range queued.Steps {
		if step.Attempts == nil ||
			len(step.Attempts) != 0 {
			t.Fatal("incorrect waiting step attempt representation")
		}
	}

	// Test actor isolation.
	response = call(
		ownerHandler,
		http.MethodGet,
		"/api/v1/runs/"+failed.ID,
		"",
		"",
	)

	expectStatus(response, http.StatusNotFound)

	response = call(
		visitorHandler,
		http.MethodGet,
		"/api/v1/runs/"+first.ID,
		"",
		"",
	)

	expectStatus(response, http.StatusNotFound)

	response = call(
		ownerHandler,
		http.MethodGet,
		"/api/v1/runs/not-a-uuid",
		"",
		"",
	)

	expectStatus(response, http.StatusBadRequest)

	list := func(
		handler http.Handler,
		query string,
	) listResponse[runSummaryDTO] {
		t.Helper()

		response := call(
			handler,
			http.MethodGet,
			"/api/v1/runs"+query,
			"",
			"",
		)

		expectStatus(response, http.StatusOK)

		var result listResponse[runSummaryDTO]

		if err := json.Unmarshal(
			response.Body.Bytes(),
			&result,
		); err != nil {
			t.Fatal(err)
		}

		return result
	}

	// Owner history must include only the owner's two runs.
	firstPage := list(
		ownerHandler,
		"?limit=1",
	)

	if len(firstPage.Items) != 1 ||
		firstPage.NextCursor == nil {
		t.Fatal("expected the first history page")
	}

	secondPage := list(
		ownerHandler,
		"?limit=1&cursor="+url.QueryEscape(
			*firstPage.NextCursor,
		),
	)

	if len(secondPage.Items) != 1 ||
		secondPage.NextCursor != nil ||
		firstPage.Items[0].ID == secondPage.Items[0].ID {
		t.Fatal("incorrect history pagination")
	}

	visitorPage := list(visitorHandler, "")

	if len(visitorPage.Items) != 1 ||
		visitorPage.Items[0].ID != failed.ID ||
		visitorPage.NextCursor != nil {
		t.Fatal("visitor history leaked other executions")
	}

	emptyPage := list(
		ownerHandler,
		"?status=succeeded",
	)

	if emptyPage.Items == nil ||
		len(emptyPage.Items) != 0 {
		t.Fatal("expected an empty filtered history")
	}

	for _, query := range []string{
		"?limit=0",
		"?limit=51",
		"?cursor=invalid",
		"?status=unknown",
		"?workflow_id=invalid",
		"?unexpected=value",
	} {
		response := call(
			ownerHandler,
			http.MethodGet,
			"/api/v1/runs"+query,
			"",
			"",
		)

		expectStatus(response, http.StatusBadRequest)
	}

	t.Log("HTTP admission, validation, isolation and pagination verified")

	// Start the existing background worker. It processes
	// all runs previously accepted through the HTTP handlers.
	workerCtx, stopWorker := context.WithCancel(ctx)

	executionWorker := worker.New(
		store,
		engine.New(registry),
	)

	done := make(chan error, 1)

	go func() {
		done <- executionWorker.Run(workerCtx)
	}()

	defer func() {
		stopWorker()

		select {
		case err := <-done:
			if err != nil {
				t.Errorf("worker failed: %v", err)
			}

		case <-time.After(45 * time.Second):
			t.Error("worker did not stop")
		}
	}()

	waitTerminal := func(
		handler http.Handler,
		id string,
		expected string,
	) runDetailDTO {
		t.Helper()

		deadline := time.Now().Add(10 * time.Second)

		for time.Now().Before(deadline) {
			detail := getDetail(handler, id)

			if detail.Status == expected {
				return detail
			}

			if detail.Status != run.StatusQueued &&
				detail.Status != run.StatusRunning {
				t.Fatalf(
					"unexpected terminal state: %s",
					detail.Status,
				)
			}

			time.Sleep(50 * time.Millisecond)
		}

		t.Fatal("execution did not finish")

		return runDetailDTO{}
	}

	firstResult := waitTerminal(
		ownerHandler,
		first.ID,
		run.StatusSucceeded,
	)

	secondResult := waitTerminal(
		ownerHandler,
		second.ID,
		run.StatusSucceeded,
	)

	failedResult := waitTerminal(
		visitorHandler,
		failed.ID,
		run.StatusFailed,
	)

	if firstResult.Output["notification_id"] != "N91" ||
		secondResult.Output["notification_id"] != "N91" {
		t.Fatal("unexpected successful execution output")
	}

	if failedResult.ErrorCode == nil ||
		*failedResult.ErrorCode != "provision_failed" ||
		failedResult.Output != nil ||
		len(failedResult.Steps) != 4 ||
		len(failedResult.Events) != 10 {
		t.Fatal("unexpected failure detail")
	}

	welcome := failedResult.Steps[3]

	if welcome.Status != "not_run" ||
		welcome.StartedAt != nil ||
		welcome.Output != nil ||
		welcome.Attempts == nil ||
		len(welcome.Attempts) != 0 {
		t.Fatal("incorrect welcome-step failure evidence")
	}

	t.Log("HTTP execution lifecycle and failure history verified")
}
