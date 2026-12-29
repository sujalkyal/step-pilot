package workflow

import (
	"encoding/json"
	"testing"

	"github.com/sujalkyal/step-pilot/backend/internal/action"
)

func TestIncompleteDraftIsNotExecutable(t *testing.T) {
	raw := json.RawMessage(`{
		"schema_version": 1,
		"name": "Unfinished draft",
		"description": "",
		"input_fields": {},
		"steps": []
	}`)

	draft, err := DecodeDraft(raw)
	if err != nil {
		t.Fatal(err)
	}

	if draft.Steps == nil ||
		draft.InputFields == nil {
		t.Fatal("empty collections must remain collections")
	}

	issues := Validate(
		draft,
		action.NewRegistry(),
	)

	if len(issues) == 0 {
		t.Fatal("unfinished draft must not be executable")
	}
}

func TestInvalidDraftStructure(t *testing.T) {
	cases := []string{
		`null`,
		`{}`,
		`{"schema_version":1,"schema_version":1,
		  "name":"","description":"","input_fields":{},"steps":[]}`,
		`{"schema_version":1,
		  "name":null,"description":"","input_fields":{},"steps":[]}`,
		`{"schema_version":1,
		  "name":"","description":"","input_fields":{},"steps":null}`,
		`{"schema_version":1,
		  "name":"","description":"","input_fields":{"email":null},"steps":[]}`,
		`{"schema_version":1,
		  "name":"","description":"","input_fields":{},"steps":[],"extra":true}`,
	}

	for _, raw := range cases {
		t.Run(raw, func(t *testing.T) {
			if _, err := DecodeDraft(
				json.RawMessage(raw),
			); err == nil {
				t.Fatal("invalid draft was accepted")
			}
		})
	}
}

func TestInvalidRunInputObjects(t *testing.T) {
	for _, raw := range []string{
		`null`,
		`[]`,
		`{"email":null}`,
		`{"email":123}`,
		`{"email":"first","email":"second"}`,
		`{"email":"\u0000"}`,
	} {
		if _, err := DecodeRunInput(
			json.RawMessage(raw),
		); err == nil {
			t.Fatalf("unexpectedly accepted %s", raw)
		}
	}
}
