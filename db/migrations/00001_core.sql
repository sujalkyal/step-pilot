-- +goose Up

-- ============================================================
-- StepPilot
-- Migration: 00001_core
-- Description: Initial Phase 1 application database schema.
--
-- Bootstrap must have created:
--   Schema: steppilot
--   Runtime role: steppilot_app
--
-- This migration must run as the schema owner.
-- No application data is seeded by this migration.
-- ============================================================


-- ============================================================
-- 1. PROJECTS
-- ============================================================

CREATE TABLE steppilot.projects (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    slug TEXT NOT NULL UNIQUE,
    owner_login TEXT NOT NULL,
    owner_password_hash TEXT NOT NULL,
    demo_version_id UUID,
    created_at TIMESTAMPTZ NOT NULL DEFAULT statement_timestamp(),

    CONSTRAINT projects_slug_valid
        CHECK (
            char_length(slug) BETWEEN 1 AND 64
            AND slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$'
        ),

    CONSTRAINT projects_owner_login_not_empty
        CHECK (btrim(owner_login) <> ''),

    CONSTRAINT projects_password_hash_not_empty
        CHECK (btrim(owner_password_hash) <> '')
);

-- Phase 1 supports at most one project.
CREATE UNIQUE INDEX projects_singleton_idx
    ON steppilot.projects ((true));


-- ============================================================
-- 2. SESSIONS
-- ============================================================

CREATE TABLE steppilot.sessions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id UUID NOT NULL,
    kind TEXT NOT NULL,
    token_hash BYTEA NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT statement_timestamp(),
    expires_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ,

    CONSTRAINT sessions_project_fk
        FOREIGN KEY (project_id)
        REFERENCES steppilot.projects (id),

    CONSTRAINT sessions_project_id_unique
        UNIQUE (project_id, id),

    CONSTRAINT sessions_kind_valid
        CHECK (kind IN ('owner', 'visitor')),

    CONSTRAINT sessions_token_hash_length
        CHECK (octet_length(token_hash) = 32),

    CONSTRAINT sessions_expiry_valid
        CHECK (expires_at > created_at),

    CONSTRAINT sessions_visitor_lifetime
        CHECK (
            kind <> 'visitor'
            OR expires_at <= created_at + INTERVAL '24 hours'
        ),

    CONSTRAINT sessions_revocation_time_valid
        CHECK (
            revoked_at IS NULL
            OR revoked_at >= created_at
        )
);

CREATE INDEX sessions_expiry_idx
    ON steppilot.sessions (expires_at);


-- ============================================================
-- 3. API KEYS
-- ============================================================

CREATE TABLE steppilot.api_keys (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id UUID NOT NULL,
    name TEXT NOT NULL,
    key_hash BYTEA NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT statement_timestamp(),
    revoked_at TIMESTAMPTZ,

    CONSTRAINT api_keys_project_fk
        FOREIGN KEY (project_id)
        REFERENCES steppilot.projects (id),

    CONSTRAINT api_keys_name_valid
        CHECK (btrim(name) <> ''),

    CONSTRAINT api_keys_hash_length
        CHECK (octet_length(key_hash) = 32),

    CONSTRAINT api_keys_revocation_time_valid
        CHECK (
            revoked_at IS NULL
            OR revoked_at >= created_at
        )
);


-- ============================================================
-- 4. WORKFLOWS
-- ============================================================

CREATE TABLE steppilot.workflows (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id UUID NOT NULL,
    slug TEXT NOT NULL,
    draft JSONB NOT NULL,
    draft_revision INTEGER NOT NULL DEFAULT 1,
    created_at TIMESTAMPTZ NOT NULL DEFAULT statement_timestamp(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT statement_timestamp(),

    CONSTRAINT workflows_project_fk
        FOREIGN KEY (project_id)
        REFERENCES steppilot.projects (id),

    CONSTRAINT workflows_project_slug_unique
        UNIQUE (project_id, slug),

    CONSTRAINT workflows_project_id_unique
        UNIQUE (project_id, id),

    CONSTRAINT workflows_slug_valid
        CHECK (
            char_length(slug) BETWEEN 1 AND 64
            AND slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$'
        ),

    CONSTRAINT workflows_draft_is_object
        CHECK (jsonb_typeof(draft) = 'object'),

    CONSTRAINT workflows_revision_positive
        CHECK (draft_revision > 0),

    CONSTRAINT workflows_timestamps_valid
        CHECK (updated_at >= created_at)
);


-- ============================================================
-- 5. WORKFLOW VERSIONS
-- ============================================================

CREATE TABLE steppilot.workflow_versions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id UUID NOT NULL,
    workflow_id UUID NOT NULL,
    version_no INTEGER NOT NULL,
    source_revision INTEGER NOT NULL,
    definition JSONB NOT NULL,
    published_at TIMESTAMPTZ NOT NULL DEFAULT statement_timestamp(),

    CONSTRAINT workflow_versions_workflow_fk
        FOREIGN KEY (project_id, workflow_id)
        REFERENCES steppilot.workflows (project_id, id),

    CONSTRAINT workflow_versions_project_id_unique
        UNIQUE (project_id, id),

    CONSTRAINT workflow_versions_number_unique
        UNIQUE (workflow_id, version_no),

    CONSTRAINT workflow_versions_source_revision_unique
        UNIQUE (workflow_id, source_revision),

    CONSTRAINT workflow_versions_number_positive
        CHECK (version_no > 0),

    CONSTRAINT workflow_versions_revision_positive
        CHECK (source_revision > 0),

    CONSTRAINT workflow_versions_definition_is_object
        CHECK (jsonb_typeof(definition) = 'object')
);

