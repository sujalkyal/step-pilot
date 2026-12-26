package engine

import (
	"errors"

	"github.com/sujalkyal/step-pilot/backend/internal/workflow"
)

func Resolve(
	mappings map[string]string,
	input map[string]string,
	previousOutputs map[string]map[string]string,
) (map[string]string, error) {
	resolved := make(map[string]string, len(mappings))

	for argument, mapping := range mappings {
		reference, ok := workflow.ParseReference(mapping)

		if !ok {
			return nil, errors.New(
				"invalid input reference",
			)
		}

		var value string
		var exists bool

		if reference.StepKey == "" {
			value, exists = input[reference.Field]
		} else {
			output, found := previousOutputs[reference.StepKey]

			if !found {
				return nil, errors.New(
					"referenced step output is unavailable",
				)
			}

			value, exists = output[reference.Field]
		}

		if !exists {
			return nil, errors.New(
				"referenced field is unavailable",
			)
		}

		resolved[argument] = value
	}

	return resolved, nil
}
