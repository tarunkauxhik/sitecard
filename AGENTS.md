# Sitecard: rules for AI coding agents

Start: read docs/STATUS.md. Work on ONE task from "Next".
End: update docs/STATUS.md (done, next, open problems).

## Stack
Go (one module, go.mod at the root): services/api, services/worker-fast, services/aggregator, pkg/
TypeScript (added later): web, services/worker-browser, services/ai-reporter
Postgres, Redis Streams. Contracts in contracts/ are the source of truth.

## Rules
- Plan first: list your steps and wait for OK before editing.
- Every outbound call has a timeout (context). Every consumer is idempotent.
- Business logic in internal/<domain>: no HTTP, Redis or SQL types there.
- Structured logs with scan_id. Never log secrets or env values.
- Tests with every change. Run `task test` and `task lint` before saying done.
- No new dependency without one line explaining why.
- Never edit .env files, contracts/ (ask first), or touch the production VM.
- Never install anything globally. Project dependencies only.

## Environment
Dev: Windows 11 (PowerShell). CI and production: Linux arm64.
Local commands go in Taskfile.yml, not bash scripts.
Locally only Postgres and Redis run in Docker; Go services run with `air`.

## Commands
task up | task down | task test | task lint
