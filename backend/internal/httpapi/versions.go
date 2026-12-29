package httpapi

import (
	"encoding/json"
	"net/http"

	"github.com/sujalkyal/step-pilot/backend/internal/page"
	"github.com/sujalkyal/step-pilot/backend/internal/run"
	"github.com/sujalkyal/step-pilot/backend/internal/workflow"
)

func (a *API) publishVersion(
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

	version, err := a.workflows.Publish(
		r.Context(),
		actor,
		id,
		*request.ExpectedRevision,
	)

	if err != nil {
		writeWorkflowError(w, r, err)
		return
	}

	w.Header().Set(
		"Location",
		"/api/v1/workflows/"+id+"/versions/"+version.ID,
	)

	writeJSON(w, http.StatusCreated, toVersion(version))
}

func (a *API) getVersion(
	w http.ResponseWriter,
	r *http.Request,
	actor run.Actor,
) {
	workflowID, ok := pathUUID(w, r, "workflow_id")
	if !ok {
		return
	}

	versionID, ok := pathUUID(w, r, "version_id")
	if !ok {
		return
	}

	version, err := a.workflows.GetVersion(
		r.Context(),
		actor,
		workflowID,
		versionID,
	)

	if err != nil {
		writeWorkflowError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, toVersion(version))
}

func (a *API) listVersions(
	w http.ResponseWriter,
	r *http.Request,
	actor run.Actor,
) {
	id, ok := pathUUID(w, r, "workflow_id")
	if !ok {
		return
	}

	options, ok := parseListOptions(w, r)
	if !ok {
		return
	}

	items, cursor, err := a.workflows.ListVersions(
		r.Context(), actor, id, options,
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

	response := listResponse[versionSummaryDTO]{
		Items:      make([]versionSummaryDTO, 0, len(items)),
		NextCursor: next,
	}

	for _, item := range items {
		response.Items = append(
			response.Items,
			toVersionSummary(item),
		)
	}

	writeJSON(w, http.StatusOK, response)
}

type privateRunRequest struct {
	VersionID string          `json:"version_id"`
	Input     json.RawMessage `json:"input"`
}

func (a *API) startPrivateRun(
	w http.ResponseWriter,
	r *http.Request,
	actor run.Actor,
) {
	workflowID, ok := pathUUID(w, r, "workflow_id")
	if !ok {
		return
	}

	var request privateRunRequest

	if !decodeJSON(w, r, 16*1024, &request) {
		return
	}

	if !page.ValidUUID(request.VersionID) ||
		len(request.Input) == 0 {
		badRequest(
			w, r,
			"A published version ID and input are required.",
		)
		return
	}

	input, err := workflow.DecodeRunInput(request.Input)

	if err != nil {
		writeWorkflowError(w, r, err)
		return
	}

	if a.ready == nil || !a.ready() {
		unavailable(w, r)
		return
	}

	receipt, err := a.runs.AdmitPrivate(
		r.Context(),
		actor,
		workflowID,
		request.VersionID,
		input,
	)

	if err != nil {
		writeRunError(w, r, err)
		return
	}

	w.Header().Set(
		"Location",
		"/api/v1/runs/"+receipt.ID,
	)

	writeJSON(
		w,
		http.StatusAccepted,
		toReceipt(receipt),
	)
}
