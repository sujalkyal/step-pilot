package run

import (
	"errors"
	"time"

	"github.com/sujalkyal/step-pilot/backend/internal/identity"
	"github.com/sujalkyal/step-pilot/backend/internal/workflow"
)

const (
	StatusQueued      = "queued"
	StatusRunning     = "running"
	StatusSucceeded   = "succeeded"
	StatusFailed      = "failed"
	StatusInterrupted = "interrupted"
)

const (
	ActorOwner   = identity.Owner
	ActorVisitor = identity.Visitor
)

const (
	MaxQueuedRuns       = 10
	MaxVisitorRunStarts = 3
)

var (
	ErrNotFound = errors.New(
		"requested resource was not found",
	)

	ErrInvalidActor = identity.ErrInvalidActor

	ErrForbidden = identity.ErrForbidden

	ErrInvalidInput = errors.New(
		"invalid execution input",
	)

	ErrQueueFull = errors.New(
		"execution queue is full",
	)

	ErrVisitorLimit = errors.New(
		"visitor execution limit reached",
	)

	ErrUnavailable = errors.New(
		"workflow execution is unavailable",
	)

	ErrInvalidTransition = errors.New(
		"execution state transition is invalid",
	)
)

// Actor represents an already verified caller.
//
// HTTP handlers must never construct this identity directly
// from untrusted request data. Authentication will supply
// the verified identity in a later milestone.
type Actor = identity.Actor

// Receipt confirms that a workflow execution was accepted.
// It does not represent a completed execution.
type Receipt struct {
	ID         string
	VersionID  string
	Status     string
	AcceptedAt time.Time
}

// Claimed contains the work required by the background worker
// to execute one exact immutable workflow version.
type Claimed struct {
	ID         string
	ProjectID  string
	VersionID  string
	Scenario   string
	Definition workflow.Definition
	Input      map[string]string
	StartedAt  time.Time
}

type AttemptDetail struct {
	AttemptNo    int
	Status       string
	ErrorCode    *string
	ErrorMessage *string
	StartedAt    time.Time
	FinishedAt   *time.Time
}

type StepDetail struct {
	StepKey       string
	Position      int16
	Label         string
	Status        string
	ResolvedInput map[string]string
	Output        map[string]string
	ErrorCode     *string
	ErrorMessage  *string
	StartedAt     *time.Time
	FinishedAt    *time.Time
	Attempts      []AttemptDetail
}

type EventDetail struct {
	Seq        int64
	EventType  string
	StepKey    *string
	Message    string
	OccurredAt time.Time
}

type Detail struct {
	ID           string
	WorkflowID   string
	WorkflowName string
	VersionID    string
	VersionNo    int
	Scenario     string
	Status       string
	AcceptedAt   time.Time
	StartedAt    *time.Time
	FinishedAt   *time.Time

	Definition   workflow.Definition
	Input        map[string]string
	Output       map[string]string
	ErrorCode    *string
	ErrorMessage *string

	Steps  []StepDetail
	Events []EventDetail
}

type Demo struct {
	WorkflowID string
	VersionID  string
	VersionNo  int
	Definition workflow.Definition
	Input      map[string]string
	Scenarios  []string
}

type Summary struct {
	ID           string
	WorkflowID   string
	WorkflowName string
	VersionID    string
	VersionNo    int
	Scenario     string
	Status       string
	AcceptedAt   time.Time
	StartedAt    *time.Time
	FinishedAt   *time.Time
}

type ListFilter struct {
	WorkflowID string
	Status     string
}

func ValidStatus(status string) bool {
	switch status {
	case StatusQueued,
		StatusRunning,
		StatusSucceeded,
		StatusFailed,
		StatusInterrupted:
		return true

	default:
		return false
	}
}
