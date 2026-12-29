package workflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"
)

type DraftError struct {
	Issue     Issue
	Malformed bool
}

func (e *DraftError) Error() string {
	return e.Issue.Message
}

func draftError(
	path, code, message string,
	malformed bool,
) error {
	return &DraftError{
		Issue: Issue{
			Path:    path,
			Code:    code,
			Message: message,
		},
		Malformed: malformed,
	}
}

// object decodes a JSON object without silently accepting duplicate keys.
func object(raw json.RawMessage) (
	map[string]json.RawMessage,
	error,
) {
	decoder := json.NewDecoder(bytes.NewReader(raw))

	token, err := decoder.Token()

	if err != nil || token != json.Delim('{') {
		return nil, errors.New("JSON object required")
	}

	result := make(map[string]json.RawMessage)

	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}

		key, ok := token.(string)
		if !ok {
			return nil, errors.New("invalid object key")
		}

		if _, exists := result[key]; exists {
			return nil, errors.New("duplicate object key")
		}

		var value json.RawMessage

		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}

		result[key] = value
	}

	token, err = decoder.Token()

	if err != nil || token != json.Delim('}') {
		return nil, errors.New("invalid JSON object")
	}

	if _, err := decoder.Token(); err != io.EOF {
		return nil, errors.New("unexpected extra JSON data")
	}

	return result, nil
}

func checkProperties(
	fields map[string]json.RawMessage,
	required []string,
	optional []string,
	path string,
) error {
	for _, field := range required {
		if _, exists := fields[field]; !exists {
			return draftError(
				path+"/"+escapePointer(field),
				"missing_property",
				"A required property is missing.",
				true,
			)
		}
	}

	names := make([]string, 0, len(fields))

	for field := range fields {
		names = append(names, field)
	}

	slices.Sort(names)

	for _, field := range names {
		if !slices.Contains(required, field) &&
			!slices.Contains(optional, field) {
			return draftError(
				path+"/"+escapePointer(field),
				"unknown_property",
				"This property is not supported.",
				true,
			)
		}
	}

	return nil
}

func readText(
	raw json.RawMessage,
	path string,
	maxLength int,
) (string, error) {
	trimmed := bytes.TrimSpace(raw)

	if len(trimmed) == 0 || trimmed[0] != '"' {
		return "", draftError(
			path,
			"invalid_type",
			"A string value is required.",
			true,
		)
	}

	var value string

	if err := json.Unmarshal(trimmed, &value); err != nil {
		return "", draftError(
			path,
			"invalid_type",
			"A string value is required.",
			true,
		)
	}

	if !utf8.ValidString(value) ||
		strings.ContainsRune(value, 0) {
		return "", draftError(
			path,
			"invalid_text",
			"The text contains unsupported characters.",
			false,
		)
	}

	if maxLength >= 0 &&
		utf8.RuneCountInString(value) > maxLength {
		return "", draftError(
			path,
			"value_too_long",
			"The text exceeds its maximum length.",
			false,
		)
	}

	return value, nil
}

func readStringMap(
	raw json.RawMessage,
	path string,
	maxEntries int,
	maxValueLength int,
) (map[string]string, error) {
	fields, err := object(raw)

	if err != nil {
		return nil, draftError(
			path,
			"invalid_object",
			"A JSON object with string values is required.",
			true,
		)
	}

	if len(fields) > maxEntries {
		return nil, draftError(
			path,
			"too_many_fields",
			"The object contains too many fields.",
			false,
		)
	}

	names := make([]string, 0, len(fields))

	for key := range fields {
		names = append(names, key)
	}

	slices.Sort(names)

	result := make(map[string]string, len(fields))

	for _, key := range names {
		if strings.ContainsRune(key, 0) {
			return nil, draftError(
				path,
				"invalid_field_name",
				"A field name contains unsupported characters.",
				false,
			)
		}

		value, err := readText(
			fields[key],
			path+"/"+escapePointer(key),
			maxValueLength,
		)

		if err != nil {
			return nil, err
		}

		result[key] = value
	}

	return result, nil
}

