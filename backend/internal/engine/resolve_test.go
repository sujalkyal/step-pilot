package engine

import (
	"maps"
	"testing"
)

func TestResolveInputs(t *testing.T) {
	input := map[string]string{
		"email": "demo@example.invalid",
		"plan":  "Starter",
	}

	outputs := map[string]map[string]string{
		"verify": {
			"customer_id": "C17",
		},
		"pay": {
			"receipt_id": "P43",
		},
	}

	resolved, err := Resolve(
		map[string]string{
			"customer_id": "steps.verify.customer_id",
			"receipt_id":  "steps.pay.receipt_id",
			"email":       "input.email",
		},
		input,
		outputs,
	)

	if err != nil {
		t.Fatalf("unexpected resolution error: %v", err)
	}

	expected := map[string]string{
		"customer_id": "C17",
		"receipt_id":  "P43",
		"email":       "demo@example.invalid",
	}

	if !maps.Equal(resolved, expected) {
		t.Fatalf("expected %v, got %v", expected, resolved)
	}
}

func TestMissingReferences(t *testing.T) {
	tests := []string{
		"input.missing",
		"steps.missing.customer_id",
		"steps.verify.missing",
		"input.email.address",
	}

	for _, reference := range tests {
		t.Run(reference, func(t *testing.T) {
			output, err := Resolve(
				map[string]string{
					"value": reference,
				},
				map[string]string{},
				map[string]map[string]string{
					"verify": {
						"customer_id": "C17",
					},
				},
			)

			if err == nil {
				t.Fatal("expected reference resolution failure")
			}

			if output != nil {
				t.Fatal("failed resolution must not return partial input")
			}
		})
	}
}

func TestResolveEmptyValue(t *testing.T) {
	output, err := Resolve(
		map[string]string{
			"value": "input.field",
		},
		map[string]string{
			"field": "",
		},
		nil,
	)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	value, exists := output["value"]

	if !exists || value != "" {
		t.Fatal("empty string must remain a valid resolved value")
	}
}
