# StepPilot — Database Schema Documentation

> **Project:** StepPilot
> **Database:** PostgreSQL 17
> **Schema:** `steppilot`
> **Status:** Phase 1 — Sequential Workflow Sandbox
> **Migration:** `00001_core.sql`

This document describes the database structure, relationships, constraints,
security boundaries and lifecycle semantics of StepPilot.

It is intended to be the primary human-readable data dictionary for the
application database.

A developer should be able to understand the purpose of every table and
column without needing to inspect the Go application code.

---

# 1. Database Overview

## 1.1 Purpose

StepPilot is a developer-first workflow orchestration engine.

Developers define reusable workflows, edit their drafts, validate and
publish immutable versions, start executions and inspect their execution
history.

The database is responsible for preserving:

- Project ownership and authentication records.
- Editable workflow definitions.
- Immutable published workflow versions.
- Individual workflow executions.
- Execution state for each logical workflow step.
- Individual attempts to execute each step.
- An ordered history of execution events.

PostgreSQL is the source of truth for workflow definitions and execution
evidence.

## 1.2 Phase 1 scope

Phase 1 implements a sequential workflow execution engine with:

- One project and one owner.
- Owner and visitor browser sessions.
- Owner API keys.
- Private workflow drafts.
- Immutable published workflow versions.
- Asynchronous workflow execution.
- One background worker.
- Ordered step execution.
- Persisted step results and attempts.
- Ordered execution events.
- Failure inspection.
- Startup interruption of unfinished work.

The initial implementation deliberately does not provide:

- Automatic retries.
- Automatic execution recovery.
- Multiple worker coordination.
- Resume from a failed step.
- Parallel workflow execution.
- Conditional branching.
- Scheduled execution.
- Webhook-triggered execution.
- Distributed execution guarantees.

The schema must not be interpreted as providing functionality that the
application has not implemented.

## 1.3 Naming conventions

| Item | Name |
|---|---|
| Application | StepPilot |
| PostgreSQL database | `steppilot` |
| PostgreSQL schema | `steppilot` |
| Administrator role | `postgres` |
| Application role | `steppilot_app` |
| Workflow | A reusable definition |
| Workflow version | An immutable published definition |
| Run | One execution of a published version |
| Step run | One logical step within a run |
| Step attempt | One individual attempt to execute a step |
| Run event | One recorded lifecycle event |

All application tables are created inside the private `steppilot` schema.

Application SQL should schema-qualify database objects.

For example:

    SELECT id, status
    FROM steppilot.runs;

PostgreSQL stores `TIMESTAMPTZ` values as instants. Application timestamps
are returned using UTC and RFC 3339 formatting.

## 1.4 Database roles

Two PostgreSQL roles are used.

### `postgres`

Database administrator and schema owner.

Responsibilities:

- Initial database bootstrap.
- Creating the private schema.
- Applying database migrations.
- Managing database-level permissions.
- Offline project initialization.

The running Go application must never connect using this role.

### `steppilot_app`

Restricted application runtime role.

Responsibilities:

- Reading authorized application records.
- Creating workflow executions.
- Updating permitted execution lifecycle fields.
- Accessing authenticated sessions.
- Reading immutable workflow versions.
- Reading execution history.

The runtime role must not have:

- Superuser privileges.
- Database creation privileges.
- Role creation privileges.
- Schema ownership.
- Schema creation privileges.
- Migration privileges.
- Goose bookkeeping table access.

Table-level permissions are granted explicitly through migrations.

Authorization and project isolation are also enforced by the Go application.
Database permissions alone do not establish caller-level access control.

---

# 2. Entity Relationship Overview

StepPilot initially contains nine application tables.

| # | Table | Purpose |
|---|---|---|
| 1 | `projects` | Project ownership and installation configuration |
| 2 | `sessions` | Owner and visitor browser sessions |
| 3 | `api_keys` | Owner API authentication |
| 4 | `workflows` | Editable workflow drafts |
| 5 | `workflow_versions` | Immutable published definitions |
| 6 | `runs` | Individual workflow executions |
| 7 | `step_runs` | State of individual logical steps |
| 8 | `step_attempts` | History of individual execution attempts |
| 9 | `run_events` | Ordered execution history |

Goose maintains an additional migration bookkeeping table. It is not an
application table and is excluded from the nine-table count.

## 2.1 Relationships

    projects
      |
      |------ sessions
      |
      |------ api_keys
      |
      |------ workflows
                  |
                  |------ workflow_versions
                                |
                                |------ runs
                                          |
                                          |------ step_runs
                                          |         |
                                          |         |------ step_attempts
                                          |
                                          |------ run_events

The project also holds a reference to its pinned public demo version.

## 2.2 Relationship cardinalities

| Parent | Child | Cardinality |
|---|---|---|
| Project | Sessions | One to many |
| Project | API keys | One to many |
| Project | Workflows | One to many |
| Workflow | Workflow versions | One to many |
| Workflow version | Runs | One to many |
| Run | Step runs | One to many |
| Step run | Step attempts | One to many |
| Run | Run events | One to many |
| Visitor session | Visitor runs | One to many |

A workflow version belongs to exactly one workflow.

A run references exactly one immutable workflow version.

A logical step belongs to exactly one run.

An attempt belongs to exactly one logical step execution.

A run event belongs to exactly one run.

---

# 3. Table: `projects`

## 3.1 Purpose

The `projects` table represents an individual StepPilot installation.

Phase 1 supports exactly one project and one owner.

The project is the top-level ownership boundary for workflows, versions,
runs, sessions and API keys.

The table also stores the reference to the published workflow version
currently pinned for public demonstration.

## 3.2 Columns

| Column | PostgreSQL type | Nullable | Description |
|---|---|---|---|
| `id` | UUID | No | Primary identifier of the StepPilot project. Every project-owned database record ultimately belongs to this project. Generated by PostgreSQL using `gen_random_uuid()`. |
| `slug` | TEXT | No | Stable human-readable identifier of the project. Used for internal identification and future project-level routing. Unique across the database. |
| `owner_login` | TEXT | No | Login identifier selected by the owner during offline initialization. Used to identify the owner during login. Must not contain the owner's password. |
| `owner_password_hash` | TEXT | No | Bcrypt hash of the owner's password. The original password is never stored. Login authentication verifies the submitted password against this hash. |
| `demo_version_id` | UUID | Yes | Identifier of the immutable workflow version currently pinned as the public demo. Visitors execute this exact version rather than automatically receiving the latest published version. Initially NULL until initialization publishes and pins the demo. |
| `created_at` | TIMESTAMPTZ | No | Time at which the StepPilot project was initialized. Defaults to the database statement timestamp. |