-- The project and published versions reference each other.
-- Add this relationship only after both tables exist.
ALTER TABLE steppilot.projects
    ADD CONSTRAINT projects_demo_version_fk
    FOREIGN KEY (id, demo_version_id)
    REFERENCES steppilot.workflow_versions (project_id, id);


-- ============================================================
-- 6. RUNS
-- ============================================================

CREATE TABLE steppilot.runs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id UUID NOT NULL,
    version_id UUID NOT NULL,
    actor_kind TEXT NOT NULL,
    visitor_session_id UUID,
    scenario TEXT NOT NULL DEFAULT 'normal',
    status TEXT NOT NULL DEFAULT 'queued',
    input JSONB NOT NULL,
    output JSONB,
    error_code TEXT,
    error_message TEXT,
    accepted_at TIMESTAMPTZ NOT NULL DEFAULT statement_timestamp(),
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    next_event_seq BIGINT NOT NULL DEFAULT 1,

    CONSTRAINT runs_version_fk
        FOREIGN KEY (project_id, version_id)
        REFERENCES steppilot.workflow_versions (project_id, id),

    CONSTRAINT runs_visitor_session_fk
        FOREIGN KEY (project_id, visitor_session_id)
        REFERENCES steppilot.sessions (project_id, id),

    CONSTRAINT runs_actor_kind_valid
        CHECK (actor_kind IN ('owner', 'visitor')),

    CONSTRAINT runs_actor_session_consistent
        CHECK (
            (actor_kind = 'owner' AND visitor_session_id IS NULL)
            OR
            (actor_kind = 'visitor' AND visitor_session_id IS NOT NULL)
        ),

    CONSTRAINT runs_scenario_valid
        CHECK (scenario IN ('normal', 'fail_provision')),

    CONSTRAINT runs_status_valid
        CHECK (
            status IN (
                'queued',
                'running',
                'succeeded',
                'failed',
                'interrupted'
            )
        ),

    CONSTRAINT runs_input_is_object
        CHECK (jsonb_typeof(input) = 'object'),

    CONSTRAINT runs_output_is_object
        CHECK (
            output IS NULL
            OR jsonb_typeof(output) = 'object'
        ),

    CONSTRAINT runs_output_consistent
        CHECK (
            (status = 'succeeded' AND output IS NOT NULL)
            OR
            (status <> 'succeeded' AND output IS NULL)
        ),

    CONSTRAINT runs_error_pair_consistent
        CHECK (
            (error_code IS NULL) = (error_message IS NULL)
        ),

    CONSTRAINT runs_error_status_consistent
        CHECK (
            (status = 'failed' AND error_code IS NOT NULL)
            OR
            (status = 'interrupted')
            OR
            (
                status IN ('queued', 'running', 'succeeded')
                AND error_code IS NULL
            )
        ),

    CONSTRAINT runs_error_values_valid
        CHECK (
            error_code IS NULL
            OR (
                btrim(error_code) <> ''
                AND btrim(error_message) <> ''
            )
        ),

    CONSTRAINT runs_event_sequence_positive
        CHECK (next_event_seq > 0),

    CONSTRAINT runs_start_time_valid
        CHECK (
            started_at IS NULL
            OR started_at >= accepted_at
        ),

    CONSTRAINT runs_finish_time_valid
        CHECK (
            finished_at IS NULL
            OR (
                finished_at >= accepted_at
                AND (
                    started_at IS NULL
                    OR finished_at >= started_at
                )
            )
        ),

    CONSTRAINT runs_lifecycle_timestamps
        CHECK (
            (
                status = 'queued'
                AND started_at IS NULL
                AND finished_at IS NULL
            )
            OR
            (
                status = 'running'
                AND started_at IS NOT NULL
                AND finished_at IS NULL
            )
            OR
            (
                status IN ('succeeded', 'failed')
                AND started_at IS NOT NULL
                AND finished_at IS NOT NULL
            )
            OR
            (
                status = 'interrupted'
                AND finished_at IS NOT NULL
            )
        )
);

