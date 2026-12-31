# StepPilot

**A developer-first workflow orchestration engine built in Go.**

StepPilot is an API-driven platform being developed for defining,
validating, publishing, executing, and inspecting multi-step workflows.

It explores the engineering challenges behind reliable asynchronous
execution, including execution state management, worker coordination,
persistence, retries, idempotency, and failure recovery.

The orchestration engine is being implemented from scratch rather than
wrapping an existing workflow orchestration framework.

> **Development status**
>
> Phase 1 backend implementation and verification are complete through M7.
> StepPilot is a self-hostable sequential workflow sandbox with 20 implemented
> HTTP operations, editable drafts, immutable versions, and a PostgreSQL-backed
> FIFO queue served by one background worker.
>
> Linux CI is on `main`, and hosted PostgreSQL verification passed from a local
> Go executable. Final review, branch CI and merge of `feat/hosted-postgres`
> remain pending.
>
> The frontend and public HTTPS application deployment are pending. Distributed
> execution and durable recovery are future Phase 2 work.

## Project goals

- Define reusable workflows through structured definitions.
- Validate and publish immutable workflow versions.
- Execute workflows asynchronously.
- Persist execution history and individual step attempts.
- Make failures observable and understandable.
- Introduce durable execution and recovery incrementally.
- Maintain explicit security and consistency boundaries.

## Architecture

StepPilot initially follows a modular monolith architecture.

PostgreSQL is the source of truth for workflow definitions and
execution evidence. The application uses explicit SQL through pgx
rather than an ORM.

Separate services and additional infrastructure will be introduced
only when justified by actual requirements.

## Repository structure

```text
step-pilot/
├── .github/
│   └── workflows/
│       └── ci.yml           # Automated backend verification
├── api/
│   └── openapi.yaml         # HTTP contract and examples
├── backend/
│   ├── cmd/
│   │   └── steppilot/       # Server and offline administration commands
│   ├── internal/
│   │   ├── action/          # Action registry and implementations
│   │   ├── admin/           # Offline initialization and API key management
│   │   ├── auth/            # Passwords, credentials, sessions and CSRF
│   │   ├── config/          # Runtime and offline administration configuration
│   │   ├── engine/          # Sequential workflow execution
│   │   ├── httpapi/         # HTTP handlers, authentication and actor checks
│   │   ├── identity/        # Actor and ownership rules
│   │   ├── page/            # Cursor pagination
│   │   ├── postgres/        # Database connections and transactions
│   │   ├── run/             # Admission, persistence, history and retention
│   │   ├── worker/          # Background execution worker
│   │   └── workflow/        # Drafts, validation and publication
│   ├── go.mod
│   └── go.sum
├── db/
│   ├── bootstrap.sql        # Local and disposable CI database bootstrap
│   ├── bootstrap-supabase.sql # Private schema and restricted role on Supabase
│   └── migrations/          # Version-controlled SQL migrations
├── docs/
│   ├── hosted-postgres.md   # Hosted PostgreSQL setup and smoke test
│   └── schema.md            # Database data dictionary
├── examples/
│   ├── onboarding.json      # Customer onboarding workflow
│   ├── support-ticket.json  # Support-ticket workflow
│   ├── normal.json          # Successful demo request
│   ├── fail-provision.json  # Demo failure request
│   └── ticket-run.json      # Private run request template
├── compose.yaml
├── .env.example
├── .gitignore
└── README.md
```

## Current implementation

- Go HTTP server using the standard library.
- Liveness and readiness endpoints.
- Graceful HTTP server shutdown.
- PostgreSQL 17 through Docker Compose.
- Hosted PostgreSQL support verified on Supabase through its IPv4-compatible
  session pooler, using verified TLS and separate administrator and runtime roles.
- Private PostgreSQL schema containing nine application tables.
- Database migrations managed using Goose.
- Restricted application database role.
- Primary keys, foreign keys, unique constraints and lifecycle checks.
- Column-level database privileges.
- Row-level policies for session revocation and visitor-data retention.
- Database table and column descriptions.
- Validated environment-based runtime configuration.
- PostgreSQL connection pooling through pgxpool.
- Database connectivity, identity and schema checks during startup.
- Offline project and demo initialization, plus owner API key creation and revocation.
- Owner passwords are hashed using bcrypt. Browser sessions and API keys use opaque,
  cryptographically random credentials. PostgreSQL stores SHA-256 digests
  of the credential bytes.