## 3.3 Important decisions

### One project in Phase 1

The application supports one project.

A unique index on a constant expression prevents multiple project rows.

This is stronger than relying only on the Go initialization command to
prevent duplicates.

### Pinned demo version

The `demo_version_id` column references a published version rather than
a workflow.

For example:

    Customer onboarding
        |
        |-- Version 1
        |-- Version 2
        |-- Version 3
        |
        Project.demo_version_id = Version 1

Publishing version 3 must not automatically change the public demo.

Changing the pin must be an explicit, controlled operation.

### Owner credentials

The password is stored as a bcrypt hash.

The application must never return this field through an HTTP API.

## 3.4 Constraints and indexes

- `id` is the primary key.
- `slug` is unique.
- A unique constant-expression index enforces one project.
- Composite uniqueness on `id` is maintained for project-scoped foreign keys.
- `demo_version_id` is nullable during initialization.
- The demo version foreign key is added after `workflow_versions` exists.
- The demo version must belong to the same project.

---

# 4. Table: `sessions`

## 4.1 Purpose

The `sessions` table stores browser authentication sessions.

StepPilot supports two session types:

- Owner sessions.
- Anonymous visitor sessions.

Visitors can use the public demonstration without creating an account.

Owners can access private workflow authoring and management operations.

Each browser session has an independent, randomly generated authentication
token.

Only the hash of that token is stored in PostgreSQL.

## 4.2 Columns

| Column | PostgreSQL type | Nullable | Description |
|---|---|---|---|
| `id` | UUID | No | Unique database identifier of the browser session. Used by other records to reference the session. This is not the authentication secret sent to the browser. |
| `project_id` | UUID | No | Identifies the project to which the session belongs. Used to enforce project isolation. |
| `kind` | TEXT | No | Session type. Allowed values are `owner` and `visitor`. Determines the authorization level associated with the session. |
| `token_hash` | BYTEA | No | SHA-256 digest of the opaque random session token. The raw session token is sent only in the HTTP-only cookie and is never persisted. |
| `created_at` | TIMESTAMPTZ | No | Time at which the session was created. |
| `expires_at` | TIMESTAMPTZ | No | Time at which the session expires. Authentication must reject the session after this timestamp. Visitor sessions have a maximum lifetime of 24 hours. |
| `revoked_at` | TIMESTAMPTZ | Yes | Time at which the session was explicitly revoked. NULL indicates that it has not been revoked. A revoked session must immediately stop authenticating requests. |

## 4.3 Owner and visitor sessions

### Owner session

An owner session allows:

- Reading private workflows.
- Editing drafts.
- Validating workflows.
- Publishing workflow versions.
- Starting private workflow executions.
- Inspecting owner executions.
- Managing permitted owner operations.

### Visitor session

A visitor session allows:

- Reading the pinned demo.
- Starting permitted demo scenarios.
- Inspecting runs created using that visitor session.

A visitor cannot:

- Edit workflows.
- Publish versions.
- Read owner runs.
- Read another visitor's runs.
- Access owner API operations.

## 4.4 Token handling

Session tokens contain 32 cryptographically random bytes.

The application:

1. Generates the random token.
2. Encodes it for HTTP transport.
3. Calculates its SHA-256 digest.
4. Stores only the digest.
5. Sends the original token through a secure browser cookie.

Authentication hashes the presented token and looks up its stored digest.

This reduces the impact of a database read disclosure.

## 4.5 Constraints and indexes

- `id` is the primary key.
- `project_id` references `projects.id`.
- Unique `token_hash`.
- `token_hash` must contain exactly 32 bytes.
- Composite unique `(project_id, id)` supports project-scoped foreign keys.
- `kind` is restricted to `owner` or `visitor`.
- `expires_at` must be later than `created_at`.
- `revoked_at`, when present, must not precede `created_at`.
- Index on `expires_at` supports expired-session cleanup.

The database foreign key does not establish that a referenced session is
actually a visitor session. The Go admission logic must verify its kind.

Session expiry must not automatically delete runs or owner history.

---

# 5. Table: `api_keys`

## 5.1 Purpose

The `api_keys` table stores owner-issued credentials for programmatic API
access.

API keys are intended for scripts, development tools and external
integrations.

They are separate from browser sessions.

## 5.2 Columns

| Column | PostgreSQL type | Nullable | Description |
|---|---|---|---|
| `id` | UUID | No | Unique identifier of the API key record. Used for administrative identification and revocation. This is not the secret key itself. |
| `project_id` | UUID | No | Project that owns the API key. |
| `name` | TEXT | No | Human-readable name selected by the owner, such as `Local development` or `Integration testing`. Helps identify credentials during key management. |
| `key_hash` | BYTEA | No | SHA-256 digest of the randomly generated API key. The raw key is displayed only once during creation and is never stored in plaintext. |
| `created_at` | TIMESTAMPTZ | No | Time at which the API key was created. |
| `revoked_at` | TIMESTAMPTZ | Yes | Time at which the key was revoked. NULL indicates that the key has not been revoked. Revocation immediately prevents future authentication. |

## 5.3 Authentication behaviour

API keys are generated using `crypto/rand`.

The application:

1. Generates 32 random bytes.
2. Encodes the result for display and transport.
3. Computes its SHA-256 digest.
4. Stores only the digest.
5. Displays the original secret exactly once.

Subsequent API requests use:

    Authorization: Bearer <api-key>

The application hashes the received secret and finds the matching record.

The API key grants owner-equivalent permissions in Phase 1.

It must not be accepted as a browser cookie.

## 5.4 Constraints and indexes

- `id` is the primary key.
- `project_id` references `projects.id`.
- Unique `key_hash`.
- `key_hash` must contain exactly 32 bytes.
- `revoked_at`, when present, must not precede `created_at`.

---

# 6. Table: `workflows`

## 6.1 Purpose

The `workflows` table represents reusable, editable workflow definitions.

It stores the current draft of a workflow.

A workflow is not an execution.

For example:

    Workflow: Customer onboarding

    Draft:
      1. Verify email
      2. Simulate payment
      3. Provision account
      4. Send welcome notification

The draft can be modified by the owner.

When published, a snapshot is created in `workflow_versions`.

Changing a draft must never modify an already published version.

## 6.2 Columns