-- Only queued runs participate in the Phase 1 FIFO queue.
CREATE INDEX runs_fifo_idx
    ON steppilot.runs (accepted_at, id)
    WHERE status = 'queued';

-- Supports owner history, visitor history and visitor admission limits.
-- Owner runs have a NULL visitor_session_id.
CREATE INDEX runs_history_idx
    ON steppilot.runs (
        project_id,
        visitor_session_id,
        accepted_at DESC,
        id DESC
    );


-- ============================================================
-- 7. STEP RUNS
-- ============================================================

CREATE TABLE steppilot.step_runs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    run_id UUID NOT NULL,
    step_key TEXT NOT NULL,
    position SMALLINT NOT NULL,
    label TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'waiting',
    resolved_input JSONB,
    output JSONB,
    error_code TEXT,
    error_message TEXT,
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,

    CONSTRAINT step_runs_run_fk
        FOREIGN KEY (run_id)
        REFERENCES steppilot.runs (id)
        ON DELETE CASCADE,

    CONSTRAINT step_runs_key_unique
        UNIQUE (run_id, step_key),

    CONSTRAINT step_runs_position_unique
        UNIQUE (run_id, position),

    CONSTRAINT step_runs_key_valid
        CHECK (step_key ~ '^[a-z][a-z0-9]{0,31}$'),

    CONSTRAINT step_runs_position_positive
        CHECK (position > 0),

    CONSTRAINT step_runs_label_valid
        CHECK (
            btrim(label) <> ''
            AND char_length(label) <= 100
        ),

    CONSTRAINT step_runs_status_valid
        CHECK (
            status IN (
                'waiting',
                'running',
                'succeeded',
                'failed',
                'interrupted',
                'not_run'
            )
        ),

    CONSTRAINT step_runs_resolved_input_is_object
        CHECK (
            resolved_input IS NULL
            OR jsonb_typeof(resolved_input) = 'object'
        ),

    CONSTRAINT step_runs_output_is_object
        CHECK (
            output IS NULL
            OR jsonb_typeof(output) = 'object'
        ),

    CONSTRAINT step_runs_output_consistent
        CHECK (
            (
                status = 'succeeded'
                AND output IS NOT NULL
                AND resolved_input IS NOT NULL
            )
            OR
            (
                status <> 'succeeded'
                AND output IS NULL
            )
        ),

    CONSTRAINT step_runs_unstarted_input_consistent
        CHECK (
            status NOT IN ('waiting', 'not_run')
            OR resolved_input IS NULL
        ),

    CONSTRAINT step_runs_error_pair_consistent
        CHECK (
            (error_code IS NULL) = (error_message IS NULL)
        ),

    CONSTRAINT step_runs_error_status_consistent
        CHECK (
            (status = 'failed' AND error_code IS NOT NULL)
            OR
            (status = 'interrupted')
            OR
            (
                status IN ('waiting', 'running', 'succeeded', 'not_run')
                AND error_code IS NULL
            )
        ),

    CONSTRAINT step_runs_error_values_valid
        CHECK (
            error_code IS NULL
            OR (
                btrim(error_code) <> ''
                AND btrim(error_message) <> ''
            )
        ),

    CONSTRAINT step_runs_finish_time_valid
        CHECK (
            finished_at IS NULL
            OR started_at IS NULL
            OR finished_at >= started_at
        ),

    CONSTRAINT step_runs_lifecycle_timestamps
        CHECK (
            (
                status = 'waiting'
                AND started_at IS NULL
                AND finished_at IS NULL
            )
            OR
            (
                status = 'running'
                AND started_at IS NOT NULL
                AND finished_at IS NULL
            )
            OR
            (
                status IN ('succeeded', 'failed', 'interrupted')
                AND started_at IS NOT NULL
                AND finished_at IS NOT NULL
            )
            OR
            (
                status = 'not_run'
                AND started_at IS NULL
                AND finished_at IS NOT NULL
            )
        )
);


-- ============================================================
-- 8. STEP ATTEMPTS
-- ============================================================

