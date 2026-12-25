
# StepPilot

**A developer-first workflow orchestration engine built in Go.**

StepPilot is an API-driven platform for defining, validating, publishing, executing, and inspecting multi-step workflows.

It is being built to explore the engineering challenges behind reliable asynchronous execution, including execution state management, worker coordination, persistence, retries, idempotency, and failure recovery.

The goal is to build the orchestration engine from the ground up rather than wrap an existing workflow orchestration framework.

> StepPilot is currently under active development. The initial implementation is a minimal Go HTTP server; the workflow engine and persistence layer have not yet been implemented.

## Project goals

- Define reusable workflows through structured definitions.
- Validate and publish immutable workflow versions.
- Execute workflows asynchronously.
- Persist execution history and individual step attempts.
- Make failures observable and understandable.
- Gradually introduce durable execution and recovery mechanisms.

## Repository structure

```text
step-pilot/
├── backend/       # Go backend application
├── frontend/      # Future frontend application
├── services/      # Future independently deployable services
├── docs/          # Project and engineering documentation
├── .gitignore
└── README.md
```

The backend initially follows a modular monolith architecture. Separate services will only be introduced when there is a clear architectural reason.

## Current implementation

- Go HTTP server using the standard library.
- Local liveness endpoint: `GET /livez`.
- Graceful HTTP server shutdown.
- Server binds to `127.0.0.1:8080`.

The workflow engine, database, authentication, worker runtime, and execution APIs are not implemented yet.

## Technology

| Component | Technology |
|---|---|
| Backend | Go |
| HTTP | Go `net/http` |
| Database (planned) | PostgreSQL |
| Frontend (planned) | React, TypeScript |
| Deployment | Docker (planned) |
| Version control | Git |

## Getting started

### Prerequisites

- Go version supported by `backend/go.mod`
- Git
- Windows CMD, PowerShell, or another supported terminal

### Run the backend

From the repository root:

```cmd
cd backend
go fmt ./...
go test ./...
go run ./cmd/steppilot serve
```

The server listens on:

```text
http://127.0.0.1:8080
```

### Check application liveness

Open another terminal:

```cmd
curl.exe -i http://127.0.0.1:8080/livez
```

Expected response:

```json
{"status":"ok"}
```

Press `Ctrl+C` in the server terminal to shut it down gracefully.

## Engineering principles

- Explicit execution and state-transition semantics.
- Clear separation of orchestration logic and activity implementations.
- Persistent state as the foundation for recovery.
- Least-privilege access and data isolation.
- Testable components and deliberate abstractions.
- Documented architectural decisions and trade-offs.

## License

All rights reserved. No license has been granted for redistribution or reuse at this stage.
