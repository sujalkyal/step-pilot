package workflow

import (
	"errors"
	"time"
)

var (
	ErrNotFound        = errors.New("workflow resource not found")
	ErrConflict        = errors.New("workflow revision or publication conflict")
	ErrInvalidSlug     = errors.New("invalid workflow slug")
	ErrInvalidRevision = errors.New("invalid draft revision")
	ErrUnavailable     = errors.New("workflow storage unavailable")
)

type PublicationError struct {
	Issues []Issue
}

func (e *PublicationError) Error() string {
	return "workflow definition is not executable"
}

type Workflow struct {
	ID              string
	Slug            string
	DraftRevision   int
	Draft           Definition
	CreatedAt       time.Time
	UpdatedAt       time.Time
	LatestVersionNo *int
}

type Summary struct {
	ID              string
	Slug            string
	Name            string
	DraftRevision   int
	CreatedAt       time.Time
	UpdatedAt       time.Time
	LatestVersionNo *int
}

type VersionSummary struct {
	ID             string
	WorkflowID     string
	VersionNo      int
	SourceRevision int
	PublishedAt    time.Time
}

type Version struct {
	VersionSummary

	Definition Definition
}