CREATE TABLE steppilot.step_attempts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    step_run_id UUID NOT NULL,
    attempt_no INTEGER NOT NULL,
    status TEXT NOT NULL DEFAULT 'running',
    error_code TEXT,
    error_message TEXT,
    started_at TIMESTAMPTZ NOT NULL DEFAULT statement_timestamp(),
    finished_at TIMESTAMPTZ,

    CONSTRAINT step_attempts_step_run_fk
        FOREIGN KEY (step_run_id)
        REFERENCES steppilot.step_runs (id)
        ON DELETE CASCADE,

    CONSTRAINT step_attempts_number_unique
        UNIQUE (step_run_id, attempt_no),

    CONSTRAINT step_attempts_number_positive
        CHECK (attempt_no > 0),

    CONSTRAINT step_attempts_status_valid
        CHECK (
            status IN (
                'running',
                'succeeded',
                'failed',
                'interrupted'
            )
        ),

    CONSTRAINT step_attempts_error_pair_consistent
        CHECK (
            (error_code IS NULL) = (error_message IS NULL)
        ),

    CONSTRAINT step_attempts_error_status_consistent
        CHECK (
            (status = 'failed' AND error_code IS NOT NULL)
            OR
            (status = 'interrupted')
            OR
            (
                status IN ('running', 'succeeded')
                AND error_code IS NULL
            )
        ),

    CONSTRAINT step_attempts_error_values_valid
        CHECK (
            error_code IS NULL
            OR (
                btrim(error_code) <> ''
                AND btrim(error_message) <> ''
            )
        ),

    CONSTRAINT step_attempts_finish_time_valid
        CHECK (
            finished_at IS NULL
            OR finished_at >= started_at
        ),

    CONSTRAINT step_attempts_lifecycle_timestamps
        CHECK (
            (
                status = 'running'
                AND finished_at IS NULL
            )
            OR
            (
                status IN ('succeeded', 'failed', 'interrupted')
                AND finished_at IS NOT NULL
            )
        )
);


-- ============================================================
-- 9. RUN EVENTS
-- ============================================================

CREATE TABLE steppilot.run_events (
    run_id UUID NOT NULL,
    seq BIGINT NOT NULL,
    event_type TEXT NOT NULL,
    step_key TEXT,
    message TEXT,
    occurred_at TIMESTAMPTZ NOT NULL DEFAULT statement_timestamp(),

    CONSTRAINT run_events_pk
        PRIMARY KEY (run_id, seq),

    CONSTRAINT run_events_run_fk
        FOREIGN KEY (run_id)
        REFERENCES steppilot.runs (id)
        ON DELETE CASCADE,

    CONSTRAINT run_events_step_fk
        FOREIGN KEY (run_id, step_key)
        REFERENCES steppilot.step_runs (run_id, step_key)
        DEFERRABLE INITIALLY DEFERRED,

    CONSTRAINT run_events_sequence_positive
        CHECK (seq > 0),

    CONSTRAINT run_events_type_and_step_consistent
        CHECK (
            (
                event_type IN (
                    'run.queued',
                    'run.started',
                    'run.succeeded',
                    'run.failed',
                    'run.interrupted'
                )
                AND step_key IS NULL
            )
            OR
            (
                event_type IN (
                    'step.started',
                    'step.succeeded',
                    'step.failed',
                    'step.not_run',
                    'step.interrupted'
                )
                AND step_key IS NOT NULL
            )
        ),

    CONSTRAINT run_events_message_valid
        CHECK (
            message IS NULL
            OR btrim(message) <> ''
        )
);


-- ============================================================
-- 10. APPLICATION PRIVILEGES
-- ============================================================

-- Remove broad or unexpected grants before granting the exact
-- privileges required by the Phase 1 application.
REVOKE ALL PRIVILEGES
    ON ALL TABLES IN SCHEMA steppilot
    FROM PUBLIC, steppilot_app;

REVOKE ALL PRIVILEGES
    ON ALL SEQUENCES IN SCHEMA steppilot
    FROM PUBLIC, steppilot_app;


-- PROJECTS
-- UPDATE on demo_version_id is required for project row locking.
-- There is no public demo-repin operation in Phase 1.

GRANT SELECT
    ON steppilot.projects
    TO steppilot_app;

GRANT UPDATE (demo_version_id)
    ON steppilot.projects
    TO steppilot_app;


-- SESSIONS

GRANT SELECT, INSERT, DELETE
    ON steppilot.sessions
    TO steppilot_app;

GRANT UPDATE (revoked_at)
    ON steppilot.sessions
    TO steppilot_app;


-- API KEYS
-- Runtime authentication requires only these columns.
-- Key creation and revocation are administrator CLI operations.

GRANT SELECT (id, project_id, key_hash, revoked_at)
    ON steppilot.api_keys
    TO steppilot_app;


-- WORKFLOWS

GRANT SELECT, INSERT
    ON steppilot.workflows
    TO steppilot_app;

GRANT UPDATE (draft, draft_revision, updated_at)
    ON steppilot.workflows
    TO steppilot_app;


-- WORKFLOW VERSIONS
-- Published versions are immutable to the application role.

GRANT SELECT, INSERT
    ON steppilot.workflow_versions
    TO steppilot_app;


-- RUNS
-- DELETE is restricted further by the retention RLS policy.

