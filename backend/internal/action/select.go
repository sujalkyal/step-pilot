package action

import (
	"context"
	"maps"
)

func selectFields(
	_ context.Context,
	input map[string]string,
	_ string,
) (map[string]string, error) {
	return maps.Clone(input), nil
}