| Column | PostgreSQL type | Nullable | Description |
|---|---|---|---|
| `id` | UUID | No | Stable identifier of the workflow. Remains unchanged across draft edits and published versions. |
| `project_id` | UUID | No | Project that owns the workflow. Enforces project-level ownership and isolation. |
| `slug` | TEXT | No | URL-friendly identifier of the workflow, such as `customer-onboarding` or `support-ticket`. Must be unique within a project. |
| `draft` | JSONB | No | Complete editable workflow definition. Contains the workflow name, description, declared input fields, ordered step definitions, action types and input mappings. |
| `draft_revision` | INTEGER | No | Positive, monotonically increasing revision number. Incremented whenever the draft is modified. Used to detect stale edits and concurrent modifications. |
| `created_at` | TIMESTAMPTZ | No | Time at which the workflow was created. |
| `updated_at` | TIMESTAMPTZ | No | Time at which the most recent draft modification was saved. Updated transactionally with every accepted draft edit. |

## 6.3 Draft JSONB structure

A draft uses the StepPilot workflow language.

An illustrative definition:

    {
      "schema_version": 1,
      "name": "Support ticket",
      "description": "Create a ticket title and preview.",
      "input_fields": {
        "topic": "string",
        "severity": "string"
      },
      "steps": [
        {
          "key": "title",
          "label": "Select title",
          "action": "select",
          "inputs": {
            "title": "input.topic"
          }
        },
        {
          "key": "preview",
          "label": "Preview ticket",
          "action": "select",
          "inputs": {
            "title": "steps.title.title",
            "severity": "input.severity"
          }
        }
      ]
    }

This is an example of the workflow language, not a requirement that
PostgreSQL understand or execute its internal mappings.

Go validates the definition.

The database stores the definition as JSONB.

## 6.4 Draft revisions and optimistic concurrency

Consider two browser tabs opening the same workflow.

Both initially load revision 4.

Tab A modifies and saves the workflow.

The revision becomes 5.

Tab B attempts to save its older copy with:

    expected_revision = 4

The database update must only succeed when:

    current draft_revision = expected_revision

Since the current revision is now 5, the update affects zero rows and the
application returns HTTP 409 Conflict.

This prevents silent overwrites of newer edits.

## 6.5 Constraints and indexes

- `id` is the primary key.
- `project_id` references `projects.id`.
- Unique `(project_id, slug)`.
- Unique `(project_id, id)` supports composite foreign keys.
- `draft_revision` must be positive.
- `draft` must be a JSON object.
- `created_at` must not be later than `updated_at`.
- Draft edits never update published versions.

The database stores draft content even when the draft is incomplete.

Strict workflow validation is performed before publishing.

---

# 7. Table: `workflow_versions`

## 7.1 Purpose

The `workflow_versions` table stores immutable published workflow
definitions.

A published version is an executable snapshot of a workflow draft at a
specific revision.

Every run references a specific published version.

This is essential for historical correctness.

## 7.2 Columns

| Column | PostgreSQL type | Nullable | Description |
|---|---|---|---|
| `id` | UUID | No | Unique identifier of the published workflow version. Used by runs to identify the exact definition they execute. |
| `project_id` | UUID | No | Project that owns the published version. Used to enforce same-project relationships. |
| `workflow_id` | UUID | No | Identifier of the original workflow from which this version was published. Connects the version to its editable source workflow. |
| `version_no` | INTEGER | No | Sequential published version number within the workflow. For example, the first published version is 1, the second is 2, and so on. |
| `source_revision` | INTEGER | No | Draft revision from which the immutable version was created. Prevents publishing the same draft revision more than once. |
| `definition` | JSONB | No | Complete validated workflow definition captured at publication time. It contains all metadata, input fields, ordered steps, actions and mappings needed for execution. |
| `published_at` | TIMESTAMPTZ | No | Time at which the published version was persisted successfully. |

## 7.3 Versioning example

    Workflow: customer-onboarding

    Draft revision 1
        |
        +---- Publish
                 |
                 v
             Version 1

    Draft revision 2
        |
        +---- Edit
                 |
                 v
    Draft revision 3
        |
        +---- Publish
                 |
                 v
             Version 2

Version 2 was created from draft revision 3.

Therefore:

- `version_no` represents the published release sequence.
- `source_revision` represents the exact draft revision used to produce it.

These two fields must not be treated as interchangeable.

## 7.4 Immutability

Published definitions are immutable.

The application role must have:

- SELECT permission.
- INSERT permission.

It must not have UPDATE or DELETE permission.

A new definition is published by inserting a new row.

An existing published row is never rewritten to represent a newer workflow.

## 7.5 Constraints and indexes

- `id` is the primary key.
- `(project_id, id)` is unique.
- Composite foreign key `(project_id, workflow_id)` references
  `workflows(project_id, id)`.
- Unique `(workflow_id, version_no)`.
- Unique `(workflow_id, source_revision)`.
- `version_no` must be positive.
- `source_revision` must be positive.
- `definition` must be a JSON object.

Version publication is performed transactionally.

The workflow row is locked during publication so concurrent publication
requests cannot allocate conflicting version numbers.

---

# 8. Table: `runs`

## 8.1 Purpose

The `runs` table represents one accepted execution of one published
workflow version.

It is the central execution record in StepPilot.

Each run stores:

- Which version was executed.
- Who initiated it.
- Which input was supplied.
- Its overall execution status.
- Its final output or failure.
- The timeline sequence counter.

In Phase 1, queued run records themselves form the task queue.

A separate jobs table is not required.

## 8.2 Columns