GRANT SELECT, INSERT, DELETE
    ON steppilot.runs
    TO steppilot_app;

GRANT UPDATE (
    status,
    output,
    error_code,
    error_message,
    started_at,
    finished_at,
    next_event_seq
)
    ON steppilot.runs
    TO steppilot_app;


-- STEP RUNS

GRANT SELECT, INSERT
    ON steppilot.step_runs
    TO steppilot_app;

GRANT UPDATE (
    status,
    resolved_input,
    output,
    error_code,
    error_message,
    started_at,
    finished_at
)
    ON steppilot.step_runs
    TO steppilot_app;


-- STEP ATTEMPTS

GRANT SELECT, INSERT
    ON steppilot.step_attempts
    TO steppilot_app;

GRANT UPDATE (
    status,
    error_code,
    error_message,
    finished_at
)
    ON steppilot.step_attempts
    TO steppilot_app;


-- RUN EVENTS
-- Events are append-only to the application role.

GRANT SELECT, INSERT
    ON steppilot.run_events
    TO steppilot_app;


-- ============================================================
-- 11. ROW-LEVEL SECURITY
-- ============================================================

-- These policies restrict revocation and destructive operations.
-- They do not implement HTTP caller-level read authorization.
-- The same runtime database role is shared by application requests.


-- SESSION POLICIES

ALTER TABLE steppilot.sessions
    ENABLE ROW LEVEL SECURITY;

CREATE POLICY sessions_app_select
    ON steppilot.sessions
    FOR SELECT
    TO steppilot_app
    USING (true);

CREATE POLICY sessions_app_insert
    ON steppilot.sessions
    FOR INSERT
    TO steppilot_app
    WITH CHECK (revoked_at IS NULL);

-- Sessions may only transition from unrevoked to revoked.
-- A revoked session cannot be reactivated or have its revocation
-- timestamp rewritten by the application.

CREATE POLICY sessions_app_revoke
    ON steppilot.sessions
    FOR UPDATE
    TO steppilot_app
    USING (revoked_at IS NULL)
    WITH CHECK (revoked_at IS NOT NULL);

-- Foreign keys additionally prevent deletion of a session
-- while any run still references it.

CREATE POLICY sessions_app_delete_expired
    ON steppilot.sessions
    FOR DELETE
    TO steppilot_app
    USING (expires_at <= statement_timestamp());


-- RUN POLICIES

ALTER TABLE steppilot.runs
    ENABLE ROW LEVEL SECURITY;

CREATE POLICY runs_app_select
    ON steppilot.runs
    FOR SELECT
    TO steppilot_app
    USING (true);

CREATE POLICY runs_app_insert
    ON steppilot.runs
    FOR INSERT
    TO steppilot_app
    WITH CHECK (status = 'queued');

CREATE POLICY runs_app_update
    ON steppilot.runs
    FOR UPDATE
    TO steppilot_app
    USING (true)
    WITH CHECK (true);

-- Only terminal runs from expired visitor sessions can be
-- deleted by the runtime application.
-- Owner runs and active runs cannot be deleted under this policy.

CREATE POLICY runs_app_delete_expired_visitor
    ON steppilot.runs
    FOR DELETE
    TO steppilot_app
    USING (
        actor_kind = 'visitor'
        AND status IN ('succeeded', 'failed', 'interrupted')
        AND visitor_session_id IS NOT NULL
        AND EXISTS (
            SELECT 1
            FROM steppilot.sessions AS s
            WHERE s.id = visitor_session_id
              AND s.project_id = runs.project_id
              AND s.kind = 'visitor'
              AND s.expires_at <= statement_timestamp()
        )
    );


-- ============================================================
-- 12. DATABASE METADATA
-- ============================================================


-- PROJECTS

COMMENT ON TABLE steppilot.projects IS
'Top-level ownership and configuration boundary of a StepPilot installation. Phase 1 permits one project and one owner, with a pinned published workflow version for the visitor demonstration.';

COMMENT ON COLUMN steppilot.projects.id IS
'Unique project identifier used to establish ownership of workflows, published versions, runs, authentication sessions and API keys.';

COMMENT ON COLUMN steppilot.projects.slug IS
'Stable URL-friendly project identifier used for internal identification and potential future project-level routing.';

COMMENT ON COLUMN steppilot.projects.owner_login IS
'Login identifier chosen by the installation owner during offline initialization and used during owner authentication.';

COMMENT ON COLUMN steppilot.projects.owner_password_hash IS
'Bcrypt password hash used to verify the owner password. The original password must never be persisted or exposed through an API.';

COMMENT ON COLUMN steppilot.projects.demo_version_id IS
'Exact immutable published workflow version pinned for the public demonstration. Publishing a newer version does not automatically change this reference. NULL indicates incomplete initialization.';