- Isolated visitor and owner browser sessions, exact Origin and CSRF checks,
  and process-local authentication throttling.
- Automated HTTP handler and configuration validation tests.
- Versioned workflow definition format using JSON.
- Generic registry of supported actions and their input/output contracts.
- Deterministic simulated onboarding operations.
- Configurable field-selection action.
- Workflow definition and execution-input validation.
- Validation of references between ordered workflow steps.
- Sequential execution independent of HTTP and database infrastructure.
- Resolution of workflow inputs and previous step outputs.
- Stop-on-failure execution semantics.
- Run and step deadlines using Go contexts.
- Execution recording through a persistence-independent interface.
- Automated tests for successful execution, failed execution,
  invalid definitions, invalid inputs, timeouts and recording failures.
- Two unrelated workflow examples executed through the same engine.
- Transactional workflow admission with global queue capacity and per-visitor quotas.
- PostgreSQL-backed FIFO execution queue.
- Background workflow execution using a single worker.
- Persistent logical step and attempt history.
- Guarded execution state transitions.
- Transactionally ordered execution events.
- Actor-scoped execution-detail retrieval.
- Consistent execution-history snapshots using REPEATABLE READ.
- Startup reconciliation of unfinished queued and running executions.
- Worker-aware readiness and graceful shutdown.
- Fail-stop behaviour after detected storage failures.
- Worker-integrated visitor-data retention with bounded cleanup batches.
- PostgreSQL integration tests for authentication, actor isolation, retention,
  authoring, execution and runtime lifecycle.

## HTTP API

The [OpenAPI contract](api/openapi.yaml) defines request bodies, response shapes,
error codes and credential requirements for the running server.

| Access | Operations |
|---|---|
| Public health | `GET /livez` and `GET /readyz` |
| Public session creation with trusted Origin | `POST /api/v1/sessions/owner` takes `login` and `password`. `POST /api/v1/sessions/visitor` takes `{}`. Both take JSON and issue a browser cookie. |
| Browser session only | `GET /api/v1/session` restores the session kind, expiry and CSRF token. `DELETE /api/v1/session` revokes the stored session and expires the cookie. |
| Owner or visitor | Read and run the pinned demo, list visible runs and inspect a visible run. |
| Owner only | Browse actions, manage drafts, validate, publish, read versions and start private runs. |

Use the `steppilot_session` cookie for browser sessions or
`Authorization: Bearer <owner-api-key>` on routes that accept owner API keys.
The server derives the project, actor role and visitor identity from the verified
credential. Send one credential per protected request. Mixing credentials or
repeating the session cookie or Authorization header returns `400`. Missing,
invalid, expired or revoked credentials on protected routes return `401`.
Authentication storage failures return `503`.

The session cookie is host-only with `HttpOnly`, `SameSite=Strict` and `Path=/`.
Hosted mode adds `Secure` and requires an HTTPS `PUBLIC_ORIGIN`. Cookie-authenticated
mutations require one `Origin` header exactly matching `PUBLIC_ORIGIN` and one
`X-CSRF-Token` header carrying the session's `csrf_token`. Session creation requires
the trusted Origin with no prior session or CSRF token. A bearer key cannot create,
inspect or revoke browser sessions. Bearer authentication on eligible routes works
without either browser header. The raw session credential travels in the cookie.

Owner credentials see owner history, and each visitor sees only runs from its
own session. A request for another actor's run returns `404`. Run, workflow and
version lists return `items` and `next_cursor`, newest first. The default page size
is 20 (range 1–50). A null cursor ends the list.

### Create → Edit → Validate → Publish → Execute → Inspect

Use an owner API key or sign in through `POST /api/v1/sessions/owner` and send the
issued cookie on each request. For cookie-authenticated writes, send the trusted
Origin and the CSRF token from login or `GET /api/v1/session`. Use `application/json`
for each request body. The [OpenAPI contract](api/openapi.yaml) includes request examples.

1. **Create** a workflow with a unique slug and a schema-version-1 draft.
   An incomplete draft can have empty `input_fields` and `steps`. Creation
   returns `201`, a `Location` and `draft_revision` 1.