| Column | PostgreSQL type | Nullable | Description |
|---|---|---|---|
| `id` | UUID | No | Unique identifier of the workflow execution. Used to inspect the run and reference its logical steps and execution events. |
| `project_id` | UUID | No | Project that owns the execution. Required for project-level authorization and data isolation. |
| `version_id` | UUID | No | Exact immutable workflow version executed by this run. Later edits or publications cannot change the meaning of an existing execution. |
| `actor_kind` | TEXT | No | Identifies whether the run was created by an `owner` or a `visitor`. Used to determine which caller can inspect the execution. |
| `visitor_session_id` | UUID | Yes | Visitor session responsible for the execution. NULL for owner executions. Allows visitor history to be restricted to the originating session. |
| `scenario` | TEXT | No | Simulation scenario selected for execution. Allowed Phase 1 values are `normal` and `fail_provision`. Private workflow executions use `normal`. |
| `status` | TEXT | No | Overall execution lifecycle state. Allowed values: `queued`, `running`, `succeeded`, `failed` and `interrupted`. |
| `input` | JSONB | No | Exact input object accepted when the run was created. Represents the original execution input and remains unchanged during execution. |
| `output` | JSONB | Yes | Final successful workflow output. NULL when the workflow does not produce a successful final result. |
| `error_code` | TEXT | Yes | Stable machine-readable classification of the overall execution failure. NULL when there is no overall failure. |
| `error_message` | TEXT | Yes | Safe human-readable explanation of the overall execution failure. Must not disclose secrets, raw SQL errors, credentials or internal diagnostics. |
| `accepted_at` | TIMESTAMPTZ | No | Time at which StepPilot accepted and committed the execution request to PostgreSQL. Returned to clients in the initial run receipt. |
| `started_at` | TIMESTAMPTZ | Yes | Time at which the worker claimed and started processing the execution. NULL when the run has never started. |
| `finished_at` | TIMESTAMPTZ | Yes | Time at which the execution reached a terminal state. NULL while the run is queued or running. |
| `next_event_seq` | BIGINT | No | Next available event sequence number for this run. Used to allocate ordered `run_events` identifiers atomically. Initialized to 1. |

## 8.3 Run lifecycle

Phase 1 supports the following lifecycle:

    queued
      |
      v
    running
      |
      +----> succeeded
      |
      +----> failed

A startup reconciliation can also produce:

    queued  ------> interrupted

    running ------> interrupted

A run is terminal when its status is one of:

- `succeeded`
- `failed`
- `interrupted`

## 8.4 Meaning of timestamps

`accepted_at` represents admission time, not execution time.

`started_at` represents when the worker actually begins processing.

`finished_at` represents when the run reaches its terminal state.

For example:

    accepted_at = 10:00:00
    started_at  = 10:00:03
    finished_at = 10:00:05

The difference between acceptance and start represents time spent
waiting for the worker.

A queued run interrupted before being claimed may have no `started_at`.

## 8.5 Actor isolation

Owner executions have:

    actor_kind = 'owner'
    visitor_session_id = NULL

Visitor executions have:

    actor_kind = 'visitor'
    visitor_session_id = <originating visitor session UUID>

The application must verify the visitor session's actual kind and
project before accepting the execution.

Owners must not be able to inspect visitor runs.

Visitors must only inspect runs whose `visitor_session_id` matches
their currently authenticated visitor session.

This filtering must happen before pagination and child-record retrieval.

## 8.6 Scenario handling

Phase 1 supports:

- `normal`
- `fail_provision`

The public demo accepts only the server-controlled demo input and one
of these permitted scenarios.

The simulation changes the provisioning operation's outcome, not the
pinned workflow definition.

Private workflow executions always use `normal`.

No real email, payment or account provisioning operation is performed.

## 8.7 Event sequence allocation

The `next_event_seq` column makes event ordering reliable.

To allocate a new sequence number, the application performs an update
inside the same transaction as the state transition:

    UPDATE steppilot.runs
    SET next_event_seq = next_event_seq + 1
    WHERE project_id = $1
      AND id = $2
    RETURNING next_event_seq - 1;

The returned value is used as the event's `seq`.

The first allocated sequence is 1.

The application must not use `MAX(seq) + 1` or timestamps to allocate
the next event number.

## 8.8 Constraints and indexes

- `id` is the primary key.
- `(project_id, version_id)` references `workflow_versions(project_id, id)`.
- `(project_id, visitor_session_id)` references
  `sessions(project_id, id)` when a visitor session is present.
- `actor_kind` is restricted to `owner` or `visitor`.
- Owner runs must have NULL `visitor_session_id`.
- Visitor runs must have a non-NULL `visitor_session_id`.
- `scenario` is restricted to the supported Phase 1 values.
- `status` is restricted to valid lifecycle states.
- `input` must be a JSON object.
- `output`, when present, must be a JSON object.
- `next_event_seq` must be positive.
- `finished_at` must not precede `started_at`.

Expected timestamp consistency:

| Status | started_at | finished_at |
|---|---|---|
| queued | NULL | NULL |
| running | NOT NULL | NULL |
| succeeded | NOT NULL | NOT NULL |
| failed | NOT NULL | NOT NULL |
| interrupted | May be NULL | NOT NULL |

Important indexes:

- Partial FIFO index on `(accepted_at, id)` where status is `queued`.
- Owner history index scoped by project and accepted time.
- Visitor history index on `(project_id, visitor_session_id, accepted_at DESC, id DESC)`.

---

# 9. Table: `step_runs`

## 9.1 Purpose

The `step_runs` table stores the execution state of each logical step
within a particular workflow run.

It represents an individual step's execution, not the step's reusable
definition.

A workflow version defines what a step should do.

A step run stores what actually happened when the step was executed.

## 9.2 Columns

| Column | PostgreSQL type | Nullable | Description |
|---|---|---|---|
| `id` | UUID | No | Unique identifier of the logical step execution. Remains stable across attempts of the same logical step. It can also serve as a stable operation reference in future Phase 2 downstream idempotency handling. |
| `run_id` | UUID | No | Identifier of the parent workflow run. Establishes the ownership relationship between the logical step and its execution. |
| `step_key` | TEXT | No | Stable identifier of the workflow step, such as `verify`, `pay` or `provision`. Used when resolving references to the outputs of earlier steps. |
| `position` | SMALLINT | No | One-based position of the step in the original sequential workflow definition. Determines execution order in Phase 1 and display order in execution history. |
| `label` | TEXT | No | Human-readable label copied from the published definition at the time the run is created. Preserves the execution-time display name even if the editable workflow changes later. |
| `status` | TEXT | No | Current lifecycle state of the logical step. Allowed Phase 1 values: `waiting`, `running`, `succeeded`, `failed`, `interrupted` and `not_run`. |
| `resolved_input` | JSONB | Yes | Input mappings resolved for this step using the run's original input and outputs of previously successful steps. Saved before the activity executes to make the actual operation input inspectable. |
| `output` | JSONB | Yes | Validated output returned by the activity after successful completion. Stored only for successful execution. |
| `error_code` | TEXT | Yes | Stable machine-readable classification of the step failure. Used by the API and dashboard to identify the failure category. |
| `error_message` | TEXT | Yes | Safe explanation of the step's failure. Intended for developers inspecting execution history. Must not expose credentials, raw SQL errors or internal stack traces. |
| `started_at` | TIMESTAMPTZ | Yes | Time at which execution of this logical step began. NULL when the step was never started. |
| `finished_at` | TIMESTAMPTZ | Yes | Time at which the step reached a terminal state, including success, failure, interruption or not-run closure. |