COMMENT ON COLUMN steppilot.projects.created_at IS
'Database timestamp recording when the StepPilot project was initialized.';


-- SESSIONS

COMMENT ON TABLE steppilot.sessions IS
'Browser authentication sessions for owners and anonymous visitors. Stores hashed session credentials, expiration and revocation state, and provides the isolation boundary for visitor execution history.';

COMMENT ON COLUMN steppilot.sessions.id IS
'Unique internal session identifier used for database relationships, including ownership of visitor runs. This identifier is not the secret authentication credential.';

COMMENT ON COLUMN steppilot.sessions.project_id IS
'Project to which the authenticated session belongs. Used to establish the project boundary for authorization and related records.';

COMMENT ON COLUMN steppilot.sessions.kind IS
'Authentication session category: owner grants owner-level operations, while visitor permits only the pinned demo and access to that session''s own execution history.';

COMMENT ON COLUMN steppilot.sessions.token_hash IS
'32-byte SHA-256 digest of a cryptographically random session token. Authentication hashes the presented token and performs a lookup without storing the original secret.';

COMMENT ON COLUMN steppilot.sessions.created_at IS
'Timestamp at which the browser session was issued. Used as the reference point for expiration and revocation validation.';

COMMENT ON COLUMN steppilot.sessions.expires_at IS
'Timestamp at which the session becomes invalid. Visitor sessions have a maximum lifetime of 24 hours. Authentication must reject expired sessions even before retention cleanup occurs.';

COMMENT ON COLUMN steppilot.sessions.revoked_at IS
'Timestamp of explicit session revocation. NULL means the session has not been revoked; expiration is checked separately. Revoked sessions cannot be reactivated by the runtime role.';


-- API KEYS

COMMENT ON TABLE steppilot.api_keys IS
'Owner-issued credentials for programmatic API access. Keys are created and revoked through offline administrative commands rather than browser-facing HTTP endpoints.';

COMMENT ON COLUMN steppilot.api_keys.id IS
'Unique nonsecret API key record identifier used for administrative identification and revocation.';

COMMENT ON COLUMN steppilot.api_keys.project_id IS
'Project that owns the API key and defines the project boundary of its authenticated permissions.';

COMMENT ON COLUMN steppilot.api_keys.name IS
'Human-readable name assigned by the owner to distinguish the intended usage of individual API keys during administration.';

COMMENT ON COLUMN steppilot.api_keys.key_hash IS
'32-byte SHA-256 digest of a cryptographically random API key. The original secret is displayed only once during creation and is never stored in the database.';

COMMENT ON COLUMN steppilot.api_keys.created_at IS
'Timestamp at which the administrator created the API key.';

COMMENT ON COLUMN steppilot.api_keys.revoked_at IS
'Timestamp at which the administrator revoked the API key. NULL indicates that the key has not been revoked. A non-NULL value prevents future authentication.';


-- WORKFLOWS

COMMENT ON TABLE steppilot.workflows IS
'Reusable developer-authored workflows containing their current editable drafts. Draft changes are independent of previously published definitions and historical executions.';

COMMENT ON COLUMN steppilot.workflows.id IS
'Stable workflow identifier shared by all draft revisions and published versions of the same reusable workflow.';

COMMENT ON COLUMN steppilot.workflows.project_id IS
'Project that owns the reusable workflow and determines which authenticated callers are permitted to manage it.';

COMMENT ON COLUMN steppilot.workflows.slug IS
'URL-friendly workflow identifier unique within its project, such as customer-onboarding or support-ticket.';

COMMENT ON COLUMN steppilot.workflows.draft IS
'Editable JSONB workflow definition containing metadata, declared input fields, ordered steps, action identifiers and input mappings. Drafts may be incomplete and cannot be executed directly.';

COMMENT ON COLUMN steppilot.workflows.draft_revision IS
'Positive, monotonically increasing draft revision used for optimistic concurrency control. Every accepted draft edit increments this value to prevent stale edits from overwriting newer changes.';

COMMENT ON COLUMN steppilot.workflows.created_at IS
'Timestamp at which the reusable workflow was originally created.';

COMMENT ON COLUMN steppilot.workflows.updated_at IS
'Timestamp of the most recent accepted modification to the editable workflow draft. Updated in the same transaction as the draft revision.';


-- WORKFLOW VERSIONS

COMMENT ON TABLE steppilot.workflow_versions IS
'Immutable, validated snapshots of published workflow definitions. Every run references an exact published version so subsequent workflow edits cannot change historical execution semantics.';

COMMENT ON COLUMN steppilot.workflow_versions.id IS
'Unique identifier of a published workflow version. Referenced by execution records and the pinned public demonstration.';

COMMENT ON COLUMN steppilot.workflow_versions.project_id IS
'Project owning this published version. Composite foreign keys ensure the published version and its original workflow belong to the same project.';

