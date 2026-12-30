package httpapi

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sujalkyal/step-pilot/backend/internal/auth"
)

func TestCredentialParsing(t *testing.T) {
	tests := []struct {
		name          string
		authorization []string
		cookies       []string
		expectedKind  string
		multiple      bool
		invalid       bool
	}{
		{
			name: "no credential",
		},
		{
			name:          "bearer",
			authorization: []string{"Bearer example"},
			expectedKind:  "bearer",
		},
		{
			name:         "cookie",
			cookies:      []string{"steppilot_session=example"},
			expectedKind: "cookie",
		},
		{
			name:          "mixed",
			authorization: []string{"Bearer example"},
			cookies:       []string{"steppilot_session=example"},
			multiple:      true,
		},
		{
			name: "duplicate cookie",
			cookies: []string{
				"steppilot_session=first; steppilot_session=second",
			},
			multiple: true,
		},
		{
			name: "duplicate authorization",
			authorization: []string{
				"Bearer first",
				"Bearer second",
			},
			multiple: true,
		},
		{
			name:          "unsupported scheme",
			authorization: []string{"Basic example"},
			invalid:       true,
		},
		{
			name:          "mixed with empty cookie",
			authorization: []string{"Bearer example"},
			cookies:       []string{"steppilot_session="},
			multiple:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest(
				http.MethodGet,
				"/api/v1/demo",
				nil,
			)

			for _, value := range tt.authorization {
				request.Header.Add(
					"Authorization",
					value,
				)
			}

			for _, value := range tt.cookies {
				request.Header.Add("Cookie", value)
			}

			result, err := readCredentials(request)

			if tt.multiple {
				if !errors.Is(err, errMultipleCredentials) {
					t.Fatal("ambiguous credentials not rejected")
				}

				return
			}

			if tt.invalid {
				if err == nil {
					t.Fatal("invalid credential not rejected")
				}

				return
			}

			if err != nil ||
				result.kind != tt.expectedKind {
				t.Fatal("unexpected credential parsing result")
			}
		})
	}
}

func TestBrowserMutationProtection(t *testing.T) {
	const origin = "http://127.0.0.1:8080"

	security := authentication{
		publicOrigin: origin,
	}

	sessionToken, _, err := auth.GenerateToken()
	if err != nil {
		t.Fatal(err)
	}

	csrf, err := auth.CSRFToken(sessionToken)
	if err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/demo/runs",
		nil,
	)

	if security.allowBrowserMutation(
		request,
		sessionToken,
	) {
		t.Fatal("missing security headers were accepted")
	}

	request.Header.Set("Origin", origin)

	if security.allowBrowserMutation(
		request,
		sessionToken,
	) {
		t.Fatal("missing CSRF token was accepted")
	}

	request.Header.Set("X-CSRF-Token", "wrong")

	if security.allowBrowserMutation(
		request,
		sessionToken,
	) {
		t.Fatal("invalid CSRF token was accepted")
	}

	request.Header.Set("X-CSRF-Token", csrf)

	if !security.allowBrowserMutation(
		request,
		sessionToken,
	) {
		t.Fatal("valid browser mutation was rejected")
	}

	request.Header.Set(
		"Origin",
		"http://127.0.0.1:8081",
	)

	if security.allowBrowserMutation(
		request,
		sessionToken,
	) {
		t.Fatal("untrusted origin was accepted")
	}
}