## 9.3 Phase 1 step lifecycle

    waiting
      |
      v
    running
      |
      +----> succeeded
      |
      +----> failed

A startup interruption can also produce:

    running ------> interrupted

Remaining unstarted work can be closed as:

    waiting ------> not_run

## 9.4 Waiting versus not_run

These states have different meanings.

### waiting

The step has not started and the workflow has not reached a terminal
state that prevents further execution.

### not_run

The workflow has reached a terminal state without executing this step.

Example:

    Verify email       succeeded
    Process payment    succeeded
    Provision account  failed
    Send welcome       not_run

`not_run` does not mean an intentional conditional skip.

Phase 3 will introduce a distinct `skipped` state for intentionally
unselected DAG branches.

## 9.5 Resolved input

Consider:

    Run input:

    {
      "email": "demo@example.invalid",
      "plan": "Starter"
    }

A later step references:

    steps.verify.customer_id

After the verification step succeeds, the engine resolves that mapping.

The `resolved_input` for the next activity might be:

    {
      "customer_id": "C17",
      "plan": "Starter"
    }

This value is persisted before invoking the activity.

If a mapping is missing or invalid, the attempt fails safely without
claiming that an external operation occurred.

## 9.6 Output preservation

A successful step's output is stored in `output`.

Subsequent steps may reference those values.

If a later step fails, earlier successful outputs remain available
for inspection.

A failed step must not store a successful output.

## 9.7 Constraints and indexes

- `id` is the primary key.
- `run_id` references `runs.id`.
- Unique `(run_id, step_key)`.
- Unique `(run_id, position)`.
- `position` must be positive.
- `step_key` must be non-empty.
- `status` must be a supported Phase 1 state.
- `resolved_input` and `output`, when present, must be JSON objects.
- `finished_at` must not precede `started_at`.

The `run_id` index should support retrieving steps in position order.

---

# 10. Table: `step_attempts`

## 10.1 Purpose

The `step_attempts` table records individual attempts to execute a
logical step.

A logical step and an execution attempt are different concepts.

One logical step may eventually have multiple attempts.

Phase 1 only creates attempt number 1.

Phase 2 introduces bounded retries and preserves all previous attempts.

## 10.2 Columns

| Column | PostgreSQL type | Nullable | Description |
|---|---|---|---|
| `id` | UUID | No | Unique identifier of this individual execution attempt. Distinguishes one attempt from another. |
| `step_run_id` | UUID | No | Identifies the logical step execution to which this attempt belongs. Connects the attempt history to its parent step. |
| `attempt_no` | INTEGER | No | Sequential attempt number for this logical step execution. Starts at 1. Phase 1 only records one attempt; Phase 2 permits additional attempts. |
| `status` | TEXT | No | Outcome of this particular attempt. Allowed values: `running`, `succeeded`, `failed` and `interrupted`. |
| `error_code` | TEXT | Yes | Machine-readable error classification for this attempt. NULL when the attempt has no failure. |
| `error_message` | TEXT | Yes | Safe human-readable explanation of this attempt's failure. Preserves the reason for a failure even when later retries succeed. |
| `started_at` | TIMESTAMPTZ | No | Time at which the attempt began. |
| `finished_at` | TIMESTAMPTZ | Yes | Time at which the attempt reached a terminal state. NULL while the attempt is running. |

## 10.3 Example

A future Phase 2 execution could contain:

    Logical step: provision-account

    Attempt 1
        status: failed
        error: temporary timeout

    Attempt 2
        status: failed
        error: connection reset

    Attempt 3
        status: succeeded

The corresponding `step_runs` record represents the overall logical
step.

The three `step_attempts` records preserve its individual execution
history.

A successful later attempt must never erase the earlier failures.

## 10.4 Phase 1 behaviour

When the worker starts a step:

1. The step is marked `running`.
2. Attempt number 1 is inserted with status `running`.
3. The resolved input is persisted.
4. The activity runs outside the database transaction.
5. The attempt is closed as `succeeded` or `failed`.
6. Its completion is persisted with the corresponding step transition.

During startup reconciliation, an unfinished running attempt is marked
`interrupted`.

## 10.5 Constraints and indexes

- `id` is the primary key.
- `step_run_id` references `step_runs.id`.
- Unique `(step_run_id, attempt_no)`.
- `attempt_no` must be positive.
- `status` is restricted to valid attempt states.
- `started_at` must exist.
- `finished_at`, when present, must not precede `started_at`.

An index on `(step_run_id, attempt_no)` supports ordered attempt history.

---

# 11. Table: `run_events`

## 11.1 Purpose

The `run_events` table stores an ordered history of significant lifecycle
events associated with a workflow execution.

It allows developers to understand what happened during a run without
having to reconstruct the history from the latest status alone.

The event history is append-only.

Existing events must not be rewritten or deleted by normal application
operations.

## 11.2 Columns

| Column | PostgreSQL type | Nullable | Description |
|---|---|---|---|
| `run_id` | UUID | No | Identifier of the workflow run associated with the event. |
| `seq` | BIGINT | No | Monotonically increasing sequence number within the run. Combined with `run_id`, forms the primary key. Determines authoritative event ordering. |
| `event_type` | TEXT | No | Stable identifier describing the event, such as `run.queued`, `run.started`, `step.started`, `step.succeeded` or `step.failed`. |
| `step_key` | TEXT | Yes | Identifier of the workflow step associated with the event. NULL for run-level events and populated for step-level events. |
| `message` | TEXT | Yes | Safe human-readable explanation of the event. May be NULL in the database, although the API should supply a safe non-empty message when returning events. |
| `occurred_at` | TIMESTAMPTZ | No | Time at which the event occurred. Used for display and debugging. Sequence number, not timestamp, determines authoritative ordering. |

## 11.3 Event examples

Run-level events:

- `run.queued`
- `run.started`
- `run.succeeded`
- `run.failed`
- `run.interrupted`

Step-level events:

- `step.started`
- `step.succeeded`
- `step.failed`
- `step.not_run`
- `step.interrupted`

