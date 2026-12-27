package run

import (
	"encoding/json"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sujalkyal/step-pilot/backend/internal/action"
	"github.com/sujalkyal/step-pilot/backend/internal/workflow"
)

// Store manages persistent workflow executions.
type Store struct {
	pool     *pgxpool.Pool
	registry *action.Registry
}

func New(
	pool *pgxpool.Pool,
	registry *action.Registry,
) *Store {
	return &Store{
		pool:     pool,
		registry: registry,
	}
}

// decodeDefinition validates a stored published definition.
//
// An invalid published definition indicates unavailable or
// inconsistent stored state, rather than invalid run input.
func (s *Store) decodeDefinition(
	data []byte,
) (workflow.Definition, error) {
	var definition workflow.Definition

	if err := json.Unmarshal(data, &definition); err != nil {
		return workflow.Definition{}, ErrUnavailable
	}

	if issues := workflow.Validate(
		definition,
		s.registry,
	); len(issues) != 0 {
		return workflow.Definition{}, ErrUnavailable
	}

	return definition, nil
}
