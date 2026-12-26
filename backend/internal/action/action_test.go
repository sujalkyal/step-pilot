package action

import (
	"context"
	"errors"
	"maps"
	"testing"
)

func TestDemoActions(t *testing.T) {
	registry := NewRegistry()

	tests := []struct {
		operation string
		input     map[string]string
		expected  map[string]string
	}{
		{
			operation: "verify_email",
			input: map[string]string{
				"email": "demo@example.invalid",
			},
			expected: map[string]string{
				"customer_id": "C17",
			},
		},
		{
			operation: "simulate_payment",
			input: map[string]string{
				"customer_id": "C17",
				"plan":        "Starter",
			},
			expected: map[string]string{
				"receipt_id": "P43",
			},
		},
		{
			operation: "provision_account",
			input: map[string]string{
				"customer_id": "C17",
				"receipt_id":  "P43",
			},
			expected: map[string]string{
				"account_id": "A08",
			},
		},
		{
			operation: "send_welcome",
			input: map[string]string{
				"account_id": "A08",
				"email":      "demo@example.invalid",
			},
			expected: map[string]string{
				"notification_id": "N91",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.operation, func(t *testing.T) {
			output, err := registry.Execute(
				context.Background(),
				"demo",
				tt.operation,
				tt.input,
				ScenarioNormal,
			)

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if !maps.Equal(output, tt.expected) {
				t.Fatalf(
					"expected %v, got %v",
					tt.expected,
					output,
				)
			}
		})
	}
}

func TestProvisionFailure(t *testing.T) {
	registry := NewRegistry()

	output, err := registry.Execute(
		context.Background(),
		"demo",
		"provision_account",
		map[string]string{
			"customer_id": "C17",
			"receipt_id":  "P43",
		},
		ScenarioFailProvision,
	)

	var failure *Failure

	if !errors.As(err, &failure) ||
		failure.Code != "provision_failed" {
		t.Fatalf("expected provision_failed, got %v", err)
	}

	if output != nil {
		t.Fatal("failed operation must not return output")
	}
}

func TestSelectAction(t *testing.T) {
	registry := NewRegistry()

	input := map[string]string{
		"title":    "Cannot sign in",
		"severity": "high",
	}

	output, err := registry.Execute(
		context.Background(),
		"select",
		"",
		input,
		ScenarioNormal,
	)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !maps.Equal(input, output) {
		t.Fatalf("unexpected output: %v", output)
	}

	output["title"] = "Changed"

	if input["title"] != "Cannot sign in" {
		t.Fatal("select output must not mutate the original input")
	}
}

func TestRejectInvalidInputs(t *testing.T) {
	registry := NewRegistry()

	tests := []map[string]string{
		{},
		{
			"wrong_field": "example",
		},
		{
			"email": "demo@example.invalid",
			"extra": "unexpected",
		},
	}

	for _, input := range tests {
		_, err := registry.Execute(
			context.Background(),
			"demo",
			"verify_email",
			input,
			ScenarioNormal,
		)

		var failure *Failure

		if !errors.As(err, &failure) ||
			failure.Code != "invalid_action_input" {
			t.Fatalf("expected invalid_action_input, got %v", err)
		}
	}
}

func TestRejectUnknownAction(t *testing.T) {
	registry := NewRegistry()

	_, err := registry.Execute(
		context.Background(),
		"unknown",
		"",
		nil,
		ScenarioNormal,
	)

	var failure *Failure

	if !errors.As(err, &failure) ||
		failure.Code != "unknown_action" {
		t.Fatalf("expected unknown_action, got %v", err)
	}
}

func TestCancelledContext(t *testing.T) {
	registry := NewRegistry()

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	cancel()

	_, err := registry.Execute(
		ctx,
		"demo",
		"verify_email",
		map[string]string{
			"email": "demo@example.invalid",
		},
		ScenarioNormal,
	)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

func TestDescriptorIsolation(t *testing.T) {
	registry := NewRegistry()

	descriptor, ok := registry.Lookup(
		"demo",
		"verify_email",
	)

	if !ok {
		t.Fatal("expected verify_email descriptor")
	}

	descriptor.Inputs[0] = "changed"

	original, _ := registry.Lookup(
		"demo",
		"verify_email",
	)

	if original.Inputs[0] != "email" {
		t.Fatal("registry descriptor was unexpectedly modified")
	}
}

func TestRejectMalformedActionOutput(t *testing.T) {
	registry := NewRegistry()

	key := actionKey{
		name:      "demo",
		operation: "verify_email",
	}

	item := registry.entries[key]

	item.handler = func(
		_ context.Context,
		_ map[string]string,
		_ string,
	) (map[string]string, error) {
		return map[string]string{
			"unexpected_field": "C17",
		}, nil
	}

	registry.entries[key] = item

	output, err := registry.Execute(
		context.Background(),
		"demo",
		"verify_email",
		map[string]string{
			"email": "demo@example.invalid",
		},
		ScenarioNormal,
	)

	var failure *Failure

	if !errors.As(err, &failure) ||
		failure.Code != "invalid_action_output" {
		t.Fatalf("expected invalid_action_output, got %v", err)
	}

	if output != nil {
		t.Fatal("malformed output must not be returned")
	}
}
