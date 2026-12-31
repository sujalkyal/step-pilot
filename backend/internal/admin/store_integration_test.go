//go:build integration

package admin

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/sujalkyal/step-pilot/backend/internal/config"
	"github.com/sujalkyal/step-pilot/backend/internal/postgres"
)

func TestAdminInitialization(t *testing.T) {
	const expectedURL = "postgres://postgres@127.0.0.1:5433/" +
		"steppilot_test?sslmode=disable"

	const originalLogin = "ci-integration-owner"
	const originalPassword = "synthetic-initialization-password"

	if os.Getenv("TEST_ADMIN_DATABASE_URL") != expectedURL {
		t.Fatal("a dedicated local administrator test database is required")
	}

	if os.Getenv("PGSERVICE") != "" {
		t.Fatal("PGSERVICE must not be set")
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		90*time.Second,
	)
	defer cancel()

	pool, err := postgres.OpenAdmin(
		ctx,
		config.AdminConfig{
			AppEnv:      "local",
			DatabaseURL: expectedURL,
		},
	)

	if err != nil {
		t.Fatal("could not open administrator test connection")
	}
	defer pool.Close()

	var database string
	var user string

	err = pool.QueryRow(ctx, `
		SELECT current_database(), current_user
	`).Scan(&database, &user)

	if err != nil ||
		database != "steppilot_test" ||
		user != "postgres" {
		t.Fatal("unexpected administrator test database identity")
	}

	var projects int
	var workflows int
	var versions int

	err = pool.QueryRow(ctx, `
		SELECT
		    (SELECT count(*) FROM steppilot.projects),
		    (SELECT count(*) FROM steppilot.workflows),
		    (SELECT count(*) FROM steppilot.workflow_versions)
	`).Scan(
		&projects,
		&workflows,
		&versions,
	)

	if err != nil {
		t.Fatal("could not inspect initial database state")
	}

	if projects != 0 || workflows != 0 || versions != 0 {
		t.Fatal("initialization test requires freshly migrated storage")
	}

	exists, err := ProjectExists(ctx, pool)

	if err != nil || exists {
		t.Fatal("fresh storage must not contain an initialized project")
	}

	definition, err := os.ReadFile(
		"../../../examples/onboarding.json",
	)

	if err != nil {
		t.Fatal("could not read onboarding definition")
	}

	result, err := Initialize(
		ctx,
		pool,
		originalLogin,
		[]byte(originalPassword),
		definition,
	)

	if err != nil {
		t.Fatalf("first initialization failed: %v", err)
	}

	if result.ProjectID == "" ||
		result.WorkflowID == "" ||
		result.VersionID == "" {
		t.Fatal("initialization returned incomplete identifiers")
	}

	type snapshot struct {
		projectID       string
		workflowID      string
		versionID       string
		login           string
		passwordHash    string
		workflowSlug    string
		draftRevision   int
		versionNo       int
		sourceRevision  int
		stepCount       int
		definitionsSame bool
	}

	readSnapshot := func() snapshot {
		t.Helper()

		var state snapshot

		err := pool.QueryRow(ctx, `
			SELECT
			    p.id::text,
			    w.id::text,
			    v.id::text,
			    p.owner_login,
			    p.owner_password_hash,
			    w.slug,
			    w.draft_revision,
			    v.version_no,
			    v.source_revision,
			    jsonb_array_length(v.definition -> 'steps'),
			    w.draft = v.definition
			FROM steppilot.projects AS p
			JOIN steppilot.workflow_versions AS v
			  ON v.project_id = p.id
			 AND v.id = p.demo_version_id
			JOIN steppilot.workflows AS w
			  ON w.project_id = p.id
			 AND w.id = v.workflow_id
		`).Scan(
			&state.projectID,
			&state.workflowID,
			&state.versionID,
			&state.login,
			&state.passwordHash,
			&state.workflowSlug,
			&state.draftRevision,
			&state.versionNo,
			&state.sourceRevision,
			&state.stepCount,
			&state.definitionsSame,
		)

		if err != nil {
			t.Fatal("could not inspect initialized project")
		}

		return state
	}

	before := readSnapshot()

	if before.projectID != result.ProjectID ||
		before.workflowID != result.WorkflowID ||
		before.versionID != result.VersionID ||
		before.login != originalLogin ||
		before.workflowSlug != "onboarding" ||
		before.draftRevision != 1 ||
		before.versionNo != 1 ||
		before.sourceRevision != 1 ||
		before.stepCount != 4 ||
		!before.definitionsSame {
		t.Fatal("unexpected initialized project state")
	}

	err = bcrypt.CompareHashAndPassword(
		[]byte(before.passwordHash),
		[]byte(originalPassword),
	)

	if err != nil {
		t.Fatal("stored owner password hash is invalid")
	}

	exists, err = ProjectExists(ctx, pool)

	if err != nil || !exists {
		t.Fatal("initialized project must exist")
	}

	t.Log("fresh project, owner password hash, draft and demo pin verified")

	_, err = Initialize(
		ctx,
		pool,
		"replacement-owner",
		[]byte("synthetic-replacement-password"),
		definition,
	)

	if !errors.Is(err, ErrAlreadyInitialized) {
		t.Fatal("repeated initialization must be rejected")
	}

	after := readSnapshot()

	if before != after {
		t.Fatal("repeated initialization changed existing data")
	}

	err = pool.QueryRow(ctx, `
		SELECT
		    (SELECT count(*) FROM steppilot.projects),
		    (SELECT count(*) FROM steppilot.workflows),
		    (SELECT count(*) FROM steppilot.workflow_versions)
	`).Scan(
		&projects,
		&workflows,
		&versions,
	)

	if err != nil ||
		projects != 1 ||
		workflows != 1 ||
		versions != 1 {
		t.Fatal("initialization created incorrect record counts")
	}

	t.Log("repeated initialization preserved credentials and immutable demo pin")
}
