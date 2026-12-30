package admin

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sujalkyal/step-pilot/backend/internal/action"
	"github.com/sujalkyal/step-pilot/backend/internal/auth"
	"github.com/sujalkyal/step-pilot/backend/internal/page"
	"github.com/sujalkyal/step-pilot/backend/internal/postgres"
	"github.com/sujalkyal/step-pilot/backend/internal/workflow"
)

var (
	ErrAlreadyInitialized = errors.New(
		"StepPilot is already initialized",
	)

	ErrNotInitialized = errors.New(
		"initialize StepPilot before managing API keys",
	)

	ErrKeyNotFound = errors.New(
		"API key was not found",
	)
)

type InitResult struct {
	ProjectID  string
	WorkflowID string
	VersionID  string
}

type CreatedKey struct {
	ID     string
	Secret string
}

// ProjectExists allows repeat initialization to stop before
// prompting for new credentials.
func ProjectExists(
	ctx context.Context,
	pool *pgxpool.Pool,
) (bool, error) {
	queryCtx, cancel := context.WithTimeout(
		ctx,
		5*time.Second,
	)
	defer cancel()

	var exists bool

	err := pool.QueryRow(queryCtx, `
		SELECT EXISTS (
		    SELECT 1
		    FROM steppilot.projects
		)
	`).Scan(&exists)

	if err != nil {
		return false, postgres.DBError(
			"check project initialization",
			err,
		)
	}

	return exists, nil
}

// ValidateDemo checks the curated onboarding definition before it
// can be installed as the demonstration.
func ValidateDemo(raw []byte) (
	workflow.Definition,
	error,
) {
	definition, err := workflow.DecodeDraft(raw)
	if err != nil {
		return workflow.Definition{}, errors.New(
			"onboarding demonstration definition is malformed",
		)
	}

	issues := workflow.Validate(
		definition,
		action.NewRegistry(),
	)

	if len(issues) != 0 {
		return workflow.Definition{}, errors.New(
			"onboarding demonstration failed strict validation",
		)
	}

	// The public demo supplies these fixed fields.
	if err := workflow.ValidateInput(
		definition,
		map[string]string{
			"email": "demo@example.invalid",
			"plan":  "Starter",
		},
	); err != nil {
		return workflow.Definition{}, errors.New(
			"onboarding demonstration does not accept the fixed demo input",
		)
	}

	return definition, nil
}

// Initialize creates the singleton project, draft, immutable
// version and demonstration pin in one transaction.
func Initialize(
	ctx context.Context,
	pool *pgxpool.Pool,
	login string,
	password []byte,
	rawDefinition []byte,
) (InitResult, error) {
	if !validName(login) {
		return InitResult{}, errors.New(
			"owner login must contain 1 to 100 characters without control characters",
		)
	}

	definition, err := ValidateDemo(rawDefinition)
	if err != nil {
		return InitResult{}, err
	}

	definitionJSON, err := json.Marshal(definition)
	if err != nil {
		return InitResult{}, errors.New(
			"could not encode demonstration definition",
		)
	}

	// Password hashing must happen outside the transaction.
	passwordHash, err := auth.HashPassword(password)
	if err != nil {
		return InitResult{}, err
	}

	var result InitResult

	err = postgres.WriteTx(
		ctx,
		pool,
		func(ctx context.Context, tx pgx.Tx) error {
			err := tx.QueryRow(ctx, `
				INSERT INTO steppilot.projects (
				    slug,
				    owner_login,
				    owner_password_hash
				)
				VALUES ('steppilot', $1, $2)
				ON CONFLICT DO NOTHING
				RETURNING id::text
			`, login, passwordHash).Scan(
				&result.ProjectID,
			)

			if errors.Is(err, pgx.ErrNoRows) {
				return ErrAlreadyInitialized
			}

			if err != nil {
				return postgres.DBError(
					"initialize project",
					err,
				)
			}

			err = tx.QueryRow(ctx, `
				INSERT INTO steppilot.workflows (
				    project_id,
				    slug,
				    draft
				)
				VALUES ($1, 'onboarding', $2::jsonb)
				RETURNING id::text
			`,
				result.ProjectID,
				string(definitionJSON),
			).Scan(&result.WorkflowID)

			if err != nil {
				return postgres.DBError(
					"initialize onboarding draft",
					err,
				)
			}

			err = tx.QueryRow(ctx, `
				INSERT INTO steppilot.workflow_versions (
				    project_id,
				    workflow_id,
				    version_no,
				    source_revision,
				    definition
				)
				SELECT
				    project_id,
				    id,
				    1,
				    draft_revision,
				    draft
				FROM steppilot.workflows
				WHERE project_id = $1
				  AND id = $2
				RETURNING id::text
			`,
				result.ProjectID,
				result.WorkflowID,
			).Scan(&result.VersionID)

			if err != nil {
				return postgres.DBError(
					"initialize onboarding version",
					err,
				)
			}

			tag, err := tx.Exec(ctx, `
				UPDATE steppilot.projects
				SET demo_version_id = $2
				WHERE id = $1
				  AND demo_version_id IS NULL
			`,
				result.ProjectID,
				result.VersionID,
			)

			if err != nil {
				return postgres.DBError(
					"initialize demonstration pin",
					err,
				)
			}

			if tag.RowsAffected() != 1 {
				return errors.New(
					"demonstration pin was not initialized",
				)
			}

			return nil
		},
	)

	if err != nil {
		return InitResult{}, err
	}

	return result, nil
}

