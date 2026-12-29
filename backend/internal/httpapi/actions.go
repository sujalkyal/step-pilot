package httpapi

import (
	"net/http"

	"github.com/sujalkyal/step-pilot/backend/internal/run"
)

type actionFieldDTO struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type actionDTO struct {
	Name      string           `json:"name"`
	Operation string           `json:"operation,omitempty"`
	Inputs    []actionFieldDTO `json:"inputs"`
	Outputs   []actionFieldDTO `json:"outputs"`
}

func actionFields(names []string) []actionFieldDTO {
	result := make([]actionFieldDTO, 0, len(names))

	for _, name := range names {
		result = append(result, actionFieldDTO{
			Name: name,
			Type: "string",
		})
	}

	return result
}

func (a *API) getActions(
	w http.ResponseWriter,
	r *http.Request,
	actor run.Actor,
) {
	descriptors := a.registry.Catalog()

	items := make([]actionDTO, 0, len(descriptors))

	for _, descriptor := range descriptors {
		items = append(items, actionDTO{
			Name:      descriptor.Name,
			Operation: descriptor.Operation,
			Inputs:    actionFields(descriptor.Inputs),
			Outputs:   actionFields(descriptor.Outputs),
		})
	}

	writeJSON(w, http.StatusOK, struct {
		Items []actionDTO `json:"items"`
	}{
		Items: items,
	})
}