2. **Edit** by replacing the complete draft. Send its current revision as
   `expected_revision`. Each save increments the revision. Stale edits,
   validation requests and publications return `409`.
3. **Validate** the saved revision without changing it. Check `valid` and
   `issues` even on `200`. For example, a reference to a later step can
   be saved but fails strict validation.
4. **Publish** the expected revision. The server checks it again and
   returns `201` with the immutable version and its `Location`. Draft revision
   3 can become version 1. Republishing that revision returns `409`.
   Publishing leaves the demo pin and historical run definitions intact.
5. **Execute** a private workflow by supplying its published `version_id`
   and exact string inputs. Demo starts take only a scenario. A `202`
   receipt confirms admission. Identical requests can create separate runs.
6. **Inspect** the run at the receipt's `Location`. The worker may have
   advanced by the first read. A successful read returns `200` even for
   a failed run. Inspect step outputs, attempts and ordered events to
   identify the failure and the steps closed as `not_run`.

## Technology

| Component | Technology |
|---|---|
| Backend | Go |
| HTTP | Go `net/http` |
| Logging | Go `log/slog` |
| Database | PostgreSQL 17 |
| Database driver | pgx/v5 |
| Connection pooling | pgxpool |
| Database migrations | Goose |
| Local infrastructure | Docker Compose |
| Version control | Git |
| Frontend | Planned |

## Getting started

The following instructions use Windows CMD.

### 1. Prerequisites

- Go version supported by `backend/go.mod`
- Git
- Docker with Docker Compose
- PostgreSQL command-line client (`psql`)
- Goose v3.30.2

Install Goose if necessary:

```cmd
go install github.com/pressly/goose/v3/cmd/goose@v3.30.2
goose -version
```

Ensure the Go binary installation directory is available on PATH.

### 2. Start PostgreSQL

From the repository root:

```cmd
copy .env.example .env
```

For a fresh installation, edit `.env` and provide a strong, unique
`POSTGRES_PASSWORD`.

Never commit or share this file.

Start the database:

```cmd
docker compose up -d db
docker compose ps
```

Wait until the database container is healthy.

The development database is exposed only on:

```text
127.0.0.1:5433
```

PostgreSQL data is preserved in a Docker volume.

Running `docker compose down` retains the database volume.
Running `docker compose down -v` deletes its data.

Changing the environment-file password after database initialization
does not change the existing PostgreSQL role password.

### 3. Bootstrap the database

Run the bootstrap script using the database administrator:

```cmd
psql -h 127.0.0.1 -p 5433 -U postgres -d steppilot -v ON_ERROR_STOP=1 -f db\bootstrap.sql
```

The bootstrap creates the private `steppilot` schema and the restricted
`steppilot_app` runtime role.

Connect as the administrator:

```cmd
psql -h 127.0.0.1 -p 5433 -U postgres -d steppilot
```

For a fresh installation, set an independent application-role password:

```sql
\password steppilot_app
```

Exit the PostgreSQL session:

```sql
\q
```

The running application must never connect using the administrator role.

### 4. Apply database migrations

Create a private local directory:

```cmd
if not exist .local mkdir .local
```

Use a local editor to create a temporary PostgreSQL password file in
`.local`. Enter one line with five colon-separated fields in order
(`127.0.0.1`, `5433`, `steppilot`, `postgres`, and the administrator
password). Escape colons and backslashes in the password with a backslash.

Restrict file access to your Windows account. The `.local/` directory
is excluded from Git.

Configure the temporary migration environment. At each password-file
prompt below, enter the full path without surrounding quotes.

```cmd
set "PGPASSWORD="
set "PGPASSFILE="
set /p "PGPASSFILE=Temporary migration password file path: "
set "GOOSE_DRIVER=postgres"
set "GOOSE_DBSTRING=postgres://postgres@127.0.0.1:5433/steppilot?sslmode=disable"
```

Apply and inspect migrations:

```cmd
goose -env=none -dir db/migrations -table steppilot.goose_db_version up
goose -env=none -dir db/migrations -table steppilot.goose_db_version status
```

Clear the temporary administrative environment:

```cmd
set "GOOSE_DRIVER="
set "GOOSE_DBSTRING="
set "PGPASSFILE="
```

