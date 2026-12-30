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
	"github.com/sujalkyal/step-pilot/backend/internal/run"
	"github.com/sujalkyal/step-pilot/backend/internal/workflow"
)

func TestAuthenticationAPI(t *testing.T) {
	const expectedURL = "postgres://steppilot_app@127.0.0.1:5433/" +
		"steppilot_test?sslmode=disable"

	const origin = "http://127.0.0.1:8080"

	if os.Getenv("TEST_DATABASE_URL") != expectedURL {
		t.Fatal("dedicated local test database is required")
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
		t.Fatal("reset the base integration fixture first")
	}

	registry := action.NewRegistry()

	handler := NewAuthenticated(
		run.New(pool, registry),
		workflow.NewStore(pool, registry),
		registry,
		func() bool { return true },
		auth.NewStore(pool),
		origin,
		false,
	)

	type requestOptions struct {
		cookie *http.Cookie
		bearer string
		origin string
		csrf   string
	}

	call := func(
		method string,
		path string,
		body string,
		options requestOptions,
		expected int,
	) *httptest.ResponseRecorder {
		t.Helper()

		request := httptest.NewRequest(
			method,
			path,
			strings.NewReader(body),
		)

		if body != "" {
			request.Header.Set(
				"Content-Type",
				"application/json",
			)
		}

		if options.cookie != nil {
			request.AddCookie(options.cookie)
		}

		if options.bearer != "" {
			request.Header.Set(
				"Authorization",
				"Bearer "+options.bearer,
			)
		}

		if options.origin != "" {
			request.Header.Set(
				"Origin",
				options.origin,
			)
		}

		if options.csrf != "" {
			request.Header.Set(
				"X-CSRF-Token",
				options.csrf,
			)
		}

		response := httptest.NewRecorder()

		handler.ServeHTTP(response, request)

		if response.Code != expected {
			t.Fatalf(
				"%s %s: expected %d, got %d",
				method,
				path,
				expected,
				response.Code,
			)
		}

		return response
	}

	issuedSession := func(
		response *httptest.ResponseRecorder,
		expectedKind string,
	) (*http.Cookie, string) {
		t.Helper()

		result := response.Result()
		defer result.Body.Close()

		cookies := result.Cookies()

		if len(cookies) != 1 {
			t.Fatal("expected exactly one issued cookie")
		}

		cookie := cookies[0]

		if cookie.Name != sessionCookieName ||
			!cookie.HttpOnly ||
			cookie.Secure ||
			cookie.Path != "/" ||
			cookie.Domain != "" ||
			cookie.SameSite != http.SameSiteStrictMode {
			t.Fatal("unexpected session cookie attributes")
		}

		var session sessionDTO

		if err := json.Unmarshal(
			response.Body.Bytes(),
			&session,
		); err != nil {
			t.Fatal("invalid session response")
		}

		if session.Kind != expectedKind ||
			session.CSRFToken == "" ||
			session.ExpiresAt.Before(time.Now()) {
			t.Fatal("invalid session metadata")
		}

		if strings.Contains(
			response.Body.String(),
			cookie.Value,
		) {
			t.Fatal("raw session credential leaked into JSON")
		}

		return cookie, session.CSRFToken
	}

	syntheticToken := func(value byte) string {
		return base64.RawURLEncoding.EncodeToString(
			bytes.Repeat([]byte{value}, 32),
		)
	}

	activeKey := syntheticToken(0x11)
	revokedKey := syntheticToken(0x22)

	// Missing authentication is denied.
	call(
		http.MethodGet,
		"/api/v1/demo",
		"",
		requestOptions{},
		401,
	)

	// Incorrect owner login is rejected.
	call(
		http.MethodPost,
		"/api/v1/sessions/owner",
		`{"login":"integration-test-owner","password":"wrong"}`,
		requestOptions{origin: origin},
		401,
	)

	ownerResponse := call(
		http.MethodPost,
		"/api/v1/sessions/owner",
		`{"login":"integration-test-owner","password":"synthetic-integration-password"}`,
		requestOptions{origin: origin},
		201,
	)

	ownerCookie, ownerCSRF := issuedSession(
		ownerResponse,
		"owner",
	)

	// Session creation requires a trusted origin.
	call(
		http.MethodPost,
		"/api/v1/sessions/visitor",
		`{}`,
		requestOptions{
			origin: "http://untrusted.invalid",
		},
		403,
	)

	createVisitor := func() (*http.Cookie, string) {
		t.Helper()

		response := call(
			http.MethodPost,
			"/api/v1/sessions/visitor",
			`{}`,
			requestOptions{origin: origin},
			201,
		)

		return issuedSession(response, "visitor")
	}

	visitorOne, visitorCSRF := createVisitor()
	visitorTwo, _ := createVisitor()

	if visitorOne.Value == visitorTwo.Value {
		t.Fatal("visitors must receive independent credentials")
	}

	// Valid owner and visitor sessions.
	call(
		http.MethodGet,
		"/api/v1/session",
		"",
		requestOptions{cookie: ownerCookie},
		200,
	)

	call(
		http.MethodGet,
		"/api/v1/demo",
		"",
		requestOptions{cookie: visitorOne},
		200,
	)

	// Owner-only authoring.
	call(
		http.MethodGet,
		"/api/v1/workflows",
		"",
		requestOptions{cookie: ownerCookie},
		200,
	)

	call(
		http.MethodGet,
		"/api/v1/workflows",
		"",
		requestOptions{cookie: visitorOne},
		403,
	)

	// Owner API keys authenticate without cookie headers.
	call(
		http.MethodGet,
		"/api/v1/workflows",
		"",
		requestOptions{bearer: activeKey},
		200,
	)

	call(
		http.MethodGet,
		"/api/v1/workflows",
		"",
		requestOptions{bearer: revokedKey},
		401,
	)

	// Bearer authentication cannot inspect browser sessions.
	call(
		http.MethodGet,
		"/api/v1/session",
		"",
		requestOptions{bearer: activeKey},
		401,
	)

	// Mixed credentials are rejected.
	call(
		http.MethodGet,
		"/api/v1/demo",
		"",
		requestOptions{
			cookie: visitorOne,
			bearer: activeKey,
		},
		400,
	)

	// Persisted expired session is inaccessible.
	call(
		http.MethodGet,
		"/api/v1/demo",
		"",
		requestOptions{
			cookie: &http.Cookie{
				Name:  sessionCookieName,
				Value: syntheticToken(0x33),
			},
		},
		401,
	)

	t.Log("owner, visitor, bearer and invalid credentials verified")

	// Three different forbidden browser mutations.
	call(
		http.MethodPost,
		"/api/v1/demo/runs",
		`{"scenario":"normal"}`,
		requestOptions{cookie: ownerCookie},
		403,
	)

	call(
		http.MethodPost,
		"/api/v1/demo/runs",
		`{"scenario":"normal"}`,
		requestOptions{
			cookie: ownerCookie,
			origin: origin,
			csrf:   visitorCSRF,
		},
		403,
	)

	call(
		http.MethodPost,
		"/api/v1/demo/runs",
		`{"scenario":"normal"}`,
		requestOptions{
			cookie: ownerCookie,
			origin: "http://untrusted.invalid",
			csrf:   ownerCSRF,
		},
		403,
	)

	err = pool.QueryRow(ctx, `
		SELECT count(*) FROM steppilot.runs
	`).Scan(&count)

	if err != nil || count != 0 {
		t.Fatal("forbidden mutations must not create runs")
	}

	// Admit a run from an authenticated visitor.
	visitorReceipt := call(
		http.MethodPost,
		"/api/v1/demo/runs",
		`{"scenario":"fail_provision"}`,
		requestOptions{
			cookie: visitorOne,
			origin: origin,
			csrf:   visitorCSRF,
		},
		202,
	)

	// An owner API key does not need browser CSRF headers.
	ownerReceipt := call(
		http.MethodPost,
		"/api/v1/demo/runs",
		`{"scenario":"normal"}`,
		requestOptions{bearer: activeKey},
		202,
	)

	receiptID := func(
		response *httptest.ResponseRecorder,
	) string {
		t.Helper()

		var receipt struct {
			ID string `json:"id"`
		}

		if err := json.Unmarshal(
			response.Body.Bytes(),
			&receipt,
		); err != nil || receipt.ID == "" {
			t.Fatal("invalid execution receipt")
		}

		return receipt.ID
	}

	visitorRun := "/api/v1/runs/" +
		receiptID(visitorReceipt)

	ownerRun := "/api/v1/runs/" +
		receiptID(ownerReceipt)

	// The visitor can inspect only their own execution.
	call(
		http.MethodGet,
		visitorRun,
		"",
		requestOptions{cookie: visitorOne},
		200,
	)

	call(
		http.MethodGet,
		visitorRun,
		"",
		requestOptions{cookie: visitorTwo},
		404,
	)

	call(
		http.MethodGet,
		visitorRun,
		"",
		requestOptions{cookie: ownerCookie},
		404,
	)

	call(
		http.MethodGet,
		ownerRun,
		"",
		requestOptions{cookie: visitorOne},
		404,
	)

	call(
		http.MethodGet,
		ownerRun,
		"",
		requestOptions{cookie: ownerCookie},
		200,
	)

	t.Log("real-authentication admission and actor isolation verified")

	// Logout requires browser CSRF protection.
	call(
		http.MethodDelete,
		"/api/v1/session",
		"",
		requestOptions{
			cookie: visitorOne,
			origin: origin,
		},
		403,
	)

	logout := call(
		http.MethodDelete,
		"/api/v1/session",
		"",
		requestOptions{
			cookie: visitorOne,
			origin: origin,
			csrf:   visitorCSRF,
		},
		204,
	)

	if logout.Body.Len() != 0 {
		t.Fatal("logout must not return a response body")
	}

	result := logout.Result()
	cookies := result.Cookies()
	result.Body.Close()

	if len(cookies) != 1 || cookies[0].MaxAge >= 0 {
		t.Fatal("logout did not expire the browser cookie")
	}

	// Replay of the previously valid cookie is denied.
	call(
		http.MethodGet,
		visitorRun,
		"",
		requestOptions{cookie: visitorOne},
		401,
	)

	// The other visitor remains authenticated.
	call(
		http.MethodGet,
		"/api/v1/demo",
		"",
		requestOptions{cookie: visitorTwo},
		200,
	)

	t.Log("session revocation verified")

	// Two login attempts were already made.
	// Three further attempts should consume the remaining quota.
	for i := 0; i < 3; i++ {
		call(
			http.MethodPost,
			"/api/v1/sessions/owner",
			`{"login":"integration-test-owner","password":"wrong"}`,
			requestOptions{origin: origin},
			401,
		)
	}

	throttled := call(
		http.MethodPost,
		"/api/v1/sessions/owner",
		`{"login":"integration-test-owner","password":"wrong"}`,
		requestOptions{origin: origin},
		429,
	)

	if throttled.Header().Get("Retry-After") == "" {
		t.Fatal("missing authentication retry information")
	}

	t.Log("owner authentication rate limit verified")

	// Inject a database-unavailable condition.
	pool.Close()

	call(
		http.MethodGet,
		"/api/v1/demo",
		"",
		requestOptions{cookie: ownerCookie},
		503,
	)

	t.Log("authentication fails closed on storage loss")
}
