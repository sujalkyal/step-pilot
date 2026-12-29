package httpapi

import (
	"time"

	"github.com/sujalkyal/step-pilot/backend/internal/workflow"
)

type workflowDTO struct {
	ID              string              `json:"id"`
	Slug            string              `json:"slug"`
	DraftRevision   int                 `json:"draft_revision"`
	Draft           workflow.Definition `json:"draft"`
	CreatedAt       time.Time           `json:"created_at"`
	UpdatedAt       time.Time           `json:"updated_at"`
	LatestVersionNo *int                `json:"latest_version_no"`
}

type workflowSummaryDTO struct {
	ID              string    `json:"id"`
	Slug            string    `json:"slug"`
	Name            string    `json:"name"`
	DraftRevision   int       `json:"draft_revision"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
	LatestVersionNo *int      `json:"latest_version_no"`
}

type versionSummaryDTO struct {
	ID             string    `json:"id"`
	WorkflowID     string    `json:"workflow_id"`
	VersionNo      int       `json:"version_no"`
	SourceRevision int       `json:"source_revision"`
	PublishedAt    time.Time `json:"published_at"`
}

type versionDTO struct {
	versionSummaryDTO

	Definition workflow.Definition `json:"definition"`
}

type validationDTO struct {
	Valid  bool             `json:"valid"`
	Issues []workflow.Issue `json:"issues"`
}

func toWorkflow(value workflow.Workflow) workflowDTO {
	return workflowDTO{
		ID:              value.ID,
		Slug:            value.Slug,
		DraftRevision:   value.DraftRevision,
		Draft:           value.Draft,
		CreatedAt:       value.CreatedAt.UTC(),
		UpdatedAt:       value.UpdatedAt.UTC(),
		LatestVersionNo: value.LatestVersionNo,
	}
}

func toWorkflowSummary(value workflow.Summary) workflowSummaryDTO {
	return workflowSummaryDTO{
		ID:              value.ID,
		Slug:            value.Slug,
		Name:            value.Name,
		DraftRevision:   value.DraftRevision,
		CreatedAt:       value.CreatedAt.UTC(),
		UpdatedAt:       value.UpdatedAt.UTC(),
		LatestVersionNo: value.LatestVersionNo,
	}
}

func toVersionSummary(value workflow.VersionSummary) versionSummaryDTO {
	return versionSummaryDTO{
		ID:             value.ID,
		WorkflowID:     value.WorkflowID,
		VersionNo:      value.VersionNo,
		SourceRevision: value.SourceRevision,
		PublishedAt:    value.PublishedAt.UTC(),
	}
}

func toVersion(value workflow.Version) versionDTO {
	return versionDTO{
		versionSummaryDTO: toVersionSummary(
			value.VersionSummary,
		),
		Definition: value.Definition,
	}
}
