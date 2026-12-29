package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sujalkyal/step-pilot/backend/internal/page"
)

func TestProtectedRoutesDenyWithoutAuthentication(
	t *testing.T,
) {
	handler := New(
		nil,
		nil,
		nil,
		func() bool { return true },
		nil,
	)

	const workflowPath = "/api/v1/workflows/" +
		"00000000-0000-4000-8000-000000000002"
	const versionID = "00000000-0000-4000-8000-000000000003"
	// A malformed body must still result in an authentication error.
	const invalidJSON = `{"`

	cases := []struct {
		method string
		path   string
		body   string
	}{
		{
			method: http.MethodGet,
			path:   "/api/v1/demo",
		},
		{
			method: http.MethodPost,
			path:   "/api/v1/demo/runs",
			body:   `{"scenario":"normal"}`,
		},
		{
			method: http.MethodGet,
			path:   "/api/v1/runs",
		},
		{
			method: http.MethodGet,
			path: "/api/v1/runs/" +
				"00000000-0000-4000-8000-000000000001",
		},
		{
			method: http.MethodGet,
			path:   "/api/v1/actions",
		},
		{
			method: http.MethodGet,
			path:   "/api/v1/workflows",
		},
		{
			method: http.MethodPost,
			path:   "/api/v1/workflows",
			body:   invalidJSON,
		},
		{
			method: http.MethodGet,
			path:   workflowPath,
		},
		{
			method: http.MethodPut,
			path:   workflowPath + "/draft",
			body:   invalidJSON,
		},
		{
			method: http.MethodPost,
			path:   workflowPath + "/validate",
			body:   invalidJSON,
		},
		{
			method: http.MethodPost,
			path:   workflowPath + "/versions",
			body:   invalidJSON,
		},
		{
			method: http.MethodGet,
			path:   workflowPath + "/versions",
		},
		{
			method: http.MethodGet,
			path:   workflowPath + "/versions/" + versionID,
		},
		{
			method: http.MethodPost,
			path:   workflowPath + "/runs",
			body:   invalidJSON,
		},
	}

	for _, item := range cases {
		t.Run(item.method+" "+item.path, func(t *testing.T) {
			request := httptest.NewRequest(
				item.method,
				item.path,
				strings.NewReader(item.body),
			)

			request.Header.Set(
				"Content-Type",
				"application/json",
			)

			// Untrusted headers must not establish identity.
			request.Header.Set("X-Actor-Kind", "owner")

			response := httptest.NewRecorder()

			handler.ServeHTTP(response, request)

			if response.Code != http.StatusUnauthorized {
				t.Fatalf(
					"expected 401, got %d",
					response.Code,
				)
			}

			var result errorResponse

			if err := json.Unmarshal(
				response.Body.Bytes(),
				&result,
			); err != nil {
				t.Fatal(err)
			}

			if result.Error.Code != "unauthorized" ||
				result.Error.Issues == nil ||
				!page.ValidUUID(result.RequestID) {
				t.Fatal("invalid error response")
			}
		})
	}
}

func TestUnsupportedMethod(t *testing.T) {
	handler := New(nil, nil, nil, nil, nil)

	request := httptest.NewRequest(
		http.MethodPut,
		"/api/v1/demo",
		nil,
	)

	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", response.Code)
	}

	if response.Header().Get("Allow") != "GET, HEAD" {
		t.Fatal("missing supported method information")
	}
}