## 11.4 Example timeline

    Run: 1042

    Seq 1   run.queued
    Seq 2   run.started
    Seq 3   step.started       verify
    Seq 4   step.succeeded    verify
    Seq 5   step.started       pay
    Seq 6   step.succeeded    pay
    Seq 7   step.started       provision
    Seq 8   step.failed        provision
    Seq 9   step.not_run       welcome
    Seq 10  run.failed

The timeline makes partial execution and failure reasons understandable.

## 11.5 Why not use timestamps alone?

Two events may occur close together or receive identical timestamps.

Timestamps also do not provide a safe concurrency mechanism for allocating
unique event positions.

The `seq` field provides deterministic ordering.

The run's `next_event_seq` counter allocates event numbers transactionally.

## 11.6 Constraints and indexes

- Composite primary key `(run_id, seq)`.
- `run_id` references `runs.id`.
- Composite foreign key `(run_id, step_key)` references
  `step_runs(run_id, step_key)`.
- The composite step foreign key is deferred until transaction commit.
- `seq` must be positive.
- `event_type` must not be empty.
- `occurred_at` must exist.

The composite step foreign key allows run-level events to have a NULL
`step_key`.

The event history is queried in ascending sequence order for a run.

---

# 12. Important Database Constraints

Database constraints protect fundamental application invariants.

The Go application should validate requests and state transitions, but
the database must also prevent invalid relationships and corrupted
records where possible.

## 12.1 Primary keys

Every table uses a UUID primary key except `run_events`, which uses a
composite primary key.

UUIDs make record identifiers independently unique and convenient for
API references.

They are not authorization mechanisms. Access checks must always be
performed independently.

## 12.2 Foreign keys

Important relationships:

| Child table | Foreign key | Parent |
|---|---|---|
| `sessions` | `project_id` | `projects.id` |
| `api_keys` | `project_id` | `projects.id` |
| `workflows` | `project_id` | `projects.id` |
| `workflow_versions` | `(project_id, workflow_id)` | `workflows(project_id, id)` |
| `runs` | `(project_id, version_id)` | `workflow_versions(project_id, id)` |
| `runs` | `(project_id, visitor_session_id)` | `sessions(project_id, id)` |
| `step_runs` | `run_id` | `runs.id` |
| `step_attempts` | `step_run_id` | `step_runs.id` |
| `run_events` | `run_id` | `runs.id` |
| `run_events` | `(run_id, step_key)` | `step_runs(run_id, step_key)` |

Composite foreign keys prevent records from referencing another
project's resources.

## 12.3 Unique constraints

| Table | Unique constraint |
|---|---|
| `projects` | `slug` |
| `projects` | Single-project constant-expression index |
| `sessions` | `token_hash` |
| `sessions` | `(project_id, id)` |
| `api_keys` | `key_hash` |
| `workflows` | `(project_id, slug)` |
| `workflows` | `(project_id, id)` |
| `workflow_versions` | `(workflow_id, version_no)` |
| `workflow_versions` | `(workflow_id, source_revision)` |
| `workflow_versions` | `(project_id, id)` |
| `step_runs` | `(run_id, step_key)` |
| `step_runs` | `(run_id, position)` |
| `step_attempts` | `(step_run_id, attempt_no)` |
| `run_events` | `(run_id, seq)` primary key |

## 12.4 JSONB constraints

The following columns must contain JSON objects:

- `workflows.draft`
- `workflow_versions.definition`
- `runs.input`
- `runs.output`, when present
- `step_runs.resolved_input`, when present
- `step_runs.output`, when present

Database checks ensure the top-level JSONB value is an object.

Detailed semantic validation belongs in the Go workflow validator.

PostgreSQL should not contain workflow execution logic.

## 12.5 Timestamp consistency

The database must reject invalid lifecycle timestamp combinations.

### Runs

| Status | started_at | finished_at |
|---|---|---|
| queued | NULL | NULL |
| running | NOT NULL | NULL |
| succeeded | NOT NULL | NOT NULL |
| failed | NOT NULL | NOT NULL |
| interrupted | Nullable | NOT NULL |

A queued run can be interrupted during startup reconciliation without
ever being claimed by the worker.

### Step runs

| Status | started_at | finished_at |
|---|---|---|
| waiting | NULL | NULL |
| running | NOT NULL | NULL |
| succeeded | NOT NULL | NOT NULL |
| failed | NOT NULL | NOT NULL |
| interrupted | NOT NULL | NOT NULL |
| not_run | NULL | NOT NULL |

### Step attempts

| Status | started_at | finished_at |
|---|---|---|
| running | NOT NULL | NULL |
| succeeded | NOT NULL | NOT NULL |
| failed | NOT NULL | NOT NULL |
| interrupted | NOT NULL | NOT NULL |

For every record, `finished_at` must not precede `started_at` when both
timestamps exist.

---

# 13. Indexing Strategy

Indexes are designed around actual Phase 1 application queries.

We avoid indexing every column because indexes increase database storage
and write overhead.

## 13.1 Projects

| Index | Purpose |
|---|---|
| Unique `slug` | Project identification |
| Unique constant-expression index | Enforce one project |
| Primary key | Project lookup |

## 13.2 Sessions

| Index | Purpose |
|---|---|
| Unique `token_hash` | Authentication lookup |
| `expires_at` | Expired-session cleanup |
| `(project_id, id)` | Project-scoped foreign keys |

## 13.3 API keys

| Index | Purpose |
|---|---|
| Unique `key_hash` | Bearer key authentication |

## 13.4 Workflows

| Index | Purpose |
|---|---|
| `(project_id, slug)` unique | Workflow lookup within the project |
| `(project_id, id)` unique | Composite foreign keys |

## 13.5 Workflow versions

| Index | Purpose |
|---|---|
| `(workflow_id, version_no)` unique | Published version lookup and ordering |
| `(workflow_id, source_revision)` unique | Prevent duplicate publication of a draft revision |
| `(project_id, id)` unique | Same-project version references |

## 13.6 Runs

| Index | Purpose |
|---|---|
| Partial `(accepted_at, id)` WHERE `status = 'queued'` | FIFO worker claiming |
| `(project_id, visitor_session_id, accepted_at DESC, id DESC)` for visitor history | Session-scoped visitor run listing |

The FIFO partial index contains only queued runs.

Once a run leaves the queued state, it no longer needs to be present in
that index.

## 13.7 Step runs

| Index | Purpose |
|---|---|
| `(run_id, position)` unique | Retrieve steps in workflow order |
| `(run_id, step_key)` unique | Find a specific logical step |

## 13.8 Step attempts

