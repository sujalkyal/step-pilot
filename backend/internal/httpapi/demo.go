package httpapi

import (
	"net/http"

	"github.com/sujalkyal/step-pilot/backend/internal/run"
)

type startDemoRequest struct {
	Scenario string `json:"scenario"`
}

func (a *API) getDemo(
	w http.ResponseWriter,
	r *http.Request,
	actor run.Actor,
) {
	demo, err := a.runs.GetDemo(
		r.Context(),
		actor,
	)

	if err != nil {
		writeRunError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, demoDTO{
		WorkflowID: demo.WorkflowID,
		VersionID:  demo.VersionID,
		VersionNo:  demo.VersionNo,
		Definition: demo.Definition,
		Input:      demo.Input,
		Scenarios:  demo.Scenarios,
	})
}

func (a *API) startDemo(
	w http.ResponseWriter,
	r *http.Request,
	actor run.Actor,
) {
	var request startDemoRequest

	if !decodeJSON(w, r, 1024, &request) {
		return
	}

	if a.ready == nil || !a.ready() {
		unavailable(w, r)
		return
	}

	receipt, err := a.runs.AdmitDemo(
		r.Context(),
		actor,
		request.Scenario,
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
