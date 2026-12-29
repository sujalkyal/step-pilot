package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/sujalkyal/step-pilot/backend/internal/page"
	"github.com/sujalkyal/step-pilot/backend/internal/run"
	"github.com/sujalkyal/step-pilot/backend/internal/workflow"
)

type requestIDKey struct{}

type errorInfo struct {
	Code    string           `json:"code"`
	Message string           `json:"message"`
	Issues  []workflow.Issue `json:"issues"`
}

type errorResponse struct {
	Error     errorInfo `json:"error"`
	RequestID string    `json:"request_id"`
}

func withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		var data [16]byte

		if _, err := rand.Read(data[:]); err != nil {
			http.Error(
				w,
				"request unavailable",
				http.StatusServiceUnavailable,
			)
			return
		}

		// UUID version 4 and RFC variant.
		data[6] = (data[6] & 0x0f) | 0x40
		data[8] = (data[8] & 0x3f) | 0x80

		id := fmt.Sprintf(
			"%x-%x-%x-%x-%x",
			data[0:4],
			data[4:6],
			data[6:8],
			data[8:10],
			data[10:16],
		)

		ctx := context.WithValue(
			r.Context(),
			requestIDKey{},
			id,
		)

		w.Header().Set("X-Request-ID", id)
		w.Header().Set("Cache-Control", "no-store")

		next.ServeHTTP(
			w,
			r.WithContext(ctx),
		)
	})
}

func writeJSON(
	w http.ResponseWriter,
	status int,
	value any,
) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	_ = json.NewEncoder(w).Encode(value)
}

func writeError(
	w http.ResponseWriter,
	r *http.Request,
	status int,
	code string,
	message string,
	issues []workflow.Issue,
) {
	if issues == nil {
		issues = make([]workflow.Issue, 0)
	}

	requestID, _ := r.Context().Value(
		requestIDKey{},
	).(string)

	writeJSON(w, status, errorResponse{
		Error: errorInfo{
			Code:    code,
			Message: message,
			Issues:  issues,
		},
		RequestID: requestID,
	})
}

func decodeJSON(
	w http.ResponseWriter,
	r *http.Request,
	maxBytes int64,
	target any,
) bool {
	mediaType, params, err := mime.ParseMediaType(
		r.Header.Get("Content-Type"),
	)

	if err != nil ||
		mediaType != "application/json" ||
		(params["charset"] != "" &&
			!strings.EqualFold(params["charset"], "utf-8")) {
		writeError(
			w, r, http.StatusUnsupportedMediaType,
			"unsupported_media_type",
			"Content-Type must be application/json.",
			nil,
		)
		return false
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)

	data, err := io.ReadAll(r.Body)

	if err != nil {
		var sizeError *http.MaxBytesError

		if errors.As(err, &sizeError) {
			writeError(
				w, r, http.StatusRequestEntityTooLarge,
				"request_too_large",
				"The request body exceeds its size limit.",
				nil,
			)
			return false
		}

		badRequest(w, r, "Could not read the request body.")
		return false
	}

	trimmed := bytes.TrimSpace(data)

	if !utf8.Valid(data) ||
		len(trimmed) == 0 ||
		trimmed[0] != '{' {
		badRequest(w, r, "A JSON object is required.")
		return false
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(target); err != nil {
		badRequest(
			w, r,
			"The request contains invalid or unknown fields.",
		)
		return false
	}

	var extra any

	if err := decoder.Decode(&extra); err != io.EOF {
		badRequest(
			w, r,
			"Exactly one JSON object is required.",
		)
		return false
	}

	return true
}

func badRequest(
	w http.ResponseWriter,
	r *http.Request,
	message string,
) {
	writeError(
		w, r, http.StatusBadRequest,
		"invalid_request",
		message,
		nil,
	)
}

func unavailable(
	w http.ResponseWriter,
	r *http.Request,
) {
	writeError(
		w, r, http.StatusServiceUnavailable,
		"unavailable",
		"The service is temporarily unavailable.",
		nil,
	)
}

func writeRunError(
	w http.ResponseWriter,
	r *http.Request,
	err error,
) {
	switch {
	case errors.Is(err, run.ErrInvalidActor):
		writeError(
			w, r, http.StatusUnauthorized,
			"unauthorized",
			"Authentication is required.",
			nil,
		)

	case errors.Is(err, run.ErrForbidden):
		writeError(
			w, r, http.StatusForbidden,
			"forbidden",
			"This operation is not permitted.",
			nil,
		)

	case errors.Is(err, run.ErrNotFound):
		writeError(
			w, r, http.StatusNotFound,
			"not_found",
			"The requested resource was not found.",
			nil,
		)

	case errors.Is(err, run.ErrInvalidInput):
		writeError(
			w, r, http.StatusUnprocessableEntity,
			"invalid_input",
			"The execution input is invalid.",
			nil,
		)

	case errors.Is(err, run.ErrQueueFull):
		w.Header().Set("Retry-After", "1")

		writeError(
			w, r, http.StatusTooManyRequests,
			"queue_full",
			"The execution queue is full.",
			nil,
		)

	case errors.Is(err, run.ErrVisitorLimit):
		w.Header().Set("Retry-After", "60")

		writeError(
			w, r, http.StatusTooManyRequests,
			"visitor_limit",
			"The visitor execution limit was reached.",
			nil,
		)

	default:
		// Never expose database errors to API clients.
		unavailable(w, r)
	}
}

func writeWorkflowError(
	w http.ResponseWriter,
	r *http.Request,
	err error,
) {
	var draft *workflow.DraftError
	var publication *workflow.PublicationError

	switch {
	case errors.As(err, &draft):
		status := http.StatusUnprocessableEntity
		code := "invalid_definition"

		if draft.Malformed {
			status = http.StatusBadRequest
			code = "invalid_request"
		} else if strings.HasPrefix(
			draft.Issue.Path, "/input",
		) && !strings.HasPrefix(
			draft.Issue.Path, "/input_fields",
		) {
			code = "invalid_input"
		}

		writeError(
			w, r, status, code,
			draft.Issue.Message,
			[]workflow.Issue{draft.Issue},
		)

	case errors.As(err, &publication):
		writeError(
			w, r, http.StatusUnprocessableEntity,
			"invalid_definition",
			"Fix the workflow validation issues before publishing.",
			publication.Issues,
		)

	case errors.Is(err, workflow.ErrConflict):
		writeError(
			w, r, http.StatusConflict,
			"conflict",
			"The workflow changed, the slug already exists, or this revision was already published.",
			nil,
		)

	case errors.Is(err, workflow.ErrInvalidSlug):
		writeError(
			w, r, http.StatusUnprocessableEntity,
			"invalid_slug",
			"Provide a valid lowercase workflow slug.",
			nil,
		)

	case errors.Is(err, workflow.ErrInvalidRevision):
		writeError(
			w, r, http.StatusUnprocessableEntity,
			"invalid_revision",
			"The expected revision must be positive.",
			nil,
		)

	case errors.Is(err, workflow.ErrNotFound):
		writeRunError(w, r, run.ErrNotFound)

	case errors.Is(err, page.ErrInvalid):
		badRequest(w, r, "Invalid pagination parameters.")

	default:
		writeRunError(w, r, err)
	}
}