Remove the temporary migration password file after use.

Database migrations are an offline administrative operation.
The application does not automatically apply migrations during startup.

See [Database Schema Documentation](docs/schema.md) for the complete
data dictionary, relationships and database constraints.

### 5. Initialize the project offline

From the repository root, create a temporary private administrator password file
in `.local` using the migration format above. Use the `steppilot` database, the
`postgres` administrator and the local loopback host and port. Restrict access to
your Windows account. Enter the file's full path without surrounding quotes when
prompted.

```cmd
set "PGPASSWORD="
set "PGSERVICE="
set "PGPASSFILE="
set /p "PGPASSFILE=Temporary administrator password file path: "
set "APP_ENV=local"
set "ADMIN_DATABASE_URL=postgres://postgres@127.0.0.1:5433/steppilot?sslmode=disable"
cd backend
go run ./cmd/steppilot init
```

In the interactive terminal, enter the owner login, then enter and confirm the
owner password at the hidden prompts. The login is trimmed and must contain 1–100
characters without control characters. The password must be valid UTF-8, contain
at least 15 characters, fit within 72 bytes and contain no NUL bytes. StepPilot
stores its bcrypt hash. Keep passwords out of command arguments and committed
configuration.

Initialization validates the included onboarding definition and atomically creates
the project, onboarding draft, first published version and demo pin. Running `init`
again after successful initialization leaves the credentials and demo pin intact.

To issue an owner API key, run this command from `backend` in the same administrator
environment and enter a name when prompted.

```cmd
go run ./cmd/steppilot key create
```

Save the key ID for future revocation. The interactive terminal displays the secret
once. Store it securely. PostgreSQL stores the credential's SHA-256 digest, so the
secret cannot be retrieved again. To revoke it, substitute the displayed UUID for
`KEY_ID`.

```cmd
go run ./cmd/steppilot key revoke KEY_ID
```

After offline administration, delete the temporary administrator password file and
clear the administrator environment before configuring the runtime connection.

```cmd
set "ADMIN_DATABASE_URL="
set "APP_ENV="
set "PGPASSFILE="
cd ..
```

### 6. Configure the backend

Create a separate runtime password file in `.local` in the same format.
Use `127.0.0.1`, port `5433`, database `steppilot`, role `steppilot_app`
and the independent password assigned to that role.

Restrict file access to your Windows account.

From the repository root, configure the current CMD session:

```cmd
set "PGPASSWORD="
set "PGSERVICE="
set "PGPASSFILE="
set /p "PGPASSFILE=Runtime password file path: "

set "APP_ENV=local"
set "HTTP_ADDR=127.0.0.1:8080"
set "PUBLIC_ORIGIN=http://127.0.0.1:8080"
set "DB_MAX_CONNS=5"
set "DATABASE_URL=postgres://steppilot_app@127.0.0.1:5433/steppilot?sslmode=disable"
```

The local database connection uses loopback.

### 7. Run the backend

In the same configured CMD session:

```cmd
cd backend
go mod download
go test ./...
go vet ./...
go run ./cmd/steppilot serve
```

The application verifies configuration, PostgreSQL connectivity,
database identity and required schema access before opening its
HTTP server.

The server listens on:

```text
http://127.0.0.1:8080
```

### 8. Check application health

Open another terminal:

```cmd
curl.exe -i http://127.0.0.1:8080/livez
```

Expected: HTTP 200.

```json
{"status":"ok"}
```

Check readiness:

```cmd
curl.exe -i http://127.0.0.1:8080/readyz
```

After offline initialization, start the server and expect HTTP 200 from
`/readyz` once startup reconciliation succeeds, the worker is active and
the database readiness probe passes. Starting against a freshly migrated
database without a demo pin leaves liveness at HTTP 200 and readiness at
HTTP 503, with execution disabled. Restart the server after offline
initialization if it was started before the demo pin existed.

Detected storage failures disable readiness and stop new worker
claims. The worker is not restarted automatically in Phase 1.

Press Ctrl+C in the server terminal to shut it down gracefully.

## Hosted PostgreSQL

