package action

import (
	"context"
	"maps"
	"regexp"
	"slices"
	"strings"
)

const (
	ScenarioNormal        = "normal"
	ScenarioFailProvision = "fail_provision"
)

var fieldNamePattern = regexp.MustCompile(
	`^[a-z][a-z0-9_]{0,31}$`,
)

func ValidFieldName(name string) bool {
	return fieldNamePattern.MatchString(name)
}

type Descriptor struct {
	Name      string
	Operation string
	Inputs    []string
	Outputs   []string
	Dynamic   bool
}

type Failure struct {
	Code    string
	Message string
}

func (f *Failure) Error() string {
	return f.Message
}

type handler func(
	ctx context.Context,
	input map[string]string,
	scenario string,
) (map[string]string, error)

type actionKey struct {
	name      string
	operation string
}

type entry struct {
	descriptor Descriptor
	handler    handler
}

type Registry struct {
	entries map[actionKey]entry
}

func NewRegistry() *Registry {
	entries := []entry{
		{
			descriptor: Descriptor{
				Name:      "demo",
				Operation: "verify_email",
				Inputs:    []string{"email"},
				Outputs:   []string{"customer_id"},
			},
			handler: verifyEmail,
		},
		{
			descriptor: Descriptor{
				Name:      "demo",
				Operation: "simulate_payment",
				Inputs:    []string{"customer_id", "plan"},
				Outputs:   []string{"receipt_id"},
			},
			handler: simulatePayment,
		},
		{
			descriptor: Descriptor{
				Name:      "demo",
				Operation: "provision_account",
				Inputs:    []string{"customer_id", "receipt_id"},
				Outputs:   []string{"account_id"},
			},
			handler: provisionAccount,
		},
		{
			descriptor: Descriptor{
				Name:      "demo",
				Operation: "send_welcome",
				Inputs:    []string{"account_id", "email"},
				Outputs:   []string{"notification_id"},
			},
			handler: sendWelcome,
		},
		{
			descriptor: Descriptor{
				Name:    "select",
				Dynamic: true,
			},
			handler: selectFields,
		},
	}

	registry := &Registry{
		entries: make(map[actionKey]entry, len(entries)),
	}

	for _, item := range entries {
		key := actionKey{
			name:      item.descriptor.Name,
			operation: item.descriptor.Operation,
		}

		registry.entries[key] = item
	}

	return registry
}

func (r *Registry) Lookup(
	name string,
	operation string,
) (Descriptor, bool) {
	item, ok := r.entries[actionKey{
		name:      name,
		operation: operation,
	}]

	if !ok {
		return Descriptor{}, false
	}

	descriptor := item.descriptor

	// Return independent slices so callers cannot modify
	// the contracts stored inside the registry.
	descriptor.Inputs = slices.Clone(descriptor.Inputs)
	descriptor.Outputs = slices.Clone(descriptor.Outputs)

	return descriptor, true
}

func (r *Registry) Execute(
	ctx context.Context,
	name string,
	operation string,
	input map[string]string,
	scenario string,
) (map[string]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	item, ok := r.entries[actionKey{
		name:      name,
		operation: operation,
	}]

	if !ok {
		return nil, &Failure{
			Code:    "unknown_action",
			Message: "The requested action is not registered.",
		}
	}

	if scenario != ScenarioNormal &&
		scenario != ScenarioFailProvision {
		return nil, &Failure{
			Code:    "invalid_scenario",
			Message: "The execution scenario is unsupported.",
		}
	}

	if !validInputs(item.descriptor, input) {
		return nil, &Failure{
			Code:    "invalid_action_input",
			Message: "The action received unexpected or missing input fields.",
		}
	}

	output, err := item.handler(
		ctx,
		maps.Clone(input),
		scenario,
	)

	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}

	if err != nil {
		return nil, err
	}

	if !validOutputs(item.descriptor, input, output) {
		return nil, &Failure{
			Code:    "invalid_action_output",
			Message: "The action returned an unexpected output shape.",
		}
	}

	return maps.Clone(output), nil
}

func validInputs(
	descriptor Descriptor,
	input map[string]string,
) bool {
	if descriptor.Dynamic {
		if len(input) < 1 || len(input) > 16 {
			return false
		}

		for field := range input {
			if !ValidFieldName(field) {
				return false
			}
		}

		return true
	}

	return hasExactFields(input, descriptor.Inputs)
}

func validOutputs(
	descriptor Descriptor,
	input map[string]string,
	output map[string]string,
) bool {
	if output == nil {
		return false
	}

	if descriptor.Dynamic {
		return maps.Equal(input, output)
	}

	return hasExactFields(output, descriptor.Outputs)
}

func hasExactFields(
	values map[string]string,
	expected []string,
) bool {
	if len(values) != len(expected) {
		return false
	}

	for _, field := range expected {
		if _, exists := values[field]; !exists {
			return false
		}
	}

	return true
}

func (r *Registry) Catalog() []Descriptor {
	result := make([]Descriptor, 0, len(r.entries))

	for key := range r.entries {
		descriptor, _ := r.Lookup(
			key.name,
			key.operation,
		)

		result = append(result, descriptor)
	}

	slices.SortFunc(
		result,
		func(a, b Descriptor) int {
			if comparison := strings.Compare(
				a.Name, b.Name,
			); comparison != 0 {
				return comparison
			}

			return strings.Compare(
				a.Operation, b.Operation,
			)
		},
	)

	return result
}
