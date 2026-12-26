# StepPilot

**A developer-first workflow orchestration engine built in Go.**

StepPilot is an API-driven platform being developed for defining,
validating, publishing, executing, and inspecting multi-step workflows.

It explores the engineering challenges behind reliable asynchronous
execution, including execution state management, worker coordination,
persistence, retries, idempotency, and failure recovery.

The orchestration engine is being implemented from scratch rather than
wrapping an existing workflow orchestration framework.

> **Development status:** Phase 1 — Generic sequential workflow engine.
>
> The HTTP server, PostgreSQL foundation, restricted database access,
> workflow definition language, action registry, workflow validation
> and sequential execution engine are implemented.
>
> The engine is verified through automated tests and currently executes
> independently of HTTP and PostgreSQL. Persistent workflow executions,
> background workers and workflow management APIs are not yet implemented.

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
│   │   ├── engine/          # Sequential execution and value resolution
│   │   ├── postgres/        # Database connection management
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

The workflow engine is currently exercised through automated tests.

Database-backed workflow executions, background workers,
workflow management APIs and authentication are not yet implemented.
Automatic retries and crash recovery are deliberately excluded
from Phase 1.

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

Expected at the current development milestone: HTTP 503.

```json
{"status":"unavailable"}
```

The application is alive, but it is not ready to execute workflows.

Readiness will require completed initialization, an available worker
and startup reconciliation in later milestones.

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

The current recorder used in execution tests is a test double.
PostgreSQL-backed recording will be introduced in M4.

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

- Workflows execute sequentially.
- Action execution is restricted to registered implementations.
- Execution tests use an in-memory recording test double.
- No database-backed execution history or background worker exists yet.
- No public HTTP endpoint starts workflow executions yet.
- No automatic retries, resume, branching or crash recovery.

## Development milestones

- [x] M1 — Go HTTP server and automated endpoint tests
- [x] M2 — PostgreSQL schema, migrations and restricted connectivity
- [x] M3 — Generic sequential workflow engine
- [ ] M4 — Persisted executions and background worker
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