Docker Compose remains the default for local development. To use Supabase as
hosted PostgreSQL, follow the [hosted setup and smoke-test guide](docs/hosted-postgres.md).
The Go API and worker ran locally over HTTP on loopback. Their database connections
used verified TLS through the IPv4-compatible session pooler. The verification
used Supabase Free and PostgreSQL 17.12 on 31 December 2026.

Both health endpoints returned `200`. The demo endpoint returned `401` without
credentials, `200` with the temporary owner API key, and `401` after revocation.
All three run submissions returned `202` and passed through the same worker and
engine.

| Execution | Stored outcome | Step attempts | Ordered events |
|---|---|---|---|
| Customer onboarding, `normal` | `succeeded` with `{"notification_id":"N91"}` | 4 succeeded | 11 |
| Customer onboarding, `fail_provision` | `failed` with `provision_failed`. Earlier outputs were preserved and the welcome step was `not_run`. | 2 succeeded, 1 failed | 10 |
| Private support ticket, authored and published through the API | `succeeded` with `{"title":"Cannot sign in","severity":"high"}` | 2 succeeded | 7 |

Hosted SQL confirmed two successful runs, one failed run, eight successful
attempts and one failed attempt. The three terminal run-detail responses were
identical after a clean stop and restart, including timestamps, outputs, attempts
and events.

## Workflow execution engine

The execution engine is independent of HTTP handlers and PostgreSQL.

A workflow definition describes what should execute, in which order,
and how data moves between steps.

Schema version 1 supports 1–8 published steps and 1–16 declared string
inputs. Each mapping reads a whole value from a declared input such as
`input.email` or an earlier step's output such as `steps.pay.receipt_id`.
The `demo` action selects a registered operation. The `select` action
must omit `operation` and returns the resolved fields under their mapped
names. Phase 1 excludes scripts, expressions, branching, DAGs and
external network destinations.

The engine does not contain customer onboarding or support-ticket
business logic. Individual actions implement that behaviour.

### Execution model

1. Validate the workflow definition against the action registry.
2. Validate the supplied workflow input.
3. Resolve the current step's input mappings.
4. Record the beginning of the step.
5. Execute the registered action within the applicable deadline.
6. Validate and record the result.
7. Make successful outputs available to subsequent steps.
8. Stop on the first failure or finish with the final step's output.

The engine advances only after the recorder successfully acknowledges
the preceding step result.

Engine unit tests use an in-memory recording test double.

The running application uses a PostgreSQL-backed recorder implementing
the same interface.

The recorder persists logical step transitions, individual attempts,
outputs, errors and ordered events in short database transactions.

The engine does not advance until the preceding result transaction
has committed successfully.

### Example workflows

#### Customer onboarding

Definition: [onboarding.json](examples/onboarding.json)

The request bodies [normal.json](examples/normal.json) and
[fail-provision.json](examples/fail-provision.json) illustrate
`POST /api/v1/demo/runs`. The server supplies the pinned version
and synthetic input. Use an owner API key or either browser session kind.
For a browser session, include the trusted Origin and session CSRF token.

The workflow contains four simulated operations:

1. Verify email.
2. Simulate payment.
3. Provision account.
4. Send welcome notification.

In the successful scenario, outputs from earlier steps are supplied
to later steps.

In the failure scenario, account provisioning fails, earlier successful
results remain available in the recorded execution evidence, and the
welcome action is never invoked.

All operations are simulated. No real payment, email or account
provisioning takes place.

#### Support ticket

Definition: [support-ticket.json](examples/support-ticket.json)

Use the definition as the `draft` property when authoring this workflow.
In [ticket-run.json](examples/ticket-run.json), replace the placeholder
with the published version's `id`. The resulting body targets
`POST /api/v1/workflows/{workflow_id}/runs` for that workflow. This operation
requires owner credentials and the browser mutation headers when using a cookie.

This workflow uses the configurable select action to transform
workflow inputs and previous step outputs into a ticket preview.

Both workflows use the same execution engine without workflow-specific
changes to its orchestration logic.

### Design decisions

- **Separation of concerns:** Workflow validation, orchestration and
  action implementations have different responsibilities.
- **Registry-based dispatch:** Actions are resolved using registered
  names and operations rather than hardcoded workflow-specific logic.
- **Dependency inversion:** The execution engine depends on a recording
  interface rather than a concrete database implementation.
- **Fail-fast execution:** Invalid definitions and execution inputs
  are rejected before actions execute.
