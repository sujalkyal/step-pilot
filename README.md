# StepPilot

**A developer-first workflow orchestration engine built in Go.**

StepPilot is an API-driven platform being developed for defining,
validating, publishing, executing, and inspecting multi-step workflows.

It explores the engineering challenges behind reliable asynchronous
execution, including execution state management, worker coordination,
persistence, retries, idempotency, and failure recovery.

The orchestration engine is being implemented from scratch rather than
wrapping an existing workflow orchestration framework.

> **Development status:** Phase 1 — Persistent workflow execution.
>
> StepPilot implements a generic sequential workflow engine,
> PostgreSQL-backed execution persistence, a database-backed FIFO
> queue, a background worker and ordered execution history.
>
> Successful, failed and interrupted workflows are verified through
> automated integration tests against PostgreSQL.
>
> Workflow management APIs, authentication and public deployment
> are not yet implemented.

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
├── backend/
│   ├── cmd/
│   │   └── steppilot/       # Application entry point
│   ├── internal/
│   │   ├── action/          # Action registry and implementations
│   │   ├── config/          # Runtime configuration
│   │   ├── engine/          # Sequential workflow execution
│   │   ├── postgres/        # Database connections and transactions
│   │   ├── run/             # Admission, persistence and execution history
│   │   ├── worker/          # Background execution worker
│   │   └── workflow/        # Workflow definitions and validation
│   ├── go.mod
│   └── go.sum
├── db/
│   ├── bootstrap.sql        # Database roles and schema setup
│   └── migrations/          # Version-controlled SQL migrations
├── docs/
│   └── schema.md            # Database data dictionary
├── examples/
│   ├── onboarding.json      # Customer onboarding workflow
│   └── support-ticket.json  # Support-ticket workflow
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
- Transactional workflow admission.
- PostgreSQL-backed FIFO execution queue.
- Concurrency-safe queue admission limits.
- Visitor execution rate limits at the admission layer.
- Background workflow execution using a single worker.
- Persistent logical step and attempt history.
- Guarded execution state transitions.
- Transactionally ordered execution events.
- Actor-scoped execution-detail retrieval.
- Consistent execution-history snapshots using REPEATABLE READ.
- Startup reconciliation of unfinished queued and running executions.
- Worker-aware readiness and graceful shutdown.
- Fail-stop behaviour after detected storage failures.
- PostgreSQL integration tests for execution persistence,
  concurrent admission and simulated restart conditions.

The workflow engine is currently exercised through automated tests.

Workflow execution and persistence are implemented and exercised
through automated integration tests.

Workflow authoring, execution HTTP APIs and authentication are
not yet exposed to external clients.

Automatic retries, execution resumption and durable crash recovery
are deliberately excluded from Phase 1.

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

Create `.local/migration.pgpass` using a local editor.

Its contents must follow this format:

```text
127.0.0.1:5433:steppilot:postgres:YOUR_ADMIN_PASSWORD
```

Replace the placeholder privately with the actual administrator
password. Escape colons and backslashes in the password with a
backslash.

Restrict file access to your Windows account. The `.local/` directory
is excluded from Git.

Configure the temporary migration environment:

```cmd
set "PGPASSWORD="
set "PGPASSFILE=%CD%\.local\migration.pgpass"
set "GOOSE_DRIVER=postgres"
set "GOOSE_DBSTRING=postgres://postgres@127.0.0.1:5433/steppilot?sslmode=disable"
```

Apply and inspect migrations:

```cmd
goose -env=none -dir db/migrations -table steppilot.goose_db_version up
goose -env=none -dir db/migrations -table steppilot.goose_db_version status
```

Clear the temporary administrative environment and remove its
password file:

```cmd
set "GOOSE_DRIVER="
set "GOOSE_DBSTRING="
set "PGPASSFILE="
del .local\migration.pgpass
```

Database migrations are an offline administrative operation.
The application does not automatically apply migrations during startup.

See [Database Schema Documentation](docs/schema.md) for the complete
data dictionary, relationships and database constraints.

### 5. Configure the backend

Create `.local/runtime.pgpass` using a local editor:

```text
127.0.0.1:5433:steppilot:steppilot_app:YOUR_APPLICATION_PASSWORD
```

Use the independent password assigned to `steppilot_app`, not the
administrator password.

Restrict file access to your Windows account.

From the repository root, configure the current CMD session:

```cmd
set "PGPASSWORD="
set "PGSERVICE="
set "PGPASSFILE=%CD%\.local\runtime.pgpass"

set "APP_ENV=local"
set "HTTP_ADDR=127.0.0.1:8080"
set "PUBLIC_ORIGIN=http://127.0.0.1:8080"
set "DB_MAX_CONNS=5"
set "DATABASE_URL=postgres://steppilot_app@127.0.0.1:5433/steppilot?sslmode=disable"
```

