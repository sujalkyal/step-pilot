//go:build integration

package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sujalkyal/step-pilot/backend/internal/action"
	"github.com/sujalkyal/step-pilot/backend/internal/auth"
	"github.com/sujalkyal/step-pilot/backend/internal/engine"
	"github.com/sujalkyal/step-pilot/backend/internal/run"
	"github.com/sujalkyal/step-pilot/backend/internal/worker"
	"github.com/sujalkyal/step-pilot/backend/internal/workflow"
)

func TestAuthenticatedExecution(t *testing.T) {
	const expectedURL = "postgres://steppilot_app@127.0.0.1:5433/" +
		"steppilot_test?sslmode=disable"

	if os.Getenv("TEST_DATABASE_URL") != expectedURL ||
		os.Getenv("PGSERVICE") != "" {
		t.Fatal("a dedicated local test database is required")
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

	var database, user string

	err = pool.QueryRow(ctx, `
		SELECT current_database(), current_user
	`).Scan(&database, &user)

	if err != nil ||
		database != "steppilot_test" ||
		user != "steppilot_app" {
		t.Fatal("unexpected database identity")
	}

	var count int

	err = pool.QueryRow(ctx, `
		SELECT count(*) FROM steppilot.runs
	`).Scan(&count)

	if err != nil || count != 0 {
		t.Fatal("reset the integration fixture first")
	}

	registry := action.NewRegistry()
	runStore := run.New(pool, registry)
	workflowStore := workflow.NewStore(pool, registry)

	const origin = "http://127.0.0.1:8080"

	handler := NewAuthenticated(
		runStore,
		workflowStore,
		registry,
		func() bool { return true },
		auth.NewStore(pool),
		origin,
		false,
	)

	// Credentials are obtained through real session issuance.
	// The bearer credential comes from the synthetic auth fixture.
	type credential struct {
		cookie *http.Cookie
		csrf   string
		bearer string
	}

	call := func(
		method string,
		path string,
		body string,
		cred credential,
	) *httptest.ResponseRecorder {
		t.Helper()

		request := httptest.NewRequest(
			method,
			path,
			strings.NewReader(body),
		).WithContext(ctx)

		if method == http.MethodPost ||
			method == http.MethodPut {
			request.Header.Set(
				"Content-Type",
				"application/json",
			)
		}

		if method != http.MethodGet {
			request.Header.Set("Origin", origin)
		}

		if cred.cookie != nil {
			request.AddCookie(cred.cookie)
		}

		if cred.csrf != "" {
			request.Header.Set(
				"X-CSRF-Token",
				cred.csrf,
			)
		}

		if cred.bearer != "" {
			request.Header.Set(
				"Authorization",
				"Bearer "+cred.bearer,
			)
		}

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)

		return response
	}

	expect := func(
		response *httptest.ResponseRecorder,
		status int,
	) {
		t.Helper()

		if response.Code != status {
			// Do not print response bodies that might
			// contain credentials or session metadata.
			t.Fatalf(
				"expected HTTP %d, got %d",
				status,
				response.Code,
			)
		}
	}

	decode := func(
		response *httptest.ResponseRecorder,
		target any,
	) {
		t.Helper()

		if err := json.Unmarshal(
			response.Body.Bytes(),
			target,
		); err != nil {
			t.Fatal("invalid JSON response")
		}
	}

	newVisitor := func() credential {
		t.Helper()

		response := call(
			http.MethodPost,
			"/api/v1/sessions/visitor",
			`{}`,
			credential{},
		)

		expect(response, http.StatusCreated)

		var session struct {
			Kind      string `json:"kind"`
			CSRFToken string `json:"csrf_token"`
		}

		decode(response, &session)

		if session.Kind != "visitor" ||
			session.CSRFToken == "" {
			t.Fatal("unexpected visitor session response")
		}

		for _, cookie := range response.Result().Cookies() {
			if cookie.Name == "steppilot_session" &&
				cookie.Value != "" {
				return credential{
					cookie: cookie,
					csrf:   session.CSRFToken,
				}
			}
		}

		t.Fatal("visitor session cookie missing")
		return credential{}
	}

	visitorA := newVisitor()
	visitorB := newVisitor()

	// Intentionally synthetic credential matching auth.sql.
	// This is not an operational API key.
	owner := credential{
		bearer: base64.RawURLEncoding.EncodeToString(
			bytes.Repeat([]byte{0x11}, 32),
		),
	}

	expect(
		call(
			http.MethodGet,
			"/api/v1/workflows",
			"",
			visitorA,
		),
		http.StatusForbidden,
	)

	expect(
		call(
			http.MethodGet,
			"/api/v1/workflows",
			"",
			owner,
		),
		http.StatusOK,
	)

	// Start the same worker implementation used by the application.
	executionWorker := worker.New(
		runStore,
		engine.New(registry),
	)

	workerCtx, stopWorker := context.WithCancel(ctx)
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

	start := func(
		path string,
		body string,
		cred credential,
	) string {
		t.Helper()

		response := call(
			http.MethodPost,
			path,
			body,
			cred,
		)

		expect(response, http.StatusAccepted)

		var receipt runReceiptDTO
		decode(response, &receipt)

		if receipt.ID == "" ||
			receipt.Status != run.StatusQueued {
			t.Fatal("invalid execution receipt")
		}

		if response.Header().Get("Location") !=
			"/api/v1/runs/"+receipt.ID {
			t.Fatal("invalid execution Location")
		}

		return receipt.ID
	}

	waitTerminal := func(
		id string,
		cred credential,
		expectedStatus string,
	) runDetailDTO {
		t.Helper()

		deadline := time.Now().Add(10 * time.Second)

		for time.Now().Before(deadline) {
			response := call(
				http.MethodGet,
				"/api/v1/runs/"+id,
				"",
				cred,
			)

			expect(response, http.StatusOK)

			var detail runDetailDTO
			decode(response, &detail)

			switch detail.Status {
			case run.StatusQueued, run.StatusRunning:
				time.Sleep(50 * time.Millisecond)
			default:
				if detail.Status != expectedStatus {
					t.Fatalf(
						"expected %s, got %s",
						expectedStatus,
						detail.Status,
					)
				}

				return detail
			}
		}

		t.Fatal("execution did not become terminal")
		return runDetailDTO{}
	}

	// Visitor A executes a successful workflow.
	normalID := start(
		"/api/v1/demo/runs",
		`{"scenario":"normal"}`,
		visitorA,
	)

	normal := waitTerminal(
		normalID,
		visitorA,
		run.StatusSucceeded,
	)

	if normal.Output["notification_id"] != "N91" ||
		len(normal.Steps) != 4 {
		t.Fatal("unexpected successful workflow evidence")
	}

	// Visitor A executes the controlled failure scenario.
	failedID := start(
		"/api/v1/demo/runs",
		`{"scenario":"fail_provision"}`,
		visitorA,
	)

	failed := waitTerminal(
		failedID,
		visitorA,
		run.StatusFailed,
	)

	if len(failed.Steps) != 4 ||
		failed.Steps[2].Status != "failed" ||
		failed.Steps[3].Status != "not_run" ||
		len(failed.Steps[3].Attempts) != 0 {
		t.Fatal("failure evidence is incorrect")
	}

	t.Log("authenticated success and failure execution verified")

	// A third execution is allowed.
	thirdID := start(
		"/api/v1/demo/runs",
		`{"scenario":"normal"}`,
		visitorA,
	)

	waitTerminal(
		thirdID,
		visitorA,
		run.StatusSucceeded,
	)

	// All three previous executions are already terminal.
	// Finishing a run must not reset the admission quota.
	rejected := call(
		http.MethodPost,
		"/api/v1/demo/runs",
		`{"scenario":"normal"}`,
		visitorA,
	)

	expect(rejected, http.StatusTooManyRequests)

	if rejected.Header().Get("Retry-After") == "" {
		t.Fatal("quota rejection lacks Retry-After")
	}

	t.Log("visitor quota includes completed executions")

	// Visitor B has an independent admission quota.
	otherID := start(
		"/api/v1/demo/runs",
		`{"scenario":"normal"}`,
		visitorB,
	)

	waitTerminal(
		otherID,
		visitorB,
		run.StatusSucceeded,
	)

	// A real owner API key can start a private published version.
	const workflowPath = "/api/v1/workflows/" +
		"00000000-0000-4000-8000-000000000002/runs"

	ownerID := start(
		workflowPath,
		`{
			"version_id":"00000000-0000-4000-8000-000000000003",
			"input":{
				"email":"owner@example.invalid",
				"plan":"Starter"
			}
		}`,
		owner,
	)

	waitTerminal(
		ownerID,
		owner,
		run.StatusSucceeded,
	)

	// Completed execution history remains isolated.
	for _, item := range []struct {
		id   string
		cred credential
	}{
		{normalID, visitorB},
		{failedID, visitorB},
		{otherID, visitorA},
		{ownerID, visitorA},
		{normalID, owner},
	} {
		expect(
			call(
				http.MethodGet,
				"/api/v1/runs/"+item.id,
				"",
				item.cred,
			),
			http.StatusNotFound,
		)
	}

	for _, item := range []struct {
		cred  credential
		count int
	}{
		{visitorA, 3},
		{visitorB, 1},
		{owner, 1},
	} {
		response := call(
			http.MethodGet,
			"/api/v1/runs",
			"",
			item.cred,
		)

		expect(response, http.StatusOK)

		var history listResponse[runSummaryDTO]
		decode(response, &history)

		if len(history.Items) != item.count {
			t.Fatal("execution history escaped actor scope")
		}
	}

	err = pool.QueryRow(ctx, `
		SELECT count(*) FROM steppilot.runs
	`).Scan(&count)

	if err != nil || count != 5 {
		t.Fatal("unexpected persisted run count")
	}

	t.Log("owner key execution and visitor isolation verified")
	t.Log("quota rejection left no additional execution records")
}