- **Explicit failure handling:** An action failure is distinguished
  from a failure to record execution state.
- **Bounded execution:** Go contexts carry cancellation and deadlines.
  Actions must cooperate with cancellation.

### Test the engine

From the repository root:

```cmd
cd backend
go test -count=1 -v ./internal/action ./internal/workflow ./internal/engine
```

These tests do not require a running PostgreSQL instance or HTTP server.

## Sandbox policies and limitations

| Policy | Default |
|---|---|
| Owner browser session | 8 hours |
| Visitor browser session | 24 hours |
| Owner login | 5 attempts per rolling minute and at most 1 password verification in progress |
| Visitor session issuance | 30 requests per rolling minute |
| Visitor run admission | 3 accepted starts per visitor session per rolling minute, including runs that already finished |
| Global queue capacity | 10 queued runs, excluding active execution |
| Execution deadlines | 5 seconds per action and 30 seconds per run from claim |
| Cleanup | About 60 seconds between worker passes, with up to 50 eligible runs and 50 expired sessions per pass |

The two authentication throttles are independent, process-local and shared across
all callers. A process restart clears their counters. PostgreSQL checks the visitor
quota and global queue capacity in the same transaction that admits a run, so a
quota rejection creates no run. The API returns `429` with `Retry-After` when a
limit rejects a request.

Expiry denies access immediately. Session or API key revocation blocks future use
of that credential and leaves accepted work to the worker. Physical deletion is
asynchronous. Between executions or while idle, the worker deletes eligible
terminal runs from expired visitor sessions. PostgreSQL cascades those deletions
to step records, attempts and events. Owner history and unexpired visitor history
are preserved. Queued and running work is kept until it reaches a terminal state,
and an expired session is eligible for deletion only when no runs reference it.
Worker availability and eligible-record backlog determine when cleanup completes.
The limits bound each pass, while total storage can grow, including through
retained owner history.

Phase 1 runs one application process and one sequential worker. Workflows follow
one ordered path through registered actions and use simulated effects. Startup
reconciliation records interruption for unfinished runs. Retries, idempotency
and automatic crash recovery are planned for Phase 2. Resume, DAG execution,
schedules, distributed workers, real external effects and exactly-once guarantees
are also outside the current implementation.

## Persistent execution architecture

```mermaid
flowchart TD
    A[Run admission] --> B[(PostgreSQL queued runs)]
    B --> C[Background worker]
    C --> D[Sequential execution engine]
    D --> E[Action registry]
    D --> F[PostgreSQL recorder]
    F --> G[(Runs, steps, attempts and events)]
    H[Authorized execution detail] --> G
    I[Startup reconciliation] --> B
```

### Execution lifecycle

A workflow execution progresses through the following states:

- `queued`
- `running`
- `succeeded`, `failed` or `interrupted`

Admission creates the queued execution, waiting logical steps and
initial event in one database transaction.

The PostgreSQL runs table also acts as the work queue. The worker
claims the oldest queued execution using row-level locking.

The worker invokes the existing sequential engine without keeping
a database transaction open during action execution.

Each step start and result is persisted atomically with its attempt
record and corresponding execution events.

A failed step closes all remaining untouched steps as `not_run`.

### Concurrency and consistency

Admission transactions lock the singleton project row before
checking capacity and visitor limits.

This prevents concurrent requests from exceeding the configured
queue capacity.

Execution transitions lock the parent run before its child records.
Guarded writes reject unexpected state changes.

Execution detail is loaded inside a read-only REPEATABLE READ
transaction so that the run, steps, attempts and events represent
one consistent database snapshot.

### Startup reconciliation

Before enabling execution, the application examines unfinished
executions from an earlier process.

Completed executions remain unchanged.

For a previously running execution:

- Committed successful steps are preserved.
- An active step and attempt become `interrupted`.
- Waiting steps become `not_run`.
- The overall execution becomes `interrupted`.

Previously queued executions are also interrupted without inventing
a start time or execution attempts.

Reconciliation processes each run in a separate transaction.

Reconciliation preserves committed execution evidence and leaves the interrupted
runs terminal.

### Operational assumptions

Phase 1 requires one non-overlapping application instance and
one background worker.

Stop the previous instance before starting another instance.