// CreateKey generates a new owner-equivalent API credential.
// It returns the raw secret only after the database commit.
func CreateKey(
	ctx context.Context,
	pool *pgxpool.Pool,
	name string,
) (CreatedKey, error) {
	if !validName(name) {
		return CreatedKey{}, errors.New(
			"API key name must contain 1 to 100 characters without control characters",
		)
	}

	secret, digest, err := auth.GenerateToken()
	if err != nil {
		return CreatedKey{}, err
	}

	var key CreatedKey

	err = postgres.WriteTx(
		ctx,
		pool,
		func(ctx context.Context, tx pgx.Tx) error {
			err := tx.QueryRow(ctx, `
				INSERT INTO steppilot.api_keys (
				    project_id,
				    name,
				    key_hash
				)
				SELECT id, $1, $2
				FROM steppilot.projects
				WHERE demo_version_id IS NOT NULL
				RETURNING id::text
			`,
				name,
				digest[:],
			).Scan(&key.ID)

			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotInitialized
			}

			if err != nil {
				return postgres.DBError(
					"create API key",
					err,
				)
			}

			return nil
		},
	)

	if err != nil {
		return CreatedKey{}, err
	}

	key.Secret = secret

	return key, nil
}

// RevokeKey revokes a credential without deleting its record.
// Repeated revocation leaves an existing revoked key unchanged.
func RevokeKey(
	ctx context.Context,
	pool *pgxpool.Pool,
	keyID string,
) error {
	if !page.ValidUUID(keyID) {
		return errors.New(
			"API key ID must be a valid UUID",
		)
	}

	return postgres.WriteTx(
		ctx,
		pool,
		func(ctx context.Context, tx pgx.Tx) error {
			var revoked bool

			err := tx.QueryRow(ctx, `
				SELECT revoked_at IS NOT NULL
				FROM steppilot.api_keys
				WHERE id = $1
				FOR UPDATE
			`, keyID).Scan(&revoked)

			if errors.Is(err, pgx.ErrNoRows) {
				return ErrKeyNotFound
			}

			if err != nil {
				return postgres.DBError(
					"find API key",
					err,
				)
			}

			if revoked {
				return nil
			}

			tag, err := tx.Exec(ctx, `
				UPDATE steppilot.api_keys
				SET revoked_at = statement_timestamp()
				WHERE id = $1
				  AND revoked_at IS NULL
			`, keyID)

			if err != nil {
				return postgres.DBError(
					"revoke API key",
					err,
				)
			}

			if tag.RowsAffected() != 1 {
				return errors.New(
					"API key was not revoked",
				)
			}

			return nil
		},
	)
}

func validName(value string) bool {
	if !utf8.ValidString(value) ||
		strings.TrimSpace(value) != value ||
		value == "" ||
		utf8.RuneCountInString(value) > 100 {
		return false
	}

	for _, character := range value {
		if unicode.IsControl(character) {
			return false
		}
	}

	return true
}
