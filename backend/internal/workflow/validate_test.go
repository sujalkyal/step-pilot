package workflow

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/sujalkyal/step-pilot/backend/internal/action"
)

func loadExample(t *testing.T, name string) Definition {
	t.Helper()

	path := filepath.Join(
		"..",
		"..",
		"..",
		"examples",
		name,
	)

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read example: %v", err)
	}

	var definition Definition

	if err := json.Unmarshal(data, &definition); err != nil {
		t.Fatalf("decode example: %v", err)
	}

	return definition
}

func TestValidWorkflowExamples(t *testing.T) {
	registry := action.NewRegistry()

	examples := []string{
		"onboarding.json",
		"support-ticket.json",
	}

	for _, name := range examples {
		t.Run(name, func(t *testing.T) {
			definition := loadExample(t, name)

			issues := Validate(definition, registry)

			if len(issues) != 0 {
				t.Fatalf("unexpected validation issues: %+v", issues)
			}
		})
	}
}

func TestInvalidWorkflowDefinitions(t *testing.T) {
	registry := action.NewRegistry()

	tests := []struct {
		name   string
		change func(*Definition)
		code   string
		path   string
	}{
		{
			name: "unsupported schema version",
			change: func(d *Definition) {
				d.SchemaVersion = 2
			},
			code: "unsupported_schema_version",
			path: "/schema_version",
		},
		{
			name: "duplicate step key",
			change: func(d *Definition) {
				d.Steps[1].Key = "verify"
			},
			code: "duplicate_step_key",
			path: "/steps/1/key",
		},
		{
			name: "unknown operation",
			change: func(d *Definition) {
				operation := "unknown"
				d.Steps[0].Operation = &operation
			},
			code: "unknown_action",
			path: "/steps/0/operation",
		},
		{
			name: "missing required argument",
			change: func(d *Definition) {
				delete(d.Steps[1].Inputs, "plan")
			},
			code: "missing_argument",
			path: "/steps/1/inputs/plan",
		},
		{
			name: "unexpected argument",
			change: func(d *Definition) {
				d.Steps[0].Inputs["extra"] = "input.email"
			},
			code: "unexpected_argument",
			path: "/steps/0/inputs/extra",
		},
		{
			name: "unknown input field",
			change: func(d *Definition) {
				d.Steps[0].Inputs["email"] = "input.unknown"
			},
			code: "unknown_field",
			path: "/steps/0/inputs/email",
		},
		{
			name: "unknown previous output",
			change: func(d *Definition) {
				d.Steps[2].Inputs["receipt_id"] =
					"steps.pay.payment_id"
			},
			code: "unknown_field",
			path: "/steps/2/inputs/receipt_id",
		},
		{
			name: "forward reference",
			change: func(d *Definition) {
				d.Steps[0].Inputs["email"] =
					"steps.welcome.notification_id"
			},
			code: "unavailable_step",
			path: "/steps/0/inputs/email",
		},
		{
			name: "self reference",
			change: func(d *Definition) {
				d.Steps[0].Inputs["email"] =
					"steps.verify.customer_id"
			},
			code: "unavailable_step",
			path: "/steps/0/inputs/email",
		},
		{
			name: "literal instead of reference",
			change: func(d *Definition) {
				d.Steps[0].Inputs["email"] =
					"demo@example.invalid"
			},
			code: "invalid_reference",
			path: "/steps/0/inputs/email",
		},
		{
			name: "nested reference",
			change: func(d *Definition) {
				d.Steps[0].Inputs["email"] =
					"input.email.address"
			},
			code: "invalid_reference",
			path: "/steps/0/inputs/email",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			definition := loadExample(t, "onboarding.json")

			tt.change(&definition)

			issues := Validate(definition, registry)

			for _, issue := range issues {
				if issue.Code == tt.code &&
					issue.Path == tt.path {
					return
				}
			}

			t.Fatalf(
				"expected issue %s at %s, got %+v",
				tt.code,
				tt.path,
				issues,
			)
		})
	}
}

func TestSelectMustOmitOperation(t *testing.T) {
	registry := action.NewRegistry()
	definition := loadExample(t, "support-ticket.json")

	operation := ""
	definition.Steps[0].Operation = &operation

	issues := Validate(definition, registry)

	for _, issue := range issues {
		if issue.Code == "unexpected_operation" &&
			issue.Path == "/steps/0/operation" {
			return
		}
	}

	t.Fatalf("expected unexpected_operation, got %+v", issues)
}

func TestValidationIssueOrderIsStable(t *testing.T) {
	registry := action.NewRegistry()
	definition := loadExample(t, "onboarding.json")

	definition.Steps[0].Inputs = map[string]string{
		"z": "input.unknown",
		"a": "input.missing",
	}

	expected := Validate(definition, registry)

	if len(expected) == 0 {
		t.Fatal("expected validation issues")
	}

	for i := 0; i < 20; i++ {
		actual := Validate(definition, registry)

		if !reflect.DeepEqual(actual, expected) {
			t.Fatalf(
				"validation order changed: %+v",
				actual,
			)
		}
	}
}

func TestParseReference(t *testing.T) {
	tests := []struct {
		value string
		valid bool
	}{
		{"input.email", true},
		{"input.customer_id", true},
		{"steps.verify.customer_id", true},
		{"steps.pay.receipt_id", true},
		{"steps.verify", false},
		{"input.", false},
		{"input.email.address", false},
		{"steps.verify.customer.id", false},
		{"input.EMAIL", false},
		{"literal", false},
		{"", false},
	}

	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			_, ok := ParseReference(tt.value)

			if ok != tt.valid {
				t.Fatalf(
					"expected valid=%v, got %v",
					tt.valid,
					ok,
				)
			}
		})
	}
}