The local database connection uses loopback.

Hosted connections must use verified TLS with `sslmode=verify-full`.
Hosted deployment and connectivity have not yet been verified.

### 6. Run the backend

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

### 7. Check application health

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

A freshly migrated development database does not contain an
initialized project or a pinned demonstration version.

In this state, the HTTP server remains alive, but execution readiness
returns HTTP 503 and the background worker is disabled.

An initialized application becomes ready only after successful
startup reconciliation and worker initialization.

The integration test suite verifies HTTP 200 readiness with a
synthetic initialized project.

Detected storage failures disable readiness and stop new worker
claims. The worker is not restarted automatically in Phase 1.

Press Ctrl+C in the server terminal to shut it down gracefully.

## Workflow execution engine

The execution engine is independent of HTTP handlers and PostgreSQL.

A workflow definition describes what should execute, in which order,
and how data moves between steps.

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

### Current limitations

- One application process and one sequential execution worker.
- Workflows execute one ordered path at a time.
- Actions are restricted to registered implementations.
- All demonstration operations are simulated.
- Workflow execution and management HTTP APIs are not yet exposed.
- Authentication and complete session protection are not yet implemented.
- Previously unfinished executions become interrupted on startup.
- No automatic retries, resumption, branching or durable crash recovery.
- No exactly-once external side-effect guarantee.
- No production deployment or measured performance claims.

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

This is preservation of durable execution evidence, not automatic
execution recovery.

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

Never run the integration fixture against development or hosted
application data.

### Prepare the test database

From the repository root, create the database once:

```cmd
psql -h 127.0.0.1 -p 5433 -U postgres -d steppilot -v ON_ERROR_STOP=1 -c "CREATE DATABASE steppilot_test;"
```

Bootstrap its schema:

```cmd
psql -h 127.0.0.1 -p 5433 -U postgres -d steppilot_test -v ON_ERROR_STOP=1 -f db\bootstrap.sql
```

Apply the existing Goose migration using the same administrative
migration procedure documented above, but targeting `steppilot_test`
instead of `steppilot`.

Use a private temporary administrator password file and remove it
after migration. Do not pass passwords in command arguments.

Create `.local/test-runtime.pgpass` with the following format:

```text
127.0.0.1:5433:steppilot_test:steppilot_app:YOUR_APPLICATION_PASSWORD
```

Restrict access to this file.

Configure the test environment from the repository root:

```cmd
set "PGPASSWORD="
set "PGSERVICE="
set "PGPASSFILE=%CD%\.local\test-runtime.pgpass"
set "TEST_DATABASE_URL=postgres://steppilot_app@127.0.0.1:5433/steppilot_test?sslmode=disable"
```

### Reset the fixture

Before each integration test, run the following command from the
repository root:

```cmd
psql -h 127.0.0.1 -p 5433 -U postgres -d steppilot_test -v ON_ERROR_STOP=1 -f backend\internal\run\testdata\seed.sql
```

The fixture clears the application tables in the disposable test
database and creates a synthetic project, pinned workflow version
and visitor sessions.

A database-name and administrator guard protects normal application
data from accidental fixture execution.

### Run the tests

From the backend directory:

```cmd
go test -tags=integration -count=1 -v -run "^TestAdmissionAndClaim$" ./internal/run
```

Reset the fixture before executing:

```cmd
go test -tags=integration -count=1 -v -run "^TestPersistentExecution$" ./internal/run
```

Reset the fixture again before executing:

```cmd
go test -tags=integration -count=1 -v -run "^TestRuntimeLifecycle$" ./cmd/steppilot
```

The tests verify:

- Admission validation and actor restrictions.
- Concurrent queue-capacity enforcement.
- FIFO claims and ordered events.
- Successful and failed execution persistence.
- Preservation of successful outputs after later failures.
- Rejection of invalid state transitions.
- Actor-scoped execution-detail retrieval.
- Startup interruption of unfinished executions without replay.
- Actual background-worker execution.
- Readiness behaviour following injected storage unavailability.

The lifecycle test simulates an earlier process disappearing by
constructing persisted unfinished state and reopening the
PostgreSQL connection pool.

Storage failure is injected by closing the connection pool.
These tests are not operating-system crash tests or real network
outage tests.

The current integration tests are run individually with a fresh
fixture. A consolidated isolated test lifecycle and CI pipeline
will be introduced in M7.

## Development milestones

- [x] M1 — Go HTTP server and automated endpoint tests
- [x] M2 — PostgreSQL schema, migrations and restricted connectivity
- [x] M3 — Generic sequential workflow engine
- [x] M4 — Persisted executions and background worker
- [ ] M5 — Workflow authoring and execution APIs
- [ ] M6 — Authentication, isolation and sandbox limits
- [ ] M7 — Integration tests, CI and hosted database verification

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