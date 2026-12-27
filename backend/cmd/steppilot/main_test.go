package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLivez(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/livez", nil)
	rec := httptest.NewRecorder()

	newHandler(nil).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d",
			http.StatusOK, rec.Code)
	}

	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("expected application/json, got %q", got)
	}

	const want = "{\"status\":\"ok\"}\n"

	if got := rec.Body.String(); got != want {
		t.Fatalf("expected body %q, got %q", want, got)
	}
}

func TestLivezRejectsPost(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/livez", nil)
	rec := httptest.NewRecorder()

	newHandler(nil).ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected status %d, got %d",
			http.StatusMethodNotAllowed, rec.Code)
	}
}

func TestReadyzUnavailable(t *testing.T) {
	req := httptest.NewRequest(
		http.MethodGet,
		"/readyz",
		nil,
	)

	rec := httptest.NewRecorder()

	newHandler(nil).ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf(
			"expected status %d, got %d",
			http.StatusServiceUnavailable,
			rec.Code,
		)
	}

	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("expected application/json, got %q", got)
	}

	const want = "{\"status\":\"unavailable\"}\n"

	if got := rec.Body.String(); got != want {
		t.Fatalf("expected body %q, got %q", want, got)
	}
}

func TestReadyzAvailable(t *testing.T) {
	req := httptest.NewRequest(
		http.MethodGet,
		"/readyz",
		nil,
	)

	rec := httptest.NewRecorder()

	handler := newHandler(func() bool {
		return true
	})

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf(
			"expected status %d, got %d",
			http.StatusOK,
			rec.Code,
		)
	}

	const want = "{\"status\":\"ok\"}\n"

	if got := rec.Body.String(); got != want {
		t.Fatalf(
			"expected body %q, got %q",
			want,
			got,
		)
	}
}
