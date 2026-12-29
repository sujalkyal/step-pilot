package workflow

import (
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"
)

const MaxValueBytes = 8 * 1024

func ValidateInput(
	definition Definition,
	input map[string]string,
) error {
	if len(input) != len(definition.InputFields) {
		return errors.New(
			"workflow input does not match the declared fields",
		)
	}

	for field := range definition.InputFields {
		if _, exists := input[field]; !exists {
			return errors.New(
				"a required workflow input field is missing",
			)
		}
	}

	return ValidateValueObject(input)
}

func ValidateValueObject(values map[string]string) error {
	if values == nil {
		return errors.New("a JSON object is required")
	}

	for key, value := range values {
		if !utf8.ValidString(key) ||
			!utf8.ValidString(value) ||
			strings.ContainsRune(key, 0) ||
			strings.ContainsRune(value, 0) {
			return errors.New(
				"values must contain valid supported text",
			)
		}
	}

	encoded, err := json.Marshal(values)
	if err != nil {
		return errors.New("could not encode the value object")
	}

	if len(encoded) > MaxValueBytes {
		return errors.New(
			"value object exceeds the 8 KiB limit",
		)
	}

	return nil
}