| Index | Purpose |
|---|---|
| `(step_run_id, attempt_no)` unique | Retrieve attempts in order |

## 13.9 Run events

| Index | Purpose |
|---|---|
| `(run_id, seq)` primary key | Retrieve ordered run history |

Avoid adding speculative indexes until query patterns and measurements
justify them.

---

# 14. Transaction and Consistency Requirements

Several database operations must be transactional.

The application must never report success before the corresponding
database transaction commits successfully.

## 14.1 Workflow publication

Publication must:

1. Lock the project-scoped workflow row.
2. Check the expected draft revision.
3. Validate the locked draft.
4. Check whether that revision has already been published.
5. Calculate the next version number.
6. Insert the immutable workflow version.
7. Commit.

Concurrent publication of the same source revision must not create
duplicate versions.

## 14.2 Run admission

Run admission must:

1. Authenticate and authorize the caller.
2. Lock the singleton project row.
3. Recheck relevant visitor-session validity.
4. Check the pinned demo or selected private version.
5. Check rate and queue limits.
6. Insert the queued run.
7. Insert all ordered waiting step records.
8. Insert the initial `run.queued` event.
9. Commit.

No partial execution record should remain if admission fails.

Phase 1 deliberately does not promise start-request deduplication.
Repeated identical requests create distinct runs.

## 14.3 Step start

The worker must:

1. Lock the parent run.
2. Lock the next logical step.
3. Verify that all preceding steps have succeeded.
4. Resolve the step input.
5. Save `resolved_input`.
6. Mark the step as running.
7. Create attempt number 1.
8. Append `step.started`.
9. Commit.

The activity executes only after the transaction commits.

No database transaction remains open during an external or simulated
activity execution.

## 14.4 Step completion

When an activity returns, the application must:

1. Begin a fresh bounded transaction.
2. Lock the parent run.
3. Verify the expected active step and attempt.
4. Save the attempt outcome.
5. Save the step outcome and validated output.
6. Append the appropriate event.
7. Update overall run state if this is the final step or a failure.
8. Commit.

For Phase 1, successful completion of a step is committed before the
next step begins.

If a step fails, all remaining waiting steps are closed as `not_run`,
with corresponding events.

## 14.5 Event append

The event counter update and event insertion must belong to the same
transaction.

If event insertion fails, the associated state change and sequence
allocation must roll back.

Events are never appended using:

    SELECT MAX(seq) + 1

## 14.6 Run detail reads

Run detail consists of:

- Parent run.
- Frozen workflow version.
- Step records.
- Attempt records.
- Event history.

The endpoint reads these using a short read-only REPEATABLE READ
transaction.

The run must be authorized before child records are accessed.

Fixed queries should avoid N+1 queries and row multiplication caused
by joining several one-to-many relationships together.

---

# 15. Data Retention and Deletion

Execution evidence is important.

Normal application operations must not delete published workflow
versions or rewrite execution history.

Phase 1 permits controlled cleanup of expired visitor data.

The cleanup process:

1. Finds expired visitor sessions.
2. Deletes only eligible terminal visitor runs.
3. Deletes their child step runs, attempts and run events through
   run-level cascading relationships.
4. Deletes expired sessions only when no runs still reference them.

Important rules:

- Never delete active runs.
- Never delete owner execution history through visitor cleanup.
- Never cascade session expiry directly into runs.
- Never allow normal application operations to delete published versions.
- Never silently delete unfinished work.

The project row and its default records are not part of routine cleanup.

---

# 16. PostgreSQL Comments and Metadata

Every application table and every application column must have a useful
PostgreSQL COMMENT.

Examples:

    COMMENT ON TABLE steppilot.workflow_versions IS
    'Immutable published snapshots of workflow definitions. Every execution references a specific published version.';

    COMMENT ON COLUMN steppilot.workflow_versions.source_revision IS
    'Draft revision from which this immutable published workflow version was created. A given workflow revision may be published only once.';

    COMMENT ON COLUMN steppilot.runs.version_id IS
    'Exact immutable workflow version executed by this run. Later draft edits and publications must not change the execution semantics of existing runs.';

    COMMENT ON COLUMN steppilot.step_runs.resolved_input IS
    'Input mapping resolved from the original run input and successful outputs of earlier steps. Preserved for execution inspection and debugging.';

    COMMENT ON COLUMN steppilot.runs.next_event_seq IS
    'Next available sequence number for this run event history. Allocated transactionally to preserve unique ordering.';

Comments must explain actual application semantics.

Avoid generic comments such as:

    'Identifier of the record.'

A new developer should understand why a column exists, what it represents,
and how the application uses it.

Comments are maintained in the corresponding database migration so they
remain reproducible.

---

# 17. Application Permission Model

The `steppilot_app` role does not own the schema or its objects.

The application role receives permissions through explicit grants.

## 17.1 Intended Phase 1 permissions

| Table | SELECT | INSERT | UPDATE | DELETE |
|---|---|---|---|---|
| `projects` | Yes | No | Demo pin column for row locking | No |
| `sessions` | Yes | Yes | Revocation only, restricted by RLS | Expired sessions only |
| `api_keys` | Authentication columns only | No | No | No |
| `workflows` | Yes | Yes | Draft, revision and updated timestamp | No |
| `workflow_versions` | Yes | Yes | No | No |
| `runs` | Yes | Yes | Execution lifecycle fields | Terminal expired-visitor runs only |
| `step_runs` | Yes | Yes | Execution lifecycle fields | No direct deletion |
| `step_attempts` | Yes | Yes | Attempt lifecycle fields | No direct deletion |
| `run_events` | Yes | Yes | No | No direct deletion |

This is the intended permission model, not a claim that PostgreSQL
supports column-level lifecycle invariants automatically.

Use column-level grants where practical, and verify guarded transitions
in Go.

Row-level security and carefully scoped database privileges must prevent
unauthorized destructive operations.

Go authorization must still verify the authenticated actor for every
request, including all list, detail and child-record queries.

## 17.2 Administrator-only operations

Only the administrator/migration role may:

- Create or alter tables.
- Create indexes.
- Add or remove constraints.
- Apply migrations.
- Change schema ownership.
- Manage database roles.

The running Go process must never attempt to repair missing schema
permissions by connecting as an administrator.

---

# 18. Phase 1 Execution Example

The following example illustrates how the database stores an
onboarding execution that fails during account provisioning.

## 18.1 Published workflow

    Customer onboarding — Version 1

    1. Verify email
    2. Simulate payment
    3. Provision account
    4. Send welcome notification

