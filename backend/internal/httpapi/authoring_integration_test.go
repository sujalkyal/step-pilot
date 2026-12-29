//go:build integration

package httpapi

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sujalkyal/step-pilot/backend/internal/action"
	"github.com/sujalkyal/step-pilot/backend/internal/engine"
	"github.com/sujalkyal/step-pilot/backend/internal/run"
	"github.com/sujalkyal/step-pilot/backend/internal/worker"
	"github.com/sujalkyal/step-pilot/backend/internal/workflow"
)

func TestAuthoringAPI(t *testing.T) {
	const expectedURL = "postgres://steppilot_app@127.0.0.1:5433/" +
		"steppilot_test?sslmode=disable"

	if os.Getenv("TEST_DATABASE_URL") != expectedURL ||
		os.Getenv("PGSERVICE") != "" {
		t.Fatal("a dedicated local test database is required")
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		90*time.Second,
	)
	defer cancel()

	pool, err := pgxpool.New(ctx, expectedURL)
	if err != nil {
		t.Fatal("could not create test pool")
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
		t.Fatal("reset the integration fixture before running this test")
	}

	owner := run.Actor{
		ProjectID: "00000000-0000-4000-8000-000000000001",
		Kind:      run.ActorOwner,
	}

	visitor := run.Actor{
		ProjectID:        owner.ProjectID,
		Kind:             run.ActorVisitor,
		VisitorSessionID: "00000000-0000-4000-8000-000000000004",
	}

	registry := action.NewRegistry()
	runStore := run.New(pool, registry)
	workflowStore := workflow.NewStore(pool, registry)

	handlerFor := func(actor run.Actor) http.Handler {
		return New(
			runStore,
			workflowStore,
			registry,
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
	) *httptest.ResponseRecorder {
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
			t.Fatalf(
				"expected %d, got %d: %s",
				status,
				response.Code,
				response.Body.String(),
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
			t.Fatal(err)
		}
	}

	body := func(value any) string {
		t.Helper()

		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}

		return string(data)
	}

	// Verify the registered action catalog.
	response := call(
		ownerHandler,
		http.MethodGet,
		"/api/v1/actions",
		"",
	)

	expect(response, http.StatusOK)

	var catalog struct {
		Items []actionDTO `json:"items"`
	}

	decode(response, &catalog)

	if len(catalog.Items) != 5 {
		t.Fatal("expected four demo operations and select")
	}

	expect(
		call(
			visitorHandler,
			http.MethodGet,
			"/api/v1/actions",
			"",
		),
		http.StatusForbidden,
	)

	expect(
		call(
			visitorHandler,
			http.MethodPost,
			"/api/v1/workflows",
			`{}`,
		),
		http.StatusForbidden,
	)

	// Load the real second workflow example from the repository.
	rawTicket, err := os.ReadFile(
		"../../../examples/support-ticket.json",
	)

	if err != nil {
		t.Fatal(err)
	}

	ticket, err := workflow.DecodeDraft(rawTicket)

	if err != nil {
		t.Fatal(err)
	}

	createBody := body(map[string]any{
		"slug":  "support-ticket",
		"draft": ticket,
	})

	response = call(
		ownerHandler,
		http.MethodPost,
		"/api/v1/workflows",
		createBody,
	)

	expect(response, http.StatusCreated)

	var created workflowDTO

	decode(response, &created)

	if created.DraftRevision != 1 ||
		created.LatestVersionNo != nil ||
		created.ID == "" {
		t.Fatal("incorrect newly created workflow")
	}

	ticketPath := "/api/v1/workflows/" + created.ID

	// Duplicate workflow slug.
	expect(
		call(
			ownerHandler,
			http.MethodPost,
			"/api/v1/workflows",
			createBody,
		),
		http.StatusConflict,
	)

	expect(
		call(
			ownerHandler,
			http.MethodGet,
			ticketPath,
			"",
		),
		http.StatusOK,
	)

	// An accessible draft may not have published versions yet.
	response = call(
		ownerHandler,
		http.MethodGet,
		ticketPath+"/versions",
		"",
	)

	expect(response, http.StatusOK)

	var emptyVersions listResponse[versionSummaryDTO]

	decode(response, &emptyVersions)

	if emptyVersions.Items == nil ||
		len(emptyVersions.Items) != 0 ||
		emptyVersions.NextCursor != nil {
		t.Fatal("unexpected initially published versions")
	}

	// A forward reference remains savable as an unfinished draft.
	invalid := ticket
	invalid.Steps = slices.Clone(ticket.Steps)

	invalid.Steps[0].Inputs = maps.Clone(
		ticket.Steps[0].Inputs,
	)

	invalid.Steps[0].Inputs["title"] =
		"steps.preview.title"

	editBody := func(
		revision int,
		draft workflow.Definition,
	) string {
		return body(map[string]any{
			"expected_revision": revision,
			"draft":             draft,
		})
	}

	response = call(
		ownerHandler,
		http.MethodPut,
		ticketPath+"/draft",
		editBody(1, invalid),
	)

	expect(response, http.StatusOK)

	var edited workflowDTO

	decode(response, &edited)

	if edited.DraftRevision != 2 {
		t.Fatal("draft revision was not incremented")
	}

	// A second editor still using revision 1 cannot overwrite revision 2.
	expect(
		call(
			ownerHandler,
			http.MethodPut,
			ticketPath+"/draft",
			editBody(1, ticket),
		),
		http.StatusConflict,
	)

	expect(
		call(
			visitorHandler,
			http.MethodPut,
			ticketPath+"/draft",
			editBody(2, ticket),
		),
		http.StatusForbidden,
	)

	response = call(
		ownerHandler,
		http.MethodPost,
		ticketPath+"/validate",
		`{"expected_revision":2}`,
	)

	expect(response, http.StatusOK)

	var validation validationDTO

	decode(response, &validation)

	if validation.Valid || len(validation.Issues) == 0 {
		t.Fatal("forward reference was not rejected")
	}

	expect(
		call(
			ownerHandler,
			http.MethodPost,
			ticketPath+"/versions",
			`{"expected_revision":2}`,
		),
		http.StatusUnprocessableEntity,
	)

	// Fix the invalid draft.
	response = call(
		ownerHandler,
		http.MethodPut,
		ticketPath+"/draft",
		editBody(2, ticket),
	)

	expect(response, http.StatusOK)

	decode(response, &edited)

	if edited.DraftRevision != 3 {
		t.Fatal("expected draft revision 3")
	}

	response = call(
		ownerHandler,
		http.MethodPost,
		ticketPath+"/validate",
		`{"expected_revision":3}`,
	)

	expect(response, http.StatusOK)

	decode(response, &validation)

	if !validation.Valid || len(validation.Issues) != 0 {
		t.Fatal("corrected workflow is not valid")
	}

	// Two concurrent publication attempts for the same revision.
	results := make(chan *httptest.ResponseRecorder, 2)

	for i := 0; i < 2; i++ {
		go func() {
			results <- call(
				ownerHandler,
				http.MethodPost,
				ticketPath+"/versions",
				`{"expected_revision":3}`,
			)
		}()
	}

	var publishedTicket versionDTO
	successes, conflicts := 0, 0

	for i := 0; i < 2; i++ {
		result := <-results

		switch result.Code {
		case http.StatusCreated:
			successes++
			decode(result, &publishedTicket)

		case http.StatusConflict:
			conflicts++

		default:
			t.Fatalf(
				"unexpected publication response: %d %s",
				result.Code,
				result.Body.String(),
			)
		}
	}

	if successes != 1 ||
		conflicts != 1 ||
		publishedTicket.VersionNo != 1 ||
		publishedTicket.SourceRevision != 3 {
		t.Fatal("concurrent publication was not safely serialized")
	}

	expect(
		call(
			ownerHandler,
			http.MethodGet,
			ticketPath+"/versions/"+publishedTicket.ID,
			"",
		),
		http.StatusOK,
	)

	t.Log("draft validation, stale edits and concurrent publication verified")

	// Read the public onboarding pin.
	response = call(
		ownerHandler,
		http.MethodGet,
		"/api/v1/demo",
		"",
	)

	expect(response, http.StatusOK)

	var demo demoDTO

	decode(response, &demo)

	// Accept a run of the original four-step onboarding.
	response = call(
		ownerHandler,
		http.MethodPost,
		"/api/v1/demo/runs",
		`{"scenario":"normal"}`,
	)

	expect(response, http.StatusAccepted)

	var originalRun runReceiptDTO

	decode(response, &originalRun)

	// Run a different workflow through the same generic engine.
	ticketInput := map[string]string{
		"topic":    "Cannot sign in",
		"severity": "high",
	}

	privateBody := func(
		versionID string,
		input map[string]string,
	) string {
		return body(map[string]any{
			"version_id": versionID,
			"input":      input,
		})
	}

	// A version belonging to another workflow must be rejected.
	expect(
		call(
			ownerHandler,
			http.MethodPost,
			ticketPath+"/runs",
			privateBody(demo.VersionID, ticketInput),
		),
		http.StatusNotFound,
	)

	response = call(
		ownerHandler,
		http.MethodPost,
		ticketPath+"/runs",
		privateBody(publishedTicket.ID, ticketInput),
	)

	expect(response, http.StatusAccepted)

	var ticketRun runReceiptDTO

	decode(response, &ticketRun)

	// Publish onboarding version 2 without modifying its original version.
	onboardingPath := "/api/v1/workflows/" + demo.WorkflowID

	response = call(
		ownerHandler,
		http.MethodGet,
		onboardingPath,
		"",
	)

	expect(response, http.StatusOK)

	var onboarding workflowDTO

	decode(response, &onboarding)

	shortDefinition := demo.Definition

	shortDefinition.Steps = []workflow.Step{
		demo.Definition.Steps[0],
		{
			Key:    "member",
			Label:  "Select member ID",
			Action: "select",
			Inputs: map[string]string{
				"member": "steps.verify.customer_id",
			},
		},
	}

	response = call(
		ownerHandler,
		http.MethodPut,
		onboardingPath+"/draft",
		editBody(
			onboarding.DraftRevision,
			shortDefinition,
		),
	)

	expect(response, http.StatusOK)

	decode(response, &onboarding)

	response = call(
		ownerHandler,
		http.MethodPost,
		onboardingPath+"/versions",
		body(map[string]int{
			"expected_revision": onboarding.DraftRevision,
		}),
	)

	expect(response, http.StatusCreated)

	var onboardingV2 versionDTO

	decode(response, &onboardingV2)

	if onboardingV2.VersionNo != 2 ||
		len(onboardingV2.Definition.Steps) != 2 {
		t.Fatal("incorrect second onboarding version")
	}

	// The pinned demonstration must still return version 1.
	response = call(
		visitorHandler,
		http.MethodGet,
		"/api/v1/demo",
		"",
	)

	expect(response, http.StatusOK)

	var pinned demoDTO

	decode(response, &pinned)

	if pinned.VersionID != demo.VersionID ||
		pinned.VersionNo != 1 ||
		len(pinned.Definition.Steps) != 4 {
		t.Fatal("publication changed the pinned public demo")
	}

	// Inspect the immutable old version.
	response = call(
		ownerHandler,
		http.MethodGet,
		onboardingPath+"/versions/"+demo.VersionID,
		"",
	)

	expect(response, http.StatusOK)

	var onboardingV1 versionDTO

	decode(response, &onboardingV1)

	if onboardingV1.VersionNo != 1 ||
		len(onboardingV1.Definition.Steps) != 4 {
		t.Fatal("original published version was modified")
	}

	// Verify published version pagination.
	response = call(
		ownerHandler,
		http.MethodGet,
		onboardingPath+"/versions?limit=1",
		"",
	)

	expect(response, http.StatusOK)

	var versionPage listResponse[versionSummaryDTO]

	decode(response, &versionPage)

	if len(versionPage.Items) != 1 ||
		versionPage.Items[0].ID != onboardingV2.ID ||
		versionPage.NextCursor == nil {
		t.Fatal("incorrect first version page")
	}

	response = call(
		ownerHandler,
		http.MethodGet,
		onboardingPath+"/versions?limit=1&cursor="+
			url.QueryEscape(*versionPage.NextCursor),
		"",
	)

	expect(response, http.StatusOK)

	decode(response, &versionPage)

	if len(versionPage.Items) != 1 ||
		versionPage.Items[0].ID != demo.VersionID ||
		versionPage.NextCursor != nil {
		t.Fatal("incorrect second version page")
	}

	// Verify workflow pagination.
	response = call(
		ownerHandler,
		http.MethodGet,
		"/api/v1/workflows?limit=1",
		"",
	)

	expect(response, http.StatusOK)

	var workflowPage listResponse[workflowSummaryDTO]

	decode(response, &workflowPage)

	if len(workflowPage.Items) != 1 ||
		workflowPage.NextCursor == nil {
		t.Fatal("expected first workflow page")
	}

	firstWorkflowID := workflowPage.Items[0].ID

	response = call(
		ownerHandler,
		http.MethodGet,
		"/api/v1/workflows?limit=1&cursor="+
			url.QueryEscape(*workflowPage.NextCursor),
		"",
	)

	expect(response, http.StatusOK)

	decode(response, &workflowPage)

	if len(workflowPage.Items) != 1 ||
		workflowPage.Items[0].ID == firstWorkflowID ||
		workflowPage.NextCursor != nil {
		t.Fatal("incorrect second workflow page")
	}

	// Execute onboarding version 2.
	response = call(
		ownerHandler,
		http.MethodPost,
		onboardingPath+"/runs",
		privateBody(onboardingV2.ID, demo.Input),
	)

	expect(response, http.StatusAccepted)

	var newerRun runReceiptDTO

	decode(response, &newerRun)

	t.Log("immutable versions, version pagination and demo pin verified")

	// Let the actual worker execute all three accepted runs.
	workerCtx, stopWorker := context.WithCancel(ctx)

	executionWorker := worker.New(
		runStore,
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

	waitSuccess := func(id string) runDetailDTO {
		t.Helper()

		deadline := time.Now().Add(10 * time.Second)

		for time.Now().Before(deadline) {
			response := call(
				ownerHandler,
				http.MethodGet,
				"/api/v1/runs/"+id,
				"",
			)

			expect(response, http.StatusOK)

			var detail runDetailDTO

			decode(response, &detail)

			switch detail.Status {
			case run.StatusSucceeded:
				return detail

			case run.StatusQueued, run.StatusRunning:
				time.Sleep(50 * time.Millisecond)

			default:
				t.Fatalf(
					"unexpected execution outcome: %s",
					detail.Status,
				)
			}
		}

		t.Fatal("execution did not finish")

		return runDetailDTO{}
	}

	originalResult := waitSuccess(originalRun.ID)
	ticketResult := waitSuccess(ticketRun.ID)
	newerResult := waitSuccess(newerRun.ID)

	if originalResult.VersionID != demo.VersionID ||
		len(originalResult.Steps) != 4 ||
		originalResult.Output["notification_id"] != "N91" {
		t.Fatal("original execution did not use its frozen version")
	}

	if ticketResult.VersionID != publishedTicket.ID ||
		len(ticketResult.Steps) != 2 ||
		!maps.Equal(
			ticketResult.Output,
			map[string]string{
				"title":    "Cannot sign in",
				"severity": "high",
			},
		) {
		t.Fatal("generic support-ticket execution failed")
	}

	if newerResult.VersionID != onboardingV2.ID ||
		len(newerResult.Steps) != 2 ||
		!maps.Equal(
			newerResult.Output,
			map[string]string{
				"member": "C17",
			},
		) {
		t.Fatal("second version execution failed")
	}

	t.Log("support ticket executed using the unchanged generic engine")
	t.Log("old and new onboarding versions executed independently")
}