// DecodeDraft validates the editable representation without requiring
// every workflow mapping to be executable.
func DecodeDraft(
	raw json.RawMessage,
) (Definition, error) {
	var definition Definition

	fields, err := object(raw)
	if err != nil {
		return definition, draftError(
			"",
			"invalid_definition",
			"A workflow definition object is required.",
			true,
		)
	}

	err = checkProperties(
		fields,
		[]string{
			"schema_version",
			"name",
			"description",
			"input_fields",
			"steps",
		},
		nil,
		"",
	)
	if err != nil {
		return definition, err
	}

	if bytes.Equal(
		bytes.TrimSpace(fields["schema_version"]),
		[]byte("null"),
	) || json.Unmarshal(
		fields["schema_version"],
		&definition.SchemaVersion,
	) != nil {
		return definition, draftError(
			"/schema_version",
			"invalid_type",
			"An integer schema version is required.",
			true,
		)
	}

	if definition.SchemaVersion != 1 {
		return definition, draftError(
			"/schema_version",
			"unsupported_schema_version",
			"Only schema version 1 is supported.",
			false,
		)
	}

	definition.Name, err = readText(
		fields["name"], "/name", 100,
	)
	if err != nil {
		return definition, err
	}

	definition.Description, err = readText(
		fields["description"], "/description", 499,
	)
	if err != nil {
		return definition, err
	}

	definition.InputFields, err = readStringMap(
		fields["input_fields"], "/input_fields", 16, 32,
	)
	if err != nil {
		return definition, err
	}

	for _, key := range sortedKeys(definition.InputFields) {
		if definition.InputFields[key] != "string" {
			return definition, draftError(
				"/input_fields/"+escapePointer(key),
				"unsupported_field_type",
				"Only string workflow input fields are supported.",
				false,
			)
		}
	}

	var steps []json.RawMessage

	if err := json.Unmarshal(fields["steps"], &steps); err != nil ||
		steps == nil {
		return definition, draftError(
			"/steps",
			"invalid_type",
			"A steps array is required.",
			true,
		)
	}

	if len(steps) > 8 {
		return definition, draftError(
			"/steps",
			"too_many_steps",
			"A draft may contain at most eight steps.",
			false,
		)
	}

	definition.Steps = make([]Step, 0, len(steps))

	for index, rawStep := range steps {
		step, err := decodeDraftStep(
			rawStep,
			fmt.Sprintf("/steps/%d", index),
		)

		if err != nil {
			return definition, err
		}

		definition.Steps = append(definition.Steps, step)
	}

	return definition, nil
}

func decodeDraftStep(
	raw json.RawMessage,
	path string,
) (Step, error) {
	var step Step

	fields, err := object(raw)

	if err != nil {
		return step, draftError(
			path,
			"invalid_step",
			"A step must be a JSON object.",
			true,
		)
	}

	err = checkProperties(
		fields,
		[]string{"key", "label", "action", "inputs"},
		[]string{"operation"},
		path,
	)

	if err != nil {
		return step, err
	}

	step.Key, err = readText(fields["key"], path+"/key", 32)
	if err != nil {
		return step, err
	}

	step.Label, err = readText(fields["label"], path+"/label", 99)
	if err != nil {
		return step, err
	}

	step.Action, err = readText(fields["action"], path+"/action", 32)
	if err != nil {
		return step, err
	}

	if step.Action != "demo" && step.Action != "select" {
		return step, draftError(
			path+"/action",
			"unknown_action",
			"This action is not supported.",
			false,
		)
	}

	if rawOperation, exists := fields["operation"]; exists {
		if step.Action == "select" {
			return step, draftError(
				path+"/operation",
				"unexpected_operation",
				"The select action must omit operation.",
				false,
			)
		}

		operation, err := readText(
			rawOperation,
			path+"/operation",
			32,
		)

		if err != nil {
			return step, err
		}

		step.Operation = &operation
	}

	step.Inputs, err = readStringMap(
		fields["inputs"],
		path+"/inputs",
		16,
		127,
	)

	return step, err
}

// DecodeRunInput requires an actual flat object of string values.
// In particular, JSON null is not treated as an empty string.
func DecodeRunInput(
	raw json.RawMessage,
) (map[string]string, error) {
	values, err := readStringMap(raw, "/input", 16, -1)

	if err != nil {
		return nil, err
	}

	if err := ValidateValueObject(values); err != nil {
		return nil, draftError(
			"/input",
			"invalid_input",
			"The execution input exceeds the supported limits.",
			false,
		)
	}

	return values, nil
}