Detected storage failures or uncertain persistence halt further
worker claims and disable readiness. A controlled restart is required.

Graceful shutdown stops new claims and allows in-flight execution
to finish within cooperative action deadlines and bounded
database operations.

## PostgreSQL integration tests

Integration tests use a dedicated disposable PostgreSQL database
named `steppilot_test`.

The fixtures clear or replace data. Apply them only to the local disposable
`steppilot_test` database. The `postgres` administrator applies migrations and
fixtures. All eight Go scenarios connect as the restricted `steppilot_app` role.

### Prepare the test database

From the repository root, create the database once:

```cmd
psql -h 127.0.0.1 -p 5433 -U postgres -d steppilot -v ON_ERROR_STOP=1 -c "CREATE DATABASE steppilot_test;"
```

Bootstrap its schema:

```cmd
psql -h 127.0.0.1 -p 5433 -U postgres -d steppilot_test -v ON_ERROR_STOP=1 -f db\bootstrap.sql
```

Create a private temporary administrator password file in `.local` with an entry
for `steppilot_test`, following the migration password-file format above. From the
repository root, apply the migration and keep this CMD window open for fixture
resets. Enter the full password-file path without surrounding quotes.

```cmd
set "PGPASSWORD="
set "PGSERVICE="
set "PGPASSFILE="
set /p "PGPASSFILE=Temporary test administrator password file path: "
set "GOOSE_DRIVER=postgres"
set "GOOSE_DBSTRING=postgres://postgres@127.0.0.1:5433/steppilot_test?sslmode=disable"
goose -env=none -dir db/migrations -table steppilot.goose_db_version up
set "GOOSE_DRIVER="
set "GOOSE_DBSTRING="
```

In a second CMD window, create a separate private password file in `.local` for
`steppilot_test` and `steppilot_app` using the runtime format above. The local
PostgreSQL instance already has that role from development bootstrap. From the
repository root, configure this CMD window for the Go tests. Enter the full path
to the test runtime password file without surrounding quotes.

```cmd
set "PGPASSWORD="
set "PGSERVICE="
set "PGPASSFILE="
set /p "PGPASSFILE=Test runtime password file path: "
set "TEST_DATABASE_URL=postgres://steppilot_app@127.0.0.1:5433/steppilot_test?sslmode=disable"
cd backend
```

### Reset the database before each scenario

In the administrator CMD window at the repository root, apply the base fixture
before **each** of the eight tests, including tests in the same Go package.

```cmd
psql -h 127.0.0.1 -p 5433 -U postgres -d steppilot_test -v ON_ERROR_STOP=1 -f backend\internal\run\testdata\seed.sql
```

The [base fixture](backend/internal/run/testdata/seed.sql) clears application
tables and creates a synthetic project, pinned workflow version and visitor
sessions. The fixture scripts check the test database name and administrator role.

For `TestAuthenticationAPI` and `TestAuthenticatedExecution`, apply the
[authentication fixture](backend/internal/httpapi/testdata/auth.sql) immediately
after the base reset for each scenario.

```cmd
psql -h 127.0.0.1 -p 5433 -U postgres -d steppilot_test -v ON_ERROR_STOP=1 -f backend\internal\httpapi\testdata\auth.sql
```

For `TestRetention`, apply the [retention fixture](backend/internal/run/testdata/retention.sql)
immediately after its base reset. The other five tests use the base fixture alone.

```cmd
psql -h 127.0.0.1 -p 5433 -U postgres -d steppilot_test -v ON_ERROR_STOP=1 -f backend\internal\run\testdata\retention.sql
```

### Run the tests

After each scenario's fixtures succeed, run its command from `backend` in the
restricted CMD window. Finish the test before resetting the database for the next one.

