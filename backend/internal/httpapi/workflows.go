package httpapi

import (
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/sujalkyal/step-pilot/backend/internal/page"
	"github.com/sujalkyal/step-pilot/backend/internal/run"
)

const maxDraftBody = 64 * 1024

type createWorkflowRequest struct {
	Slug  *string         `json:"slug"`
	Draft json.RawMessage `json:"draft"`
}

type replaceDraftRequest struct {
	ExpectedRevision *int            `json:"expected_revision"`
	Draft            json.RawMessage `json:"draft"`
}

type revisionRequest struct {
	ExpectedRevision *int `json:"expected_revision"`
}

func pathUUID(
	w http.ResponseWriter,
	r *http.Request,
	name string,
) (string, bool) {
	value := r.PathValue(name)

	if !page.ValidUUID(value) {
		badRequest(w, r, "The resource ID must be a UUID.")
		return "", false
	}

	return value, true
}

func parseListOptions(
	w http.ResponseWriter,
	r *http.Request,
) (page.Options, bool) {
	query, err := url.ParseQuery(r.URL.RawQuery)

	if err != nil {
		badRequest(w, r, "Invalid query parameters.")
		return page.Options{}, false
	}

	options, err := page.Parse(query)

	if err != nil {
		badRequest(w, r, "Invalid pagination parameters.")
		return page.Options{}, false
	}

	return options, true
}

func (a *API) createWorkflow(
	w http.ResponseWriter,
	r *http.Request,
	actor run.Actor,
) {
	var request createWorkflowRequest

	if !decodeJSON(w, r, maxDraftBody, &request) {
		return
	}

	if request.Slug == nil || len(request.Draft) == 0 {
		badRequest(w, r, "Slug and draft are required.")
		return
	}

	result, err := a.workflows.Create(
		r.Context(),
		actor,
		*request.Slug,
		request.Draft,
	)

	if err != nil {
		writeWorkflowError(w, r, err)
		return
	}

	w.Header().Set(
		"Location",
		"/api/v1/workflows/"+result.ID,
	)

	writeJSON(w, http.StatusCreated, toWorkflow(result))
}

func (a *API) getWorkflow(
	w http.ResponseWriter,
	r *http.Request,
	actor run.Actor,
) {
	id, ok := pathUUID(w, r, "workflow_id")
	if !ok {
		return
	}

	result, err := a.workflows.Get(
		r.Context(), actor, id,
	)

	if err != nil {
		writeWorkflowError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, toWorkflow(result))
}

func (a *API) replaceDraft(
	w http.ResponseWriter,
	r *http.Request,
	actor run.Actor,
) {
	id, ok := pathUUID(w, r, "workflow_id")
	if !ok {
		return
	}

	var request replaceDraftRequest

	if !decodeJSON(w, r, maxDraftBody, &request) {
		return
	}

	if request.ExpectedRevision == nil ||
		len(request.Draft) == 0 {
		badRequest(w, r, "Expected revision and draft are required.")
		return
	}

	result, err := a.workflows.ReplaceDraft(
		r.Context(),
		actor,
		id,
		*request.ExpectedRevision,
		request.Draft,
	)

	if err != nil {
		writeWorkflowError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, toWorkflow(result))
}

func (a *API) validateDraft(
	w http.ResponseWriter,
	r *http.Request,
	actor run.Actor,
) {
	id, ok := pathUUID(w, r, "workflow_id")
	if !ok {
		return
	}

	var request revisionRequest

	if !decodeJSON(w, r, 1024, &request) {
		return
	}

	if request.ExpectedRevision == nil {
		badRequest(w, r, "Expected revision is required.")
		return
	}

	issues, err := a.workflows.CheckDraft(
		r.Context(),
		actor,
		id,
		*request.ExpectedRevision,
	)

	if err != nil {
		writeWorkflowError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, validationDTO{
		Valid:  len(issues) == 0,
		Issues: issues,
	})
}

func (a *API) listWorkflows(
	w http.ResponseWriter,
	r *http.Request,
	actor run.Actor,
) {
	options, ok := parseListOptions(w, r)
	if !ok {
		return
	}

	items, cursor, err := a.workflows.List(
		r.Context(), actor, options,
	)

	if err != nil {
		writeWorkflowError(w, r, err)
		return
	}

	next, err := page.Encode(cursor)

	if err != nil {
		unavailable(w, r)
		return
	}

	response := listResponse[workflowSummaryDTO]{
		Items:      make([]workflowSummaryDTO, 0, len(items)),
		NextCursor: next,
	}

	for _, item := range items {
		response.Items = append(
			response.Items,
			toWorkflowSummary(item),
		)
	}

	writeJSON(w, http.StatusOK, response)
}