COMMENT ON COLUMN steppilot.workflow_versions.workflow_id IS
'Identifier of the reusable workflow from which this immutable version was published.';

COMMENT ON COLUMN steppilot.workflow_versions.version_no IS
'Sequential positive publication number within a workflow, allocated transactionally while holding the workflow row lock.';

COMMENT ON COLUMN steppilot.workflow_versions.source_revision IS
'Draft revision from which the published workflow snapshot was created. A given draft revision may be published at most once.';

COMMENT ON COLUMN steppilot.workflow_versions.definition IS
'Complete validated executable JSONB definition frozen at publication time. Includes the workflow language schema version, declared inputs, steps, actions and mappings.';

COMMENT ON COLUMN steppilot.workflow_versions.published_at IS
'Database statement timestamp recording when the published version was inserted. Publication becomes externally visible only after the transaction commits.';


-- RUNS

COMMENT ON TABLE steppilot.runs IS
'Accepted executions of exact published workflow versions. Stores original inputs, actor ownership, simulation scenario, lifecycle state, final outcome and the counter used to allocate ordered execution events. Queued rows also form the Phase 1 work queue.';

COMMENT ON COLUMN steppilot.runs.id IS
'Unique identifier of an individual workflow execution, used by clients to inspect its status, step records, attempts and event history.';

COMMENT ON COLUMN steppilot.runs.project_id IS
'Project that owns the execution. Used in authorization and composite foreign keys to prevent cross-project relationships.';

COMMENT ON COLUMN steppilot.runs.version_id IS
'Exact immutable workflow version executed by this run. Later draft edits or publications must not change the definition associated with this execution.';

COMMENT ON COLUMN steppilot.runs.actor_kind IS
'Category of the caller that initiated the run: owner or visitor. Determines execution-history visibility and retention eligibility.';

COMMENT ON COLUMN steppilot.runs.visitor_session_id IS
'Originating visitor session identifier used to isolate anonymous execution history. Must be NULL for owner executions and present for visitor executions.';

COMMENT ON COLUMN steppilot.runs.scenario IS
'Controlled simulator scenario selected for the execution. Phase 1 supports normal and fail_provision. Private workflow starts use normal.';

COMMENT ON COLUMN steppilot.runs.status IS
'Current overall execution state: queued, running, succeeded, failed or interrupted. The last three are terminal states in Phase 1. Interrupted executions are not automatically replayed.';

COMMENT ON COLUMN steppilot.runs.input IS
'Original validated JSONB input object accepted for the execution. Remains unchanged throughout the lifecycle and supplies values for workflow input mappings.';

COMMENT ON COLUMN steppilot.runs.output IS
'Final validated output of a successfully completed workflow. In Phase 1 this is the output of the final step. NULL for queued, running, failed and interrupted executions.';

COMMENT ON COLUMN steppilot.runs.error_code IS
'Stable machine-readable category of an overall execution failure or interruption. Required for failed runs and optional for interrupted runs.';

COMMENT ON COLUMN steppilot.runs.error_message IS
'Safe human-readable explanation of an execution failure or interruption. Must not contain secrets, raw database errors or internal stack traces.';

COMMENT ON COLUMN steppilot.runs.accepted_at IS
'Database statement timestamp at which the run record was inserted during admission. The API returns an accepted receipt only after the complete admission transaction commits.';

COMMENT ON COLUMN steppilot.runs.started_at IS
'Timestamp at which the worker claimed the queued run and began processing it. NULL when execution has never started, including queued runs interrupted during startup reconciliation.';

COMMENT ON COLUMN steppilot.runs.finished_at IS
'Timestamp at which the run entered a terminal lifecycle state. NULL while queued or running.';

COMMENT ON COLUMN steppilot.runs.next_event_seq IS
'Next available event sequence number for this run. Incremented transactionally when appending an event so state transitions and event ordering remain consistent.';


-- STEP RUNS

COMMENT ON TABLE steppilot.step_runs IS
'Execution state of each logical step in a particular workflow run. Preserves its frozen identity, display order, resolved activity input, validated output, failure information and lifecycle timestamps independently of individual attempts.';

COMMENT ON COLUMN steppilot.step_runs.id IS
'Unique logical step execution identifier. Remains stable across the step lifecycle and can serve as a stable operation reference across retry attempts in a future reliability phase.';

COMMENT ON COLUMN steppilot.step_runs.run_id IS
'Parent workflow execution to which this logical step belongs. Deleting an eligible visitor run also removes its associated logical steps.';

COMMENT ON COLUMN steppilot.step_runs.step_key IS
'Stable step identifier from the published workflow definition. Used to resolve references such as steps.verify.customer_id without depending on the human-readable label.';

