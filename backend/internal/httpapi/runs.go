package httpapi

import (
	"net/http"
	"net/url"

	"github.com/sujalkyal/step-pilot/backend/internal/page"
	"github.com/sujalkyal/step-pilot/backend/internal/run"
)

func (a *API) getRun(
	w http.ResponseWriter,
	r *http.Request,
	actor run.Actor,
) {
	runID := r.PathValue("run_id")

	if !page.ValidUUID(runID) {
		badRequest(w, r, "The run ID must be a UUID.")
		return
	}

	detail, err := a.runs.GetDetail(
		r.Context(),
		actor,
		runID,
	)

	if err != nil {
		writeRunError(w, r, err)
		return
	}

	writeJSON(
		w,
		http.StatusOK,
		toDetail(detail),
	)
}

func (a *API) listRuns(
	w http.ResponseWriter,
	r *http.Request,
	actor run.Actor,
) {
	query, err := url.ParseQuery(r.URL.RawQuery)

	if err != nil {
		badRequest(w, r, "Invalid query parameters.")
		return
	}

	options, err := page.Parse(
		query,
		"workflow_id",
		"status",
	)

	if err != nil {
		badRequest(w, r, "Invalid pagination or query parameters.")
		return
	}

	filter := run.ListFilter{
		WorkflowID: query.Get("workflow_id"),
		Status:     query.Get("status"),
	}

	if filter.WorkflowID != "" &&
		!page.ValidUUID(filter.WorkflowID) {
		badRequest(w, r, "The workflow ID must be a UUID.")
		return
	}

	if filter.Status != "" &&
		!run.ValidStatus(filter.Status) {
		badRequest(w, r, "Invalid execution status filter.")
		return
	}

	items, cursor, err := a.runs.List(
		r.Context(),
		actor,
		filter,
		options,
	)

	if err != nil {
		writeRunError(w, r, err)
		return
	}

	next, err := page.Encode(cursor)

	if err != nil {
		unavailable(w, r)
		return
	}

	response := listResponse[runSummaryDTO]{
		Items:      make([]runSummaryDTO, 0, len(items)),
		NextCursor: next,
	}

	for _, item := range items {
		response.Items = append(
			response.Items,
			toSummary(item),
		)
	}

	writeJSON(
		w,
		http.StatusOK,
		response,
	)
}