## 18.2 Run record

    runs:

    id            = <run UUID>
    version_id    = <version 1 UUID>
    status        = failed
    scenario      = fail_provision
    input         = {"email":"demo@example.invalid","plan":"Starter"}
    output        = NULL
    error_code    = <safe failure category>
    accepted_at   = <timestamp>
    started_at    = <timestamp>
    finished_at   = <timestamp>

## 18.3 Step records

    step_runs:

    position  step_key   status
    --------  ---------  ---------
    1         verify     succeeded
    2         pay        succeeded
    3         provision  failed
    4         welcome    not_run

## 18.4 Attempt records

    step_attempts:

    step_key    attempt_no  status
    ---------   ----------  ---------
    verify      1           succeeded
    pay         1           succeeded
    provision   1           failed

The `welcome` step has zero attempts because it was never started.

## 18.5 Event history

    run_events:

    1   run.queued
    2   run.started
    3   step.started       verify
    4   step.succeeded    verify
    5   step.started       pay
    6   step.succeeded    pay
    7   step.started       provision
    8   step.failed        provision
    9   step.not_run       welcome
    10  run.failed

This evidence allows a developer to understand exactly what happened.

The failure does not erase previously successful steps or their outputs.

---

# 19. Future Schema Evolution

The Phase 1 schema is designed to provide stable identities and
relationships for future functionality.

However, future capabilities must be introduced through additive,
versioned migrations when they become necessary.

The following are design directions, not Phase 1 implementation
requirements.

## 19.1 Phase 2 — Reliable execution

Potential additions to `step_runs`:

| Column | Purpose |
|---|---|
| `available_at` | Earliest time the step becomes eligible for execution. Supports delayed retry scheduling. |
| `lease_owner` | Identifies the worker that currently owns the step execution. |
| `lease_expires_at` | Time at which the current worker lease expires. |
| `heartbeat_at` | Records the latest worker heartbeat. |
| `lease_generation` | Monotonically increasing fencing token used to reject stale worker writes. |

Potential additions:

- `run_idempotency_keys` for caller-scoped start-request deduplication.
- Explicit transient/permanent/ambiguous failure classifications.
- Dead-letter inspection and intervention support.

Important distinction:

A start idempotency key identifies a logical request to create a run.

A downstream operation ID identifies a logical side effect associated
with one step in one run.

They are separate concepts.

The `step_runs.id` UUID is a candidate stable downstream operation
reference across attempts of the same logical step.

Fresh runs must receive different operation references.

These mechanisms provide duplicate safety only when the downstream
service cooperates.

They do not guarantee universal exactly-once external effects.

## 19.2 Phase 3 — DAGs and triggers

Potential schema changes:

- Add a `skipped` step state for intentionally unselected branches.
- Extend versioned workflow definitions to contain DAG dependencies.
- Introduce dependency records if normalized storage becomes useful.
- Add schedule and schedule-occurrence records.
- Add webhook endpoint configuration.
- Add received-event identifiers for webhook deduplication.
- Persist delayed wake-up information.

The existing `step_runs` primary identifier and run relationship
remain useful.

The `position` field can continue supporting deterministic display
ordering without being treated as the dependency model.

The workflow definition's `schema_version` allows the executable
language to evolve independently of database schema versions.

## 19.3 Phase 4 — Operability and security

Potential additional tables:

| Table concept | Purpose |
|---|---|
| Project memberships | Multiple users and project-specific roles |
| Project secrets | Encrypted external integration credentials |
| Outbox events | Durable external notification publication |
| Resource usage | Usage and quota accounting |
| Audit records | Administrative and security-sensitive activity |

Saga compensation will require independently tracked compensating
operations with their own stable operation references and execution
history.

The outbox will record notification intent transactionally and allow
a separate dispatcher to deliver events safely.

These additions must be implemented through new migrations rather
than prematurely included in the Phase 1 schema.

---

# 20. Migration and Schema Maintenance Rules

All schema changes must be version-controlled.

The initial migration is:

    db/migrations/00001_core.sql

Use Goose migration versioning.

Future database changes must introduce new migrations.

Examples:

    00001_core.sql
    00002_add_step_leases.sql
    00003_add_run_idempotency.sql

The filenames above are illustrative future names, not existing
migrations.

Rules:

1. Bootstrap creates the schema and restricted application role.
2. Migrations create application tables and indexes.
3. Migrations run under an administrative connection.
4. The application connects using `steppilot_app`.
5. The application never runs schema migrations during normal startup.
6. Existing published workflow versions are never rewritten by migrations.
7. Destructive migration testing is restricted to disposable databases.
8. Every schema migration must update PostgreSQL comments and this
   documentation.
9. The actual migration and this document must remain consistent.

---

# 21. Important Phase 1 Guarantees and Limitations

The database schema preserves execution evidence but does not by itself
guarantee successful recovery.

Phase 1 guarantees, once correctly implemented and tested:

- Accepted runs are persisted.
- Each run references an immutable published version.
- Logical steps have independent execution records.
- Attempts are preserved.
- Completed step outputs are retained.
- Execution events have deterministic ordering.
- Unfinished work is explicitly marked interrupted during controlled
  startup reconciliation.
- Interrupted work is not silently replayed.

Phase 1 does not guarantee:

- Automatic retries.
- Automatic recovery of interrupted work.
- Exactly-once execution.
- Duplicate suppression of start requests.
- Distributed worker coordination.
- Exactly-once external side effects.
- Automatic compensation of previous operations.

These limitations are intentional.

StepPilot will add stronger execution guarantees in Phase 2, after the
initial sequential execution model is implemented and tested.

---

# 22. Definition of a Correct Database Implementation

The Phase 1 database implementation is considered complete only when:

- All nine application tables exist in the private `steppilot` schema.
- All primary keys and foreign keys are present.
- All important unique constraints are enforced.
- Lifecycle timestamp constraints are enforced.
- Required indexes are present.
- Table and column descriptions exist in PostgreSQL metadata.
- `steppilot_app` cannot create schema objects.
- The application role has only the explicitly granted privileges.
- A clean migration succeeds.
- Running the migration a second time changes nothing.
- The Go application can connect using the restricted account.
- The Go application cannot access unauthorized schema objects.
- Database migrations and the schema documentation agree.

**The schema is not considered verified merely because the SQL file
exists or the migration command reports success.**

It must be tested against a fresh database and through the actual
restricted application role.