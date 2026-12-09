# Sitecard: rules for AI coding agents

Read by Codex, Cursor and Kilo Code directly, and by Claude Code via CLAUDE.md.

## Read first, every session
1. docs/CONTEXT.md once per new tool/session: environments, VM rules, history.
2. docs/STATUS.md: where the project is. Work on ONE task from "Next".
3. docs/PLAN.md: the section for your task (architecture, contracts, security, design rules).
4. docs/PLAYBOOK.md: how we work (only when the task touches workflow, CI or deploy).

At the end of a session: update docs/STATUS.md (done, half-done, exact next step, failing tests).

## Use codebase-memory MCP
- Before reading files one by one or grepping, use the codebase-memory MCP tools
  (search_graph, search_code, tracing, architecture) to find code and understand call paths.
- If the project is not indexed yet, call index_repository with this repo's path.
- If the MCP is unavailable, say so once and continue with normal file reading.

## Stack
Go (one module, go.mod at root): services/api, services/worker-fast, services/aggregator, pkg/
TypeScript (npm workspaces, added later): web, services/worker-browser, services/ai-reporter
Apache Kafka 4 for task/result events (franz-go in Go, @confluentinc/kafka-javascript in TS),
Redis 7 for cache/rate limits/locks/pub-sub, Postgres 16. contracts/ is the source of truth for messages.
Only the bus adapter imports the Kafka client; services use the bus interface.

## Rules
- Plan first: list your steps (max 6 bullets) and wait for OK before editing.
- Small changes: one task, one branch. Do not touch unrelated files.
- Never add feature branches to CI triggers.
- Every outbound call has a timeout (context). Every consumer is idempotent.
- Every outbound HTTP request or DNS lookup to a user-supplied host must go through internal/netguard.
- Business logic in internal/<domain>: no HTTP, Redis or SQL types there. Adapters at the edges.
- Structured JSON logs (slog) with scan_id. Never log secrets, tokens or env values.
- The AI reporter supports any OpenAI-compatible chat completions endpoint. Configure endpoint
  access only with `LLM_BASE_URL`, `LLM_MODEL` and `LLM_API_KEY`. Use placeholders such as
  `https://llm.example.com/v1` and `your-model` in code, docs, tests and examples. Keep provider names,
  real endpoint URLs and real model names out of the repository.
- Keep `LLM_API_KEY` out of logs, errors, responses and git. Never log prompts or model responses.
  AI report metrics contain sizes, token counts, source and latency.
- Errors wrap context: fmt.Errorf("fetch headers: %w", err).
- Tests with every change (tests first for logic). Run `task test` and `task lint` before saying done.
- No new dependency without one line explaining why. Never install anything globally.
- Never edit .env files, change contracts/ without asking, or touch the production VM.
- Follow docs/PLAN.md design and anti-slop rules for any UI or copy.
- Comments explain why, not what. No generated filler.

## Environment
Dev: Windows 11 (PowerShell). CI and production: Linux arm64.
Local commands live in Taskfile.yml, not bash scripts.
Locally only Kafka, Postgres and Redis run in Docker; Go services run with air.

## Commands
task up | task down | task ps | task api | task migrate | task test | task lint
