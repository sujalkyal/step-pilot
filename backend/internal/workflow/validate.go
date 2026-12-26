package workflow

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/sujalkyal/step-pilot/backend/internal/action"
)

var stepKeyPattern = regexp.MustCompile(
	`^[a-z][a-z0-9]{0,31}$`,
)

type Issue struct {
	Path    string `json:"path"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type Reference struct {
	StepKey string
	Field   string
}

func ParseReference(value string) (Reference, bool) {
	parts := strings.Split(value, ".")

	if len(parts) == 2 &&
		parts[0] == "input" &&
		action.ValidFieldName(parts[1]) {
		return Reference{
			Field: parts[1],
		}, true
	}

	if len(parts) == 3 &&
		parts[0] == "steps" &&
		stepKeyPattern.MatchString(parts[1]) &&
		action.ValidFieldName(parts[2]) {
		return Reference{
			StepKey: parts[1],
			Field:   parts[2],
		}, true
	}

	return Reference{}, false
}

func Validate(
	definition Definition,
	registry *action.Registry,
) []Issue {
	issues := make([]Issue, 0)

	add := func(path, code, message string) {
		issues = append(issues, Issue{
			Path:    path,
			Code:    code,
			Message: message,
		})
	}

	if definition.SchemaVersion != 1 {
		add(
			"/schema_version",
			"unsupported_schema_version",
			"Only schema version 1 is supported.",
		)
	}

	if strings.TrimSpace(definition.Name) == "" ||
		utf8.RuneCountInString(definition.Name) > 100 {
		add(
			"/name",
			"invalid_name",
			"Workflow name must be nonblank and at most 100 characters.",
		)
	}

	if utf8.RuneCountInString(definition.Description) >= 500 {
		add(
			"/description",
			"invalid_description",
			"Description must contain fewer than 500 characters.",
		)
	}

	if len(definition.InputFields) < 1 ||
		len(definition.InputFields) > 16 {
		add(
			"/input_fields",
			"invalid_input_count",
			"Declare between 1 and 16 workflow input fields.",
		)
	}

	for _, field := range sortedKeys(definition.InputFields) {
		path := "/input_fields/" + escapePointer(field)

		if !action.ValidFieldName(field) {
			add(
				path,
				"invalid_field_name",
				"The workflow input field name is invalid.",
			)
		}

		if definition.InputFields[field] != "string" {
			add(
				path,
				"unsupported_field_type",
				"Only string input fields are supported.",
			)
		}
	}

	if len(definition.Steps) < 1 ||
		len(definition.Steps) > 8 {
		add(
			"/steps",
			"invalid_step_count",
			"A workflow must contain between 1 and 8 steps.",
		)
	}

	seenKeys := make(map[string]struct{})
	previousOutputs := make(map[string]map[string]struct{})

	for index, step := range definition.Steps {
		base := fmt.Sprintf("/steps/%d", index)

		keyValid := stepKeyPattern.MatchString(step.Key)

		if !keyValid {
			add(
				base+"/key",
				"invalid_step_key",
				"The step key must start with a lowercase letter and contain only lowercase letters or digits.",
			)
		}

		_, duplicate := seenKeys[step.Key]

		if duplicate {
			add(
				base+"/key",
				"duplicate_step_key",
				"Each step must have a unique key.",
			)
		}

		seenKeys[step.Key] = struct{}{}

		if strings.TrimSpace(step.Label) == "" ||
			utf8.RuneCountInString(step.Label) >= 100 {
			add(
				base+"/label",
				"invalid_label",
				"Step label must be nonblank and contain fewer than 100 characters.",
			)
		}

		if step.Action == "select" && step.Operation != nil {
			add(
				base+"/operation",
				"unexpected_operation",
				"The select action must omit operation.",
			)
		}

		descriptor, registered := registry.Lookup(
			step.Action,
			step.OperationName(),
		)

		if !registered {
			path := base + "/action"

			if step.Action == "demo" {
				path = base + "/operation"
			}

			add(
				path,
				"unknown_action",
				"The action or operation is not registered.",
			)
		}

		if len(step.Inputs) < 1 || len(step.Inputs) > 16 {
			add(
				base+"/inputs",
				"invalid_mapping_count",
				"A step must contain between 1 and 16 input mappings.",
			)
		}

		if registered && !descriptor.Dynamic {
			for _, required := range descriptor.Inputs {
				if _, exists := step.Inputs[required]; !exists {
					add(
						base+"/inputs/"+escapePointer(required),
						"missing_argument",
						"This action requires the argument.",
					)
				}
			}
		}

		for _, argument := range sortedKeys(step.Inputs) {
			value := step.Inputs[argument]

			path := base + "/inputs/" +
				escapePointer(argument)

			if !action.ValidFieldName(argument) {
				add(
					path,
					"invalid_field_name",
					"The argument name is invalid.",
				)
			}

			if registered &&
				!descriptor.Dynamic &&
				!slices.Contains(descriptor.Inputs, argument) {
				add(
					path,
					"unexpected_argument",
					"The action does not accept this argument.",
				)
			}

			if utf8.RuneCountInString(value) >= 128 {
				add(
					path,
					"mapping_too_long",
					"The input mapping must contain fewer than 128 characters.",
				)

				continue
			}

			reference, ok := ParseReference(value)

			if !ok {
				add(
					path,
					"invalid_reference",
					"Use input.field or steps.key.field references.",
				)

				continue
			}

			if reference.StepKey == "" {
				if _, exists := definition.InputFields[reference.Field]; !exists {
					add(
						path,
						"unknown_field",
						"The referenced workflow input is not declared.",
					)
				}

				continue
			}

			outputs, exists := previousOutputs[reference.StepKey]

			if !exists {
				add(
					path,
					"unavailable_step",
					"The referenced step must exist strictly before this step.",
				)

				continue
			}

			if _, exists := outputs[reference.Field]; !exists {
				add(
					path,
					"unknown_field",
					fmt.Sprintf(
						"The %s step does not produce this field.",
						reference.StepKey,
					),
				)
			}
		}

		// Register the outputs only after validating the
		// current step. This prevents self and forward references.
		if registered && keyValid && !duplicate {
			outputs := make(map[string]struct{})

			if descriptor.Dynamic {
				for field := range step.Inputs {
					if action.ValidFieldName(field) {
						outputs[field] = struct{}{}
					}
				}
			} else {
				for _, field := range descriptor.Outputs {
					outputs[field] = struct{}{}
				}
			}

			previousOutputs[step.Key] = outputs
		}
	}

	return issues
}

func sortedKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))

	for key := range values {
		keys = append(keys, key)
	}

	slices.Sort(keys)

	return keys
}

func escapePointer(value string) string {
	value = strings.ReplaceAll(value, "~", "~0")
	return strings.ReplaceAll(value, "/", "~1")
}