| Windows CMD command | Coverage |
|---|---|
| `go test -tags=integration -count=1 -v -run "^TestAdmissionAndClaim$" ./internal/run` | Concurrent queue admission and FIFO claims |
| `go test -tags=integration -count=1 -v -run "^TestPersistentExecution$" ./internal/run` | Execution transitions, success and failure persistence, and ordered events |
| `go test -tags=integration -count=1 -v -run "^TestRuntimeLifecycle$" ./cmd/steppilot` | Startup reconciliation, worker execution and readiness under injected storage loss |
| `go test -tags=integration -count=1 -v -run "^TestExecutionAPI$" ./internal/httpapi` | Run admission, validation, actor-scoped detail and pagination |
| `go test -tags=integration -count=1 -v -run "^TestAuthoringAPI$" ./internal/httpapi` | Stale drafts, strict validation, concurrent publication, immutable versions and the demo pin. Support-ticket and onboarding workflows run through the same worker. |
| `go test -tags=integration -count=1 -v -run "^TestAuthenticationAPI$" ./internal/httpapi` | Owner, visitor and bearer authentication, invalid and revoked credentials, session expiry, throttling, and storage failure |
| `go test -tags=integration -count=1 -v -run "^TestAuthenticatedExecution$" ./internal/httpapi` | Authenticated background runs, owner key execution, scoped history and independent visitor quotas that count terminal runs |
| `go test -tags=integration -count=1 -v -run "^TestRetention$" ./internal/run` | Bounded cascade cleanup, preservation of owner and active history, repeat cleanup and worker scheduling |

After the final scenario, clear `PGPASSFILE` in the administrator CMD window and
delete the temporary administrator password file.

The runtime lifecycle test simulates restart in-process by persisting unfinished
executions and reopening the PostgreSQL pool. It injects storage loss by closing
the pool, which produces an expected worker-error log.

The local regression suite passed all eight PostgreSQL scenarios with independent
fixture resets. Linux CI also passed the unit suite and all eight runtime scenarios
with race detection.

## Continuous integration

StepPilot uses GitHub Actions to verify backend changes on pull requests targeting
`main` and pushes to `main`. M7.1 passed CI and merged in pull request #7.
[Backend CI workflow](.github/workflows/ci.yml)

The CI workflow runs on a temporary Linux runner using the
Go version declared in `backend/go.mod`.

Every run performs:

- Go dependency download and integrity verification.
- Formatting and static analysis checks.
- Unit tests with Go race detection.
- Compilation of the StepPilot executable.
- Verification of committed dependency declarations.
- Fresh PostgreSQL 17 database preparation.
- Repeatable database bootstrap and Goose migrations.
- Verification of restricted runtime database privileges.
- Automated project initialization and duplicate initialization checks.
- All eight PostgreSQL runtime integration scenarios with race detection.

The PostgreSQL service container is disposable and contains
only synthetic test data and CI-only credentials.

Database bootstrap, migrations, initialization and fixture
preparation use the administrator role. Runtime integration
tests connect as the restricted `steppilot_app` role.

Each runtime integration scenario receives an independent
fixture reset. Scenarios execute sequentially because they
share the same disposable database.

The initialization test runs against freshly migrated storage,
before the integration fixtures are installed. It verifies
that repeated initialization cannot replace existing owner
credentials, workflow definitions or the pinned demonstration.

No development or hosted database credentials are required
by CI.

A successful CI run is evidence that the committed backend
passes its automated checks in a clean environment. It does
not establish production availability, performance guarantees
or the absence of all possible concurrency defects.

CI uses disposable PostgreSQL. Hosted database verification was conducted
separately, and public application deployment remains pending.

## Development milestones

- [x] M1 — Go HTTP server and automated endpoint tests
- [x] M2 — PostgreSQL schema, migrations and restricted connectivity
- [x] M3 — Generic sequential workflow engine
- [x] M4 — Persisted executions and background worker
- [x] M5 — Execution APIs (M5.1), authoring and publication (M5.2),
  OpenAPI contract and documentation (M5.3)
- [x] M6 — Authentication, isolation and sandbox limits
- [x] M7 — Integration tests, CI and hosted database verification. M7.1 CI is on
  `main`. M7.2 verification passed on `feat/hosted-postgres`, which awaits final
  review, branch CI and merge.

## Engineering principles

- Explicit execution and state-transition semantics.
- Clear separation of orchestration logic and activity implementations.
- Immutable published definitions.
- Persistent state as the foundation for recovery.
- Least-privilege access and data isolation.
- Fail-fast configuration and startup validation.
- Testable components and deliberate abstractions.
- Documented architectural decisions and trade-offs.
- No infrastructure complexity without demonstrated requirements.

## License

All rights reserved. No license has been granted for redistribution
or reuse at this stage.
