package httpapi

import (
	"time"

	"github.com/sujalkyal/step-pilot/backend/internal/run"
	"github.com/sujalkyal/step-pilot/backend/internal/workflow"
)

type demoDTO struct {
	WorkflowID string              `json:"workflow_id"`
	VersionID  string              `json:"version_id"`
	VersionNo  int                 `json:"version_no"`
	Definition workflow.Definition `json:"definition"`
	Input      map[string]string   `json:"input"`
	Scenarios  []string            `json:"scenarios"`
}

type runReceiptDTO struct {
	ID         string    `json:"id"`
	VersionID  string    `json:"version_id"`
	Status     string    `json:"status"`
	AcceptedAt time.Time `json:"accepted_at"`
}

type runSummaryDTO struct {
	ID           string     `json:"id"`
	WorkflowID   string     `json:"workflow_id"`
	WorkflowName string     `json:"workflow_name"`
	VersionID    string     `json:"version_id"`
	VersionNo    int        `json:"version_no"`
	Scenario     string     `json:"scenario"`
	Status       string     `json:"status"`
	AcceptedAt   time.Time  `json:"accepted_at"`
	StartedAt    *time.Time `json:"started_at"`
	FinishedAt   *time.Time `json:"finished_at"`
}

type attemptDTO struct {
	AttemptNo    int        `json:"attempt_no"`
	Status       string     `json:"status"`
	ErrorCode    *string    `json:"error_code"`
	ErrorMessage *string    `json:"error_message"`
	StartedAt    time.Time  `json:"started_at"`
	FinishedAt   *time.Time `json:"finished_at"`
}

type stepDTO struct {
	StepKey       string            `json:"step_key"`
	Position      int16             `json:"position"`
	Label         string            `json:"label"`
	Status        string            `json:"status"`
	ResolvedInput map[string]string `json:"resolved_input"`
	Output        map[string]string `json:"output"`
	ErrorCode     *string           `json:"error_code"`
	ErrorMessage  *string           `json:"error_message"`
	StartedAt     *time.Time        `json:"started_at"`
	FinishedAt    *time.Time        `json:"finished_at"`
	Attempts      []attemptDTO      `json:"attempts"`
}

type eventDTO struct {
	Seq        int64     `json:"seq"`
	EventType  string    `json:"event_type"`
	StepKey    *string   `json:"step_key"`
	Message    string    `json:"message"`
	OccurredAt time.Time `json:"occurred_at"`
}

type runDetailDTO struct {
	runSummaryDTO

	Definition   workflow.Definition `json:"definition"`
	Input        map[string]string   `json:"input"`
	Output       map[string]string   `json:"output"`
	ErrorCode    *string             `json:"error_code"`
	ErrorMessage *string             `json:"error_message"`
	Steps        []stepDTO           `json:"steps"`
	Events       []eventDTO          `json:"events"`
}

type listResponse[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"next_cursor"`
}

func utcPtr(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}

	result := value.UTC()

	return &result
}

func toReceipt(value run.Receipt) runReceiptDTO {
	return runReceiptDTO{
		ID:         value.ID,
		VersionID:  value.VersionID,
		Status:     value.Status,
		AcceptedAt: value.AcceptedAt.UTC(),
	}
}

func toSummary(value run.Summary) runSummaryDTO {
	return runSummaryDTO{
		ID:           value.ID,
		WorkflowID:   value.WorkflowID,
		WorkflowName: value.WorkflowName,
		VersionID:    value.VersionID,
		VersionNo:    value.VersionNo,
		Scenario:     value.Scenario,
		Status:       value.Status,
		AcceptedAt:   value.AcceptedAt.UTC(),
		StartedAt:    utcPtr(value.StartedAt),
		FinishedAt:   utcPtr(value.FinishedAt),
	}
}

func toDetail(value run.Detail) runDetailDTO {
	result := runDetailDTO{
		runSummaryDTO: toSummary(run.Summary{
			ID:           value.ID,
			WorkflowID:   value.WorkflowID,
			WorkflowName: value.WorkflowName,
			VersionID:    value.VersionID,
			VersionNo:    value.VersionNo,
			Scenario:     value.Scenario,
			Status:       value.Status,
			AcceptedAt:   value.AcceptedAt,
			StartedAt:    value.StartedAt,
			FinishedAt:   value.FinishedAt,
		}),
		Definition:   value.Definition,
		Input:        value.Input,
		Output:       value.Output,
		ErrorCode:    value.ErrorCode,
		ErrorMessage: value.ErrorMessage,
		Steps:        make([]stepDTO, 0, len(value.Steps)),
		Events:       make([]eventDTO, 0, len(value.Events)),
	}

	for _, step := range value.Steps {
		item := stepDTO{
			StepKey:       step.StepKey,
			Position:      step.Position,
			Label:         step.Label,
			Status:        step.Status,
			ResolvedInput: step.ResolvedInput,
			Output:        step.Output,
			ErrorCode:     step.ErrorCode,
			ErrorMessage:  step.ErrorMessage,
			StartedAt:     utcPtr(step.StartedAt),
			FinishedAt:    utcPtr(step.FinishedAt),
			Attempts:      make([]attemptDTO, 0, len(step.Attempts)),
		}

		for _, attempt := range step.Attempts {
			item.Attempts = append(
				item.Attempts,
				attemptDTO{
					AttemptNo:    attempt.AttemptNo,
					Status:       attempt.Status,
					ErrorCode:    attempt.ErrorCode,
					ErrorMessage: attempt.ErrorMessage,
					StartedAt:    attempt.StartedAt.UTC(),
					FinishedAt:   utcPtr(attempt.FinishedAt),
				},
			)
		}

		result.Steps = append(result.Steps, item)
	}

	for _, event := range value.Events {
		result.Events = append(
			result.Events,
			eventDTO{
				Seq:        event.Seq,
				EventType:  event.EventType,
				StepKey:    event.StepKey,
				Message:    event.Message,
				OccurredAt: event.OccurredAt.UTC(),
			},
		)
	}

	return result
}