COMMENT ON COLUMN steppilot.step_runs.position IS
'One-based position of the step in the original sequential definition. Determines execution order in Phase 1 and can remain a presentation-order field when DAG execution is introduced.';

COMMENT ON COLUMN steppilot.step_runs.label IS
'Human-readable step label captured from the immutable published definition when the run is created. Used for execution-history presentation.';

COMMENT ON COLUMN steppilot.step_runs.status IS
'Current logical step state: waiting, running, succeeded, failed, interrupted or not_run. The not_run state means execution closed without starting the step, rather than an intentional conditional branch skip.';

COMMENT ON COLUMN steppilot.step_runs.resolved_input IS
'Concrete JSONB input object obtained by resolving mappings against the original run input and outputs of previously successful steps. Persisted before action invocation when resolution succeeds.';

COMMENT ON COLUMN steppilot.step_runs.output IS
'Validated JSONB result produced by a successfully completed activity. Retained for downstream input resolution and historical inspection. NULL unless the logical step succeeded.';

COMMENT ON COLUMN steppilot.step_runs.error_code IS
'Stable machine-readable classification of the logical step failure or interruption. Required when the step failed and optional when interrupted.';

COMMENT ON COLUMN steppilot.step_runs.error_message IS
'Safe explanation of why the logical step failed or was interrupted, suitable for developer-facing execution history without exposing sensitive diagnostics.';

COMMENT ON COLUMN steppilot.step_runs.started_at IS
'Timestamp at which this logical step first began execution. NULL for waiting steps and steps closed without being run.';

COMMENT ON COLUMN steppilot.step_runs.finished_at IS
'Timestamp at which the logical step reached a terminal state. For not_run this records closure without execution and must not be interpreted as an activity duration.';


-- STEP ATTEMPTS

COMMENT ON TABLE steppilot.step_attempts IS
'History of individual attempts to execute logical workflow steps. Phase 1 creates one attempt per started step; future reliability features can append additional attempts without overwriting earlier outcomes.';

COMMENT ON COLUMN steppilot.step_attempts.id IS
'Unique identifier of an individual execution attempt, distinct from the stable logical step execution identifier.';

COMMENT ON COLUMN steppilot.step_attempts.step_run_id IS
'Logical step execution to which the attempt belongs. Allows multiple historical attempts to be associated with the same step in future phases.';

COMMENT ON COLUMN steppilot.step_attempts.attempt_no IS
'Positive sequential attempt number within a logical step execution. Phase 1 application code creates attempt number 1; the database permits higher values for future retries.';

COMMENT ON COLUMN steppilot.step_attempts.status IS
'Outcome of this individual execution attempt: running, succeeded, failed or interrupted. A later retry must not overwrite this historical outcome.';

COMMENT ON COLUMN steppilot.step_attempts.error_code IS
'Stable machine-readable category of the failure or interruption associated with this particular attempt. Preserved independently of later attempts.';

COMMENT ON COLUMN steppilot.step_attempts.error_message IS
'Safe human-readable failure or interruption explanation associated with this individual attempt. Allows developers to inspect previous unsuccessful attempts independently.';

COMMENT ON COLUMN steppilot.step_attempts.started_at IS
'Timestamp when the attempt record was created and the step began its execution lifecycle. Does not by itself prove that an activity or external side effect was performed.';

COMMENT ON COLUMN steppilot.step_attempts.finished_at IS
'Timestamp when this individual attempt reached a terminal outcome. NULL while the attempt is running.';


-- RUN EVENTS

COMMENT ON TABLE steppilot.run_events IS
'Append-only ordered history of workflow and logical step lifecycle events. Events are committed with the corresponding state transitions and provide an inspectable execution timeline rather than a full event-sourcing implementation.';

COMMENT ON COLUMN steppilot.run_events.run_id IS
'Workflow execution to which this event belongs. Combined with the sequence number, forms the event primary key.';

COMMENT ON COLUMN steppilot.run_events.seq IS
'Positive monotonically increasing sequence number allocated within one workflow run. Determines authoritative event ordering independently of event timestamps.';

COMMENT ON COLUMN steppilot.run_events.event_type IS
'Stable lifecycle event identifier describing a run-level or step-level transition, such as run.queued, step.started, step.failed or run.interrupted.';

COMMENT ON COLUMN steppilot.run_events.step_key IS
'Identifier of the logical step associated with a step-level event. Must be NULL for run-level events and reference an existing step for step-level events.';

COMMENT ON COLUMN steppilot.run_events.message IS
'Optional safe human-readable event context intended for execution inspection. Must not contain secrets, raw service responses or sensitive internal diagnostics.';

COMMENT ON COLUMN steppilot.run_events.occurred_at IS
'Database statement timestamp associated with the event insertion. Used for display and debugging; sequence number determines authoritative ordering.';