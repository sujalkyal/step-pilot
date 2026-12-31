# Hosted PostgreSQL on Supabase

Supabase supplies PostgreSQL. StepPilot owns the `steppilot` schema, HTTP API,
authentication, orchestration engine and worker. In this walkthrough the Go
executable runs on Windows and connects to the remote database over verified TLS.
Phase 1 uses one non-overlapping application instance and one sequential worker.
Stop an existing instance before starting another against the same database.

The setup uses PostgreSQL client tools and pgx. Supabase Auth, client SDKs,
the generated Data API, Edge Functions and external orchestration services
are unnecessary.

## Prerequisites

- Go 1.27.5, as declared in `backend/go.mod`.
- `psql` for PostgreSQL 17, `curl.exe`, and Goose v3.30.2 on PATH.
- A fresh Supabase project running PostgreSQL 17, with database name `postgres`.
- The database endpoint and server root CA certificate from the project's
  Dashboard. Leave `steppilot` out of the Data API's exposed schemas.

Check the provider's current plan limits and connection budget before allocating
connections to the runtime pool, administrator tools and other clients.
[Connection pooling and limits](https://supabase.com/docs/guides/database/connecting-to-postgres/pooling-and-limits)
· [Data API schema exposure](https://supabase.com/docs/guides/api/using-custom-schemas)

Run the commands in interactive Windows CMD. Start each CMD window at the repository
root. Run one step at a time and check the result before continuing.

```cmd
go version
psql --version
curl.exe --version
go install github.com/pressly/goose/v3/cmd/goose@v3.30.2
goose -version
if not exist .local mkdir .local
```

Save the provider CA certificate as `.local\supabase-ca.crt`. The `.local\`
directory is ignored by Git. Keep the password and bearer-header files used below
accessible only to your Windows account. Save these files as plain text without a
BOM and use the exact filenames shown.

## Choose the database endpoint

| Connection | Host and port | Login names |
|---|---|---|
| Direct | Use the **Direct connection** hostname from the Dashboard on port `5432`. Prefer this when the network can reliably reach it. Supabase direct connectivity uses IPv6 by default. | `postgres` and `steppilot_app` |
| Shared session pooler | Use the **Session pooler** hostname from the Dashboard on port `5432`. This endpoint supports IPv4 and was used for the hosted verification. | `postgres.PROJECT_REF` and `steppilot_app.PROJECT_REF` |
| Transaction pooler | The shared transaction pooler uses port `6543`. | Outside this walkthrough. StepPilot's Supabase administrator connection requires session mode. |

Use the exact provider hostname so `sslmode=verify-full` can verify both the
CA trust chain and the hostname. Enter the project reference as the suffix only
for the session pooler. The suffix routes the login to the correct project.
PostgreSQL reports the underlying roles `postgres` and `steppilot_app`. The
administrator CLI checks the actual role, database and schema ownership.
[Supabase connection modes](https://supabase.com/docs/guides/database/connecting-to-postgres)
· [Supabase SSL configuration](https://supabase.com/docs/guides/platform/ssl-enforcement)

The examples below use the session pooler. For a direct connection, use its
hostname and set the two login variables to their unsuffixed names. Use that same
host and those same logins in both password-file entries.

## Bootstrap and migrate as administrator

Use an administrator CMD window for bootstrap, Goose, offline initialization and
key management. Reserve a separate CMD window for the runtime role.

In the administrator window, clear inherited service and credential settings.
Set the host and project reference from the project's **Connect** dialog without
surrounding quotes. The absolute CA path remains valid when commands run from
`backend`.

```cmd
set "PGPASSWORD="
set "PGPASSFILE="
set "PGSERVICE="
set "PGSERVICEFILE="
set "PGHOSTADDR="
set "PGOPTIONS="
set "DATABASE_URL="
set "ADMIN_DATABASE_URL="
set "PGSSLMODE=verify-full"
set "PGSSLROOTCERT=%CD%\.local\supabase-ca.crt"
set "SP_DB_HOST="
set "SP_PROJECT_REF="
set /p "SP_DB_HOST=Session pooler hostname: "
set /p "SP_PROJECT_REF=Project reference: "
set "SP_ADMIN_LOGIN=postgres.%SP_PROJECT_REF%"
```

Apply the hosted bootstrap using the hidden administrator password prompt.
The script checks for the expected Supabase database and managed roles. It
creates or verifies the restricted role and the private schema while preserving
provider-managed schemas. Run the local `db/bootstrap.sql` only for local
development and disposable CI databases.

```cmd
psql -X -W -h "%SP_DB_HOST%" -p 5432 -U "%SP_ADMIN_LOGIN%" -d postgres -v ON_ERROR_STOP=1 -f db\bootstrap-supabase.sql
psql -X -W -h "%SP_DB_HOST%" -p 5432 -U "%SP_ADMIN_LOGIN%" -d postgres -v ON_ERROR_STOP=1
```

At the `psql` prompt, confirm the TLS connection and set an independent runtime
password at the hidden prompts. Use the underlying role name here.

```sql
\conninfo
SHOW server_version;
\password steppilot_app
\q
```

Create `.local\hosted-admin.pgpass` using a local editor. A password-file line
has five fields, `host:port:database:login:password`. Use the selected hostname,
port `5432` and the same login as the client. Substitute your own values in these
placeholders. Escape each colon in a password as `\:` and each backslash as `\\`.
Use the same format later for the separate runtime password file.
[PostgreSQL password file format](https://www.postgresql.org/docs/17/libpq-pgpass.html)

```text
HOSTNAME:5432:postgres:postgres.PROJECT_REF:ADMIN_PASSWORD
```

Set `PGPASSFILE` to that file in this window. Both Goose and the Go CLI use pgx
and inherit the CA from `PGSSLROOTCERT`. Their URIs contain only routing and TLS
settings. Repeat bootstrap, apply the existing migration, and check that the
second `up` is a no-op at version 1.

```cmd
set "PGPASSFILE=%CD%\.local\hosted-admin.pgpass"
psql -X -w -h "%SP_DB_HOST%" -p 5432 -U "%SP_ADMIN_LOGIN%" -d postgres -v ON_ERROR_STOP=1 -f db\bootstrap-supabase.sql
set "APP_ENV=hosted"
set "ADMIN_DATABASE_URL=postgres://%SP_ADMIN_LOGIN%@%SP_DB_HOST%:5432/postgres?sslmode=verify-full"
set "GOOSE_DRIVER=postgres"
set "GOOSE_DBSTRING=%ADMIN_DATABASE_URL%"
goose -env=none -dir db/migrations -table steppilot.goose_db_version up
goose -env=none -dir db/migrations -table steppilot.goose_db_version status
goose -env=none -dir db/migrations -table steppilot.goose_db_version up
set "GOOSE_DRIVER="
set "GOOSE_DBSTRING="
```

Use this database for forward migrations and the hosted walkthrough. Destructive
resets, down migrations and development integration fixtures belong on disposable
local storage.

### Check the schema and provider roles

Reconnect as administrator using the password file.

```cmd
psql -X -w -h "%SP_DB_HOST%" -p 5432 -U "%SP_ADMIN_LOGIN%" -d postgres -v ON_ERROR_STOP=1
```

Run these read-only checks in `psql`. Expect role and database `postgres`,
schema owner `postgres`, nine application tables and one Goose table. Each of the
three provider API roles should show `f` for both privilege columns.

```sql
SELECT current_user, current_database();

SELECT pg_get_userbyid(nspowner) AS owner
FROM pg_catalog.pg_namespace
WHERE nspname = 'steppilot';

SELECT count(*) FILTER (WHERE table_name <> 'goose_db_version') AS application_tables,
       count(*) FILTER (WHERE table_name = 'goose_db_version') AS goose_tables
FROM information_schema.tables
WHERE table_schema = 'steppilot' AND table_type = 'BASE TABLE';

SELECT rolname,
       has_schema_privilege(rolname, 'steppilot', 'USAGE') AS schema_usage,
       has_any_column_privilege(rolname, 'steppilot.projects', 'SELECT') AS projects_read
FROM pg_catalog.pg_roles
WHERE rolname IN ('anon', 'authenticated', 'service_role')
ORDER BY rolname;
\q
```

## Initialize the project and create a temporary API key

In the same administrator window, run the CLI from `backend` so that `init` can
find the onboarding example. Choose the owner login and enter and confirm the
password at the interactive prompts. The password requires valid UTF-8, at least
15 characters, at most 72 bytes and no NUL bytes.

```cmd
pushd backend
go run ./cmd/steppilot init
go run ./cmd/steppilot init
go run ./cmd/steppilot key create
popd
```

The first `init` creates the singleton project, onboarding draft, first
published version and demo pin in one transaction. The second reports that the
project is already initialized and preserves the existing credentials and pin.

Enter a name for the temporary API key. Record its UUID for revocation. The CLI
displays the secret once, and PostgreSQL stores its digest. In a local editor,
create `.local\hosted-smoke.headers` with the following line, replacing
`TEMPORARY_OWNER_API_KEY` with the displayed secret. The file lets curl send the
header without placing its value in CMD history or arguments. Keep it private.
[curl request headers](https://curl.se/docs/manpage.html#-H)

```text
Authorization: Bearer TEMPORARY_OWNER_API_KEY
```

For this walkthrough, keep the administrator password file only until the key is
revoked. For initialization alone, clear the administrator environment and delete
the file as soon as offline operations finish. The `serve` process uses only the
runtime configuration and runtime password file below.

## Configure and start the runtime

Create `.local\hosted-runtime.pgpass` in a local editor with the independent role
password set via `\password`. For the session pooler, use this format.

```text
HOSTNAME:5432:postgres:steppilot_app.PROJECT_REF:RUNTIME_PASSWORD
```

In a separate CMD window at the repository root, enter the same hostname and
project reference used for bootstrap. Use an independent runtime environment.

```cmd
set "PGPASSWORD="
set "PGSERVICE="
set "PGSERVICEFILE="
set "PGHOSTADDR="
set "PGOPTIONS="
set "ADMIN_DATABASE_URL="
set "GOOSE_DRIVER="
set "GOOSE_DBSTRING="
set "PGPASSFILE=%CD%\.local\hosted-runtime.pgpass"
set "PGSSLMODE=verify-full"
set "PGSSLROOTCERT=%CD%\.local\supabase-ca.crt"
set "SP_DB_HOST="
set "SP_PROJECT_REF="
set /p "SP_DB_HOST=Session pooler hostname: "
set /p "SP_PROJECT_REF=Project reference: "
set "SP_RUNTIME_LOGIN=steppilot_app.%SP_PROJECT_REF%"
set "APP_ENV=hosted"
set "HTTP_ADDR=127.0.0.1:8080"
set "PUBLIC_ORIGIN=https://steppilot.example.invalid"
set "DB_MAX_CONNS=3"
set "DATABASE_URL=postgres://%SP_RUNTIME_LOGIN%@%SP_DB_HOST%:5432/postgres?sslmode=verify-full"
```

`PUBLIC_ORIGIN` must use HTTPS in hosted mode. The example value is a placeholder
for a bearer-authenticated smoke test over loopback HTTP. It does not create a
public URL, terminate HTTPS or establish a browser session. A public deployment
must serve HTTPS and configure the actual external HTTPS origin. StepPilot uses
Secure session cookies in hosted mode.

Before starting the worker, verify that the runtime connection reports
`steppilot_app` and database `postgres`. Open `psql` with the restricted
credentials.

```cmd
psql -X -w -h "%SP_DB_HOST%" -p 5432 -U "%SP_RUNTIME_LOGIN%" -d postgres -v ON_ERROR_STOP=1
```

```sql
\conninfo
SELECT current_user, current_database();
SELECT rolcanlogin, rolsuper, rolcreatedb, rolcreaterole,
       rolinherit, rolreplication, rolbypassrls
FROM pg_catalog.pg_roles
WHERE rolname = current_user;
SELECT has_schema_privilege('steppilot', 'USAGE') AS schema_usage,
       has_schema_privilege('steppilot', 'CREATE') AS schema_create,
       has_any_column_privilege('steppilot.workflow_versions', 'UPDATE') AS versions_update,
       has_any_column_privilege('steppilot.run_events', 'UPDATE') AS events_update,
       has_any_column_privilege('steppilot.goose_db_version', 'SELECT') AS migration_read;
SELECT count(*) AS existing_runs FROM steppilot.runs;
\q
```

Expect `t` for `rolcanlogin` and `schema_usage` and `f` for the other privilege
checks. Expect zero existing runs for a fresh walkthrough.

Build with the runtime configuration in place, then return to the repository
root before starting the executable. Keep this window open for shutdown and
restart.

```cmd
pushd backend
go build -o ..\.local\steppilot.exe ./cmd/steppilot
popd
.local\steppilot.exe serve
```

## Run the hosted smoke test

Use a third CMD window at the repository root for HTTP requests. Keep this window
open so the captured paths remain available after the restart. These `for`
commands use the single `%` form for interactive CMD.

```cmd
set "SP_HTTP=http://127.0.0.1:8080"
curl.exe -q --noproxy "*" -sS -i "%SP_HTTP%/livez"
curl.exe -q --noproxy "*" -sS -i "%SP_HTTP%/readyz"
curl.exe -q --noproxy "*" -sS -i "%SP_HTTP%/api/v1/demo"
curl.exe -q --noproxy "*" -sS -i -H "@.local\hosted-smoke.headers" "%SP_HTTP%/api/v1/demo"
```

Expect both health endpoints to return `200`. The unauthenticated demo GET
returns `401`. The authorized one returns `200` and identifies the pinned demo
version. For a fresh project it is version 1.

Submit each start once. Each accepted POST creates a distinct run, including
when submitted with the same body. The expected totals below assume an initially
empty run history and exactly one submission of each scenario. If a response is
uncertain, inspect owner run history with `GET /api/v1/runs` before submitting
again.

### Run both onboarding scenarios

The bodies come from `examples/normal.json` and `examples/fail-provision.json`.
Expect `202` and a `Location` header for each POST. The loops copy the returned
paths into CMD variables. The last segment in each path is the same run ID as
the receipt's `id` field.

```cmd
set "SP_NORMAL_PATH="
curl.exe -q --noproxy "*" -sS -D ".local\hosted-normal-response.headers" -H "@.local\hosted-smoke.headers" -H "Content-Type: application/json" --data-binary "@examples\normal.json" "%SP_HTTP%/api/v1/demo/runs"
for /f "tokens=2" %I in ('findstr /i /b /c:"Location:" ".local\hosted-normal-response.headers"') do set "SP_NORMAL_PATH=%I"
type ".local\hosted-normal-response.headers"
echo Normal run ID: %SP_NORMAL_PATH:/api/v1/runs/=%
```

```cmd
set "SP_FAILED_PATH="
curl.exe -q --noproxy "*" -sS -D ".local\hosted-failed-response.headers" -H "@.local\hosted-smoke.headers" -H "Content-Type: application/json" --data-binary "@examples\fail-provision.json" "%SP_HTTP%/api/v1/demo/runs"
for /f "tokens=2" %I in ('findstr /i /b /c:"Location:" ".local\hosted-failed-response.headers"') do set "SP_FAILED_PATH=%I"
type ".local\hosted-failed-response.headers"
echo Failed scenario run ID: %SP_FAILED_PATH:/api/v1/runs/=%
```

### Author, validate, publish and run the support-ticket workflow

Wrap the tracked definition as the `draft` of a new workflow. Expect `201` and
`draft_revision` 1. Capture the workflow's `Location`.

```cmd
(
  echo {"slug":"support-ticket","draft":
  type "examples\support-ticket.json"
  echo }
) > ".local\hosted-ticket-create.json"
set "SP_WORKFLOW_PATH="
curl.exe -q --noproxy "*" -sS -D ".local\hosted-workflow-response.headers" -H "@.local\hosted-smoke.headers" -H "Content-Type: application/json" --data-binary "@.local\hosted-ticket-create.json" "%SP_HTTP%/api/v1/workflows"
for /f "tokens=2" %I in ('findstr /i /b /c:"Location:" ".local\hosted-workflow-response.headers"') do set "SP_WORKFLOW_PATH=%I"
type ".local\hosted-workflow-response.headers"
```

Validate revision 1. Require `200` with `"valid":true` and `"issues":[]` before
publishing. Publication returns `201` and `version_no` 1. Extract the published
version UUID from its `Location`.

```cmd
echo {"expected_revision":1} > ".local\hosted-ticket-revision.json"
curl.exe -q --noproxy "*" -sS -i -H "@.local\hosted-smoke.headers" -H "Content-Type: application/json" --data-binary "@.local\hosted-ticket-revision.json" "%SP_HTTP%%SP_WORKFLOW_PATH%/validate"
set "SP_VERSION_PATH="
set "SP_VERSION_ID="
curl.exe -q --noproxy "*" -sS -D ".local\hosted-version-response.headers" -H "@.local\hosted-smoke.headers" -H "Content-Type: application/json" --data-binary "@.local\hosted-ticket-revision.json" "%SP_HTTP%%SP_WORKFLOW_PATH%/versions"
for /f "tokens=2" %I in ('findstr /i /b /c:"Location:" ".local\hosted-version-response.headers"') do set "SP_VERSION_PATH=%I"
for /f "tokens=6 delims=/" %I in ("%SP_VERSION_PATH%") do set "SP_VERSION_ID=%I"
type ".local\hosted-version-response.headers"
echo Published version ID: %SP_VERSION_ID%
```

Use that UUID with the inputs from `examples/ticket-run.json`. Expect `202`
and capture the private run path.

```cmd
echo {"version_id":"%SP_VERSION_ID%","input":{"topic":"Cannot sign in","severity":"high"}} > ".local\hosted-ticket-run.json"
set "SP_TICKET_PATH="
curl.exe -q --noproxy "*" -sS -D ".local\hosted-ticket-response.headers" -H "@.local\hosted-smoke.headers" -H "Content-Type: application/json" --data-binary "@.local\hosted-ticket-run.json" "%SP_HTTP%%SP_WORKFLOW_PATH%/runs"
for /f "tokens=2" %I in ('findstr /i /b /c:"Location:" ".local\hosted-ticket-response.headers"') do set "SP_TICKET_PATH=%I"
type ".local\hosted-ticket-response.headers"
echo Support ticket run ID: %SP_TICKET_PATH:/api/v1/runs/=%
```

### Inspect the three terminal results

Fetch the saved paths. If any run is still `queued` or `running`, wait and
repeat its GET until it reaches a terminal state. Each detail request should
return `200`, including for the failed workflow. Keep the terminal response
bodies as the before-restart files.

```cmd
curl.exe -q --noproxy "*" -fsS -H "@.local\hosted-smoke.headers" -o ".local\hosted-normal-before.json" "%SP_HTTP%%SP_NORMAL_PATH%"
curl.exe -q --noproxy "*" -fsS -H "@.local\hosted-smoke.headers" -o ".local\hosted-failed-before.json" "%SP_HTTP%%SP_FAILED_PATH%"
curl.exe -q --noproxy "*" -fsS -H "@.local\hosted-smoke.headers" -o ".local\hosted-ticket-before.json" "%SP_HTTP%%SP_TICKET_PATH%"
type ".local\hosted-normal-before.json"
type ".local\hosted-failed-before.json"
type ".local\hosted-ticket-before.json"
```

| Run | Expected outcome | Attempts | Ordered events |
|---|---|---|---|
| Onboarding `normal`, version 1 | `succeeded`, final output `{"notification_id":"N91"}` | 4 succeeded | 11 |
| Onboarding `fail_provision`, version 1 | `failed` with `provision_failed` and null final output | 2 succeeded, 1 failed | 10 |
| Private support ticket, version 1 | `succeeded`, final output `{"title":"Cannot sign in","severity":"high"}` | 2 succeeded | 7 |

In the failed run, inspect the retained outputs of email verification and
simulated payment. Provisioning has one failed attempt with `provision_failed`.
The `welcome` step has status `not_run` and an empty `attempts` array. Event
sequence numbers are ordered in each detail response.

### Check hosted SQL and a controlled restart

After the runs are terminal, stop the process with Ctrl+C in the runtime CMD
window and wait for it to exit. In that same window, use the restricted account
to read the stored history.

```cmd
psql -X -w -h "%SP_DB_HOST%" -p 5432 -U "%SP_RUNTIME_LOGIN%" -d postgres -v ON_ERROR_STOP=1
```

```sql
SELECT r.id, w.slug, v.version_no, r.scenario, r.status, r.output, r.error_code
FROM steppilot.runs AS r
JOIN steppilot.workflow_versions AS v ON v.id = r.version_id
JOIN steppilot.workflows AS w ON w.id = v.workflow_id
ORDER BY r.accepted_at, r.id;

SELECT status, count(*) AS runs
FROM steppilot.runs
GROUP BY status
ORDER BY status;

SELECT status, count(*) AS attempts
FROM steppilot.step_attempts
GROUP BY status
ORDER BY status;

SELECT run_id, count(*) AS events, min(seq) AS first_seq, max(seq) AS last_seq
FROM steppilot.run_events
GROUP BY run_id
ORDER BY run_id;
\q
```

The fresh run history should contain three runs, two `succeeded` and one
`failed`, with eight successful attempts and one failed attempt. Match the
database run IDs and event counts to the HTTP receipts and detail responses.

Start the executable again in the runtime window using the existing environment.

```cmd
.local\steppilot.exe serve
```

Verify readiness, then fetch the same run paths in the HTTP window. Compare
the response bodies with `fc /b`. Compare only the bodies because each HTTP
response receives its own request ID. Use GET throughout this restart check.

```cmd
curl.exe -q --noproxy "*" -sS -i "%SP_HTTP%/readyz"
curl.exe -q --noproxy "*" -fsS -H "@.local\hosted-smoke.headers" -o ".local\hosted-normal-after.json" "%SP_HTTP%%SP_NORMAL_PATH%"
curl.exe -q --noproxy "*" -fsS -H "@.local\hosted-smoke.headers" -o ".local\hosted-failed-after.json" "%SP_HTTP%%SP_FAILED_PATH%"
curl.exe -q --noproxy "*" -fsS -H "@.local\hosted-smoke.headers" -o ".local\hosted-ticket-after.json" "%SP_HTTP%%SP_TICKET_PATH%"
fc /b ".local\hosted-normal-before.json" ".local\hosted-normal-after.json"
fc /b ".local\hosted-failed-before.json" ".local\hosted-failed-after.json"
fc /b ".local\hosted-ticket-before.json" ".local\hosted-ticket-after.json"
```

Expect no differences, including the stored timestamps, outputs, attempts and
events. In the M7 verification all three comparisons matched.

### Revoke the temporary key and clean up

In the administrator window, enter the key UUID from creation and revoke it.

```cmd
set "SP_KEY_ID="
set /p "SP_KEY_ID=Temporary key UUID: "
pushd backend
go run ./cmd/steppilot key revoke "%SP_KEY_ID%"
popd
```

In the HTTP window, repeat the authorized demo request using the now-revoked key.
Expect `401`. Delete the request-header file and close the window to clear the
temporary HTTP variables. Smoke-test response files can also be removed from
`.local` when no longer needed.

```cmd
curl.exe -q --noproxy "*" -sS -i -H "@.local\hosted-smoke.headers" "%SP_HTTP%/api/v1/demo"
del ".local\hosted-smoke.headers"
```

In the administrator window, clear the offline settings and delete the administrator
password file. Close the window to discard the remaining routing variables.

```cmd
set "ADMIN_DATABASE_URL="
set "APP_ENV="
set "PGPASSFILE="
set "PGSSLROOTCERT="
set "PGSSLMODE="
set "SP_KEY_ID="
del ".local\hosted-admin.pgpass"
```

When finished with the hosted runtime, stop it with Ctrl+C and wait for exit.
Clear the runtime settings, remove the walkthrough's runtime password file, and
close the window.

```cmd
set "DATABASE_URL="
set "APP_ENV="
set "HTTP_ADDR="
set "PUBLIC_ORIGIN="
set "DB_MAX_CONNS="
set "PGPASSFILE="
set "PGSSLROOTCERT="
set "PGSSLMODE="
del ".local\hosted-runtime.pgpass"
```

## Verified deployment boundary

On 31 December 2026, the local Windows executable was verified against
PostgreSQL 17.12 on Supabase Free. The shared session pooler used port 5432 and
TLS 1.3 with `verify-full` and the provider CA. Direct IPv6 connectivity
worked initially and later timed out. Session pooling restored connectivity.

Repeat bootstrap and migration checks passed, offline initialization was
repeatable, and all ten administrator role-mapping cases passed. Formatting,
vet with and without integration tags, unit tests and the executable build
also passed on the hosted feature branch. The hosted smoke test verified
authentication, execution persistence, a controlled restart and API key
revocation. Linux CI runs separately against disposable PostgreSQL.
[Backend CI workflow](../.github/workflows/ci.yml)

Public Go application deployment, HTTPS serving and the frontend remain pending.
Availability and performance at scale remain unmeasured. All demo effects are
simulated. Phase 1 preserves committed execution evidence
and marks unfinished runs interrupted on startup. Automatic retries, resume,
worker leases, fencing, start-request idempotency, exactly-once effects, DAGs,
schedules and parallel workflow steps remain outside Phase 1.

See the [database schema](schema.md) for the data model and the
[OpenAPI contract](../api/openapi.yaml) for request and response details.
