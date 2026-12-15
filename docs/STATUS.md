# Status

Steps 0 through 2 are complete. Step 3 task 4 runs the browser stack in production on
`feat/browser-prod`. Step 3 task 6 adds bot-protection detection and corrects browser quota
accounting on `feat/bot-detection`. Step 4 task 2 runs the AI reporter in production on
`feat/ai-prod`. Browser scans and AI reports are live: `BROWSER_SCANS_ENABLED` and `LLM_ENABLED` are
`true` on the VM (confirmed by Tarun, 2026-12-14). See `PLAN.md` section 11.

The Step 0 API is live at `https://api.viratkohli.tech/healthz` and returns `ok`.

Done:

- Repo, starter files, CI green on GitHub (arm64)
- Local Postgres + Redis healthy (`task up`)
- Hello-world api: GET /healthz with test, runs with `task api`
- Laptop and VM checked, with 2 GB swap added on the VM. Docker publishes the API on `127.0.0.1:8090`.
- docs/CONTEXT.md, docs/PLAN.md, docs/PLAYBOOK.md, AGENTS.md in the repo
- Decision: Apache Kafka for task/result events (ADR 0001)
- Local Kafka merged (#2). `task up` waits for Kafka on `127.0.0.1:9092` and all five topics and their DLQs.
- Three JSON Schema 2020-12 contracts and passing example tests merged (#3).
- Contract tests run via `task test` and GitHub Actions.
- Cloudflare and nginx serve `api.viratkohli.tech`. CI publishes the ARM64 API image to public GHCR
  and deploys it to the VM after checks pass on each merge to `main`. See `PLAYBOOK.md` section 6
  for the VM setup, manual script updates, and rollback.
- Step 1a: `internal/netguard` normalizes URLs and applies the SSRF policy to DNS answers,
  socket destinations, and HTTP redirects. Redirects strip credential headers across origins.
- Step 1b is implemented locally. `POST /v1/scans` checks the hostname with `internal/netguard`
  and saves the queued scan and fast-task outbox row in one transaction. `GET /v1/scans/{id}`
  reads the scan. `task migrate` applies the embedded SQL. Scan routes return `503 not_configured`
  when the API starts without `DATABASE_URL`.
- Step 1b uses pgx/v5 for the connection pool and parameterized queries, Goose v3 for embedded
  migrations, and jsonschema/v6 to check the Go outbox payload against the shared task contract.
- Step 1 task 2 is implemented locally. The API relays pending outbox rows to Kafka when both
  `DATABASE_URL` and `KAFKA_BROKERS` are set. The relay marks a batch after broker acknowledgments,
  retries pending rows after errors, and prunes published rows after 24 hours. `task kafka:tail`
  prints new messages from a local topic.
- Step 1 task 3 is implemented locally. `task worker-fast` consumes fast tasks, checks the final
  response through netguard, and publishes a `headers` result to `scan.results`. Kafka offsets
  commit after the result or DLQ record is acknowledged. Invalid tasks go directly to the DLQ.
- Step 1 task 4 is implemented and verified locally. Migration 00002 adds findings and the
  recent-scans index. `task aggregator` consumes `scan.results`, stores the first result per check,
  and finalizes scans when all checks arrive or the deadline passes. The API relay publishes
  `scan.completed`, and `GET /v1/scans/{id}` returns the stored results in `checks`.

- Step 1 task 5 (production pipeline) is merged (#12) and live.
  CI builds three ARM64 images in a matrix (`sitecard-api` with `/migrate`, `sitecard-worker-fast`,
  `sitecard-aggregator`). worker-fast and aggregator expose no port; their healthcheck runs the
  binary with `healthcheck`, which checks a heartbeat file in `/tmp`. `deploy/compose.prod.yaml`
  runs all five containers read-only. Kafka needs tmpfs for its generated config and an `exec` tmpfs
  `/tmp`, because the broker loads snappy's native library from there. `deploy.sh` checks the
  service set and the three image SHAs, starts Postgres and Kafka, migrates with
  `compose run --rm`, starts the apps, and checks `/healthz`. Secrets come from
  `/opt/sitecard/env/*.env` (see `deploy/env.example` and `PLAYBOOK.md` section 6).

- Step 1 task 6 (plain web report) is merged (#13).
  The api sends CORS headers on `/v1/scans*` only, for exact origins in `ALLOWED_ORIGINS`
  (unset = no CORS headers), and answers preflight `OPTIONS` with 204. `web/` is Next.js 16.5
  (App Router, TypeScript, Tailwind 4, no UI library) on Node 24. `/` posts the URL and shows the
  api's error inline. A failed fetch, including Cloudflare's 429 page (it has no CORS headers),
  shows one "too many scans or a network problem" message. `/scan/[id]` polls every second until
  `done`/`partial`/`failed`, stops after 60 s, and lists each check's findings by severity with
  evidence as plain text. `next.config.ts` sends HSTS, CSP, nosniff, Referrer-Policy and
  Permissions-Policy on every route. vitest covers grouping, evidence text and error messages. CI has a `web`
  job (lint, test, build). `task web` runs the dev server; `task test` and `task lint` include web.

- Step 2 task 1 is implemented on `feat/rate-limit`. The API checks the client IP and fixed-window
  rate limits before reading scan bodies or calling DNS or Postgres. Redis enforces the per-IP and
  global caps. The API falls back to local counters during Redis outages. Browsers can read the
  `Retry-After` header on 429 responses, and the web app displays the wait in seconds.

- Step 2 task 2 is implemented on `feat/tls-check`. Fast tasks publish independent `headers`
  and `dns_tls` results. The aggregator waits for both, and the report labels them Security headers
  and SSL & DNS. DNS/TLS probes use netguard for hostname lookup, HTTP, and raw TLS connections.

- Step 2 task 3 is implemented and verified on `feat/tech-check`. Headers and tech share one GET
  and report the same status and message when it fails. The worker publishes three results before
  committing the task offset. The aggregator waits for all three, and the report groups Tech stack
  findings by category.

- Step 2 task 4 is implemented on `feat/scoring`. Migration 00003 adds versioned reports. The
  aggregator stores one report in the scan completion transaction on both the result and deadline
  paths. `GET /v1/scans/{id}` includes `score`, with `null` for scans without a report. The web
  report shows the grade, overall and per-check scores, and the findings that drove the grade.

- Step 2 task 5 is implemented on `feat/live-progress`. The aggregator publishes check and
  completion events after commit, including deadline completions. The SSE API sends snapshots and
  updates from Postgres, rechecks every 5 seconds, and releases the subscription and IP slot on
  disconnect. The web report reconnects after a normal close and starts one-second polling after
  two consecutive connections fail before delivering an event.

- Step 2 task 6 adds a shared 35-case SSRF table for scan submission, the fast worker fetch, and
  the raw TLS dial. The source-scan test checks Go code for network calls that bypass netguard.
  A check must succeed before its findings can lower or cap the grade. The security model and
  verification steps are in [SECURITY.md](SECURITY.md).
- The web app includes Vercel Web Analytics for page views and Speed Insights for Core Web Vitals.
- Step 3 task 1 adds a pinned Smokescreen build and the isolated local `browser` network. The egress
  test checks the proxy's DNS, address and port policies, along with direct network isolation.
  CI builds and runs the test on AMD64 and ARM64.
- Step 3 task 2 adds the local Node 24 browser worker. `task worker-browser` starts the worker,
  pinned Chrome, and Smokescreen. A fresh Chrome profile runs one scan at a time behind the proxy.
  The worker publishes separate `perf` and `screenshot` results to `scan.results` before committing
  the task. The browser isolation job builds and runs the local profile on both AMD64 and ARM64.
- Step 3 task 3 is implemented on `feat/browser-wiring`. Migration 00004 stores each scan's
  `expected_checks` and `browser_skipped`. With `BROWSER_SCANS_ENABLED=true`, a Redis counter admits
  120 browser scans per hour across the API. Those scans add `perf` and `screenshot` and a
  `scan.tasks.browser` outbox row in the same transaction. At the cap or without Redis, the API
  creates a fast scan with `browser_skipped: true`. The aggregator completes each scan from its
  stored checks. Scoring v2 averages headers, SSL & DNS, and Lighthouse performance, and v1 reports
  keep their scores. GET and SSE return `expected_checks`. The report shows Performance, a validated
  JPEG screenshot, the skipped message, and "Not available" for expected checks with no result.
  The flag defaults to off in `deploy/env.example` and is on in production.

- Step 3 task 4 runs the browser stack in production on `feat/browser-prod`. It shipped with the
  switch off, and the switch is now on. CI builds six ARM64 images. `deploy/compose.prod.yaml` adds
  `egress-proxy`, `chrome` and `worker-browser` on the same isolated networks as the local compose, with no host ports, read-only
  filesystems, dropped capabilities, PID limits and healthchecks. Kafka's `BROWSER` listener on
  `kafka:29092` is bound to Kafka's `worker-kafka` address (`10.254.0.0/24`), so only the worker
  reaches it. The proxy reads the VM public IP from `/opt/sitecard/env/egress-deny.txt` (owner
  `deploy`, group `65532`, mode `0640`). `deploy.sh` now expects nine services and six image SHAs.
  `deploy/prod_isolation_check.sh` proves the boundary on the running containers.
  `PLAYBOOK.md` section 6 has the two-stage rollout: stage A brings the containers up and runs the
  check, stage B sets `BROWSER_SCANS_ENABLED=true` and recreates the api.

- Step 3 task 5 adds a 24-hour cache for done and partial reports, with Redis pointers and an
  indexed Postgres fallback. Migration 00005 stores the normalized URL's SHA-256 and enforces
  one active scan per URL. Redis speeds up coalescing and limits fresh requests to one per URL
  every 10 minutes. The aggregator updates the cache and releases in-flight keys after completion.
  The web report displays the cached completion age and offers “Scan again”.

- Step 3 task 6 detects vendor challenge pages in the fast and browser workers, flags the
  affected checks, and shows one vendor notice on the report. Scoring excludes the flagged checks
  and still uses an available DNS/TLS score. Cached and coalesced submissions spend no browser
  quota. The API refunds slots reserved for inserts that fail or lose a race.

- Step 4 task 1 adds the local AI reporter on `feat/ai-reporter`. Migration 00006 adds AI fields
  to reports. The reporter consumes `scan.completed`, validates and ranks fixes, and stores a
  deterministic fallback when generation is unavailable. GET and SSE include the `ai` section
  when ready. The `ai` Compose profile uses the reporter's gitignored `.env.local`.

- Step 4 task 2 runs the AI reporter in production on `feat/ai-prod`. It shipped with the
  LLM off, and the LLM is now on. CI builds seven ARM64 images. `deploy/compose.prod.yaml` adds
  `ai-reporter` on the `internal` and `egress`
  networks with no ports. It is read-only, drops all capabilities, has a 192 MB memory limit and
  a PID limit, and its healthcheck makes TCP-only dependency checks. `deploy.sh` expects ten
  services and seven image SHAs. On a rollback to an older manifest it stops the orphaned reporter.
  `LLM_ENABLED` (default `false`) gates the endpoint. Off, or with any of `LLM_BASE_URL`,
  `LLM_MODEL` or `LLM_API_KEY` missing, the reporter stores fallback recommendations and never
  calls the endpoint. It logs `"llm":"off"` or `"llm":"on"` at start. The web report shows
  "Recommended fixes" above the scan details as plain text. Links go only to the four docs hosts,
  and each fix links to its finding. Labels separate AI output from standard recommendations.
  "Writing recommendations…" shows for up to 25 s after completion. Each SSE stream lasts at most
  55 s, with one reconnect and then one final GET. `PLAYBOOK.md` section 6 covers the VM env file,
  turning the LLM on, and switching it off fast. Local `.env.local` files need
  `LLM_ENABLED=true` to keep calling the endpoint.

- Step 4 task 3 is implemented on `fix/ai-eval`. The last real eval (40% valid JSON, 0% injection
  resistance, 133 ms p50) failed mostly on calls that failed at once with no retry. The client now
  retries once after 429, 5xx and network errors within the 15 s budget, and failures carry a
  category without content. `parseReport` drops fixes and rejects summaries that copy 20+
  characters of evidence or carry a marker or an instruction override. The eval records one
  outcome per scan, scores injection resistance only over valid answers, compares models with
  `--models`, and `--check` enforces the pass bar in `PLAN.md` section 9.

- Step 4 task 4 is implemented on `fix/ai-quality`. The chosen model's prior run returned 18
  `ok`, four harmless quotes flagged as `injection_echo`, and three timeouts. The reporter now
  allows ordinary evidence quotes, drops bad fixes individually, and fills uncovered critical
  and warning findings with labeled templates. It uses a 25 s call deadline and a 900-token
  output limit. The web wait is 30 s. The eval paces sequential calls, reports model and total
  coverage, and checks a 20 s p95 target for recommendations after scan completion.
  The follow-up asks for strict structured output and remembers downgrades to JSON object and
  plain text. The reporter extracts a JSON object from surrounding text, shortens overlong prose,
  and makes one repair request for invalid JSON or schema within the original deadline. Eval and
  logs count repair requests and output modes.
  On `fix/ai-fewer-fixes`, the prompt and model schema cap answers at five fixes, critical first.
  The model hit the 900-token cap on the largest real fixture and timed out on another. The
  final report can include up to eight fixes with template fills.
  On `fix/ai-prod-tokens`, the output limit is 1,500 tokens. Reporter logs record each failed
  attempt's category and number. Unusable truncated replies count as `length` and get one repair
  within the original deadline. The eval now has 30 fixtures, including five invented scans with
  all five checks and 12–18 findings per scan.

- CI speedup is implemented on `ci/speed`. PRs run checks for changed areas and `ci-ok` gates
  the result. Main pushes run the full suite. Buildx uses a GHCR cache and the two isolation
  matrices load prebuilt images on x64 and ARM64. Only the main image job writes to GHCR.

- Step 4 task 5 redesigns the landing and scan report on `feat/ui`. [DESIGN.md](DESIGN.md) records
  the inspection-card rules and the real `example.com` sample. The report shows expected checks
  as they return, an issued grade with its report ID, a share link, and evidence with passing
  findings collapsed. The routes keep the existing content security policy and rendering checks.

- Step 5 observability part 1 (tracing and metrics) was merged in #40. Every service
  exports OTLP/HTTP when `OTEL_EXPORTER_OTLP_ENDPOINT` is set and installs nothing when it is
  unset. Export is batch-only with bounded queues and 5 s timeouts, metrics go out every 60 s, and
  each service flushes for up to 3 s on shutdown. Sampling is parent-based, with the root ratio set
  by `OTEL_TRACES_SAMPLER_ARG` (default 1). Migration 00007 stores the W3C `traceparent` in each
  outbox row. The relay continues that trace, the Kafka adapters write and read it in record
  headers, and the deadline sweeper reuses the task row's trace, so one scan is one trace from
  `POST /v1/scans` to the AI report. Spans cover HTTP routes except `/healthz`, outbox publish, Kafka consume,
  each check, aggregation, the AI report and the LLM call (attempts, repairs, failure categories,
  tokens and source, with no content, model name or endpoint). Metrics cover scan duration by
  status, submissions by result, cache hits by layer, rate-limit rejections, browser quota used,
  outbox backlog and oldest age, DLQ messages, check durations, AI source counts and latency, and
  a last-success time per consumer group. `deploy/otel/collector.yaml` runs in production as
  `otel-collector` (pinned by digest, 128 MB, no ports), scrubs IPs and query strings, adds
  Kafka consumer lag, and forwards to the OTLP backend in `otel-collector.env`. `task otel` runs
  it locally with a debug exporter. No alerting yet.

- Step 5 observability part 2 is implemented on `feat/dashboard`.
  `deploy/grafana/sitecard-dashboard.json` is the dashboard as code, with rows for the overview,
  pipeline, checks, AI reporter and SLOs. [SLO.md](SLO.md) defines three 30-day targets: API
  availability 99.5%, scan latency 95% within 60 s, and AI reports 95% within 45 s. New metrics are
  `sitecard.http.requests`, `sitecard.ai.ready_time` and `sitecard.browser.quota_limit`. Counters the
  dashboard reads start at zero, so the first event after a restart is counted.
  `go test ./deploy/grafana` fails on a query that reads a metric the code doesn't emit. No alerting.

- Step 5 load test is on `feat/loadtest`, with a partial run. `task loadtest` runs k6 against an
  isolated local stack. The instant target kept up at 1,800 scans/min (120 s hold), where the outbox
  relay and Kafka's 1 CPU limit it. The 500 ms target has smoke numbers only: about 120/min, limited
  by worker-fast handling one task at a time. [LOADTEST.md](LOADTEST.md) lists what was cut short.
  `deploy.sh` no longer hangs in an interactive terminal.

- Backups are live on the VM. The first backup and restore test passed on 2026-12-14, and the nightly
  and weekly timers are enabled (confirmed by Tarun). Files are encrypted to a post-quantum age key,
  which needs age v1.3 or newer (`PLAYBOOK.md` section 6, "Backups").

- The launch README was merged in #46, and the real screenshots in `docs/images/` in #48.

- AI report reliability is on `fix/llm-reliability`. Two of the last three production reports fell
  back with `length` and then `timeout`, because the model spent most of its output tokens on
  reasoning. The reporter now asks for low reasoning effort and shorter fixes (prompt version 5),
  doubles the output limit after `length`, and reports token counts per call in logs and Grafana.

Next:

1. After merging `fix/otel-config-reload`, install `deploy.sh` from the merge commit and deploy that
   commit again (`PLAYBOOK.md` section 6, "Install deploy.sh from a commit"). Then check that
   `otel-collector` shows `Up` (not `Restarting`), its logs and memory, and that one scan shows as
   one trace in the backend.
2. After `fix/llm-reliability` deploys, import the dashboard again (`PLAYBOOK.md` section 6, "Grafana
   dashboard"). Check that new scans show `llm` under **Reports by source** and that the output p95 in
   **Tokens per LLM call p95** stays below 1,000.
3. Implement queue position from `PLAN.md` section 11.
4. Confirm the Redis setup for live progress and check `REDIS_URL` in `aggregator.env` using
   `PLAYBOOK.md` section 6, VM setup step 9.
5. Enable Web Analytics and Speed Insights in the Vercel project and verify the events after deployment.
6. Install `deploy.sh` from the #44 merge commit, `0444074` (`PLAYBOOK.md` section 6).
7. Run `task loadtest` to the end (about an hour) to replace the partial numbers.

Open problems:

- worker-fast handles one task at a time, so slow sites limit it to roughly 120 scans/min.
- A duplicate request can start a second scan of a URL if the first finishes while the request is
  being handled (`LOADTEST.md`, "Known race").
- With Kafka limited to 1 CPU on an empty volume, the topic setup hook hit its 90 s timeout on the
  laptop. Production has the same limit, so check it before recreating the Kafka volume.
- All services share one Postgres user (`sitecard`, the database owner). Give api, aggregator and
  migrate their own roles with the least rights they need, together with Redis ACLs.
- The worker heartbeat proves the process is alive, not that Kafka polling makes progress.
  `sitecard.worker.last_success` now shows progress in telemetry, but healthchecks still use the
  heartbeat.
- Kafka and Postgres images are pinned by tag, not digest.
- Vercel preview deployments (`*.vercel.app`) are not in `ALLOWED_ORIGINS`, so they cannot start
  scans.
- Container memory limits now total about 4.03 GB, just over the ~4 GB budget, after adding the
  128 MB collector. Trim another limit or raise the budget after watching `docker stats` in
  production.
- Telemetry has no alerts yet. Alert on SLO burn, `sitecard.worker.last_success` age, consumer lag,
  outbox oldest age and DLQ messages.
- API availability is measured inside the api, so it can't see the api being down. Add an outside
  uptime check.

Verification (2026-12-07), `feat/tls-check`. `task test` with local Postgres, Kafka, and Redis,
`task lint`, and the web production build passed. A local scan of `github.com` reached `done`
with both checks and one fast-task offset advance. The local report route responded and the built
report bundle contained both labels. Browser access was unavailable.

Verification (2026-12-08), `feat/tech-check`. `task test` with local Postgres, Kafka, and Redis,
`task lint`, and the web production build passed. Local scans of `vercel.com` and `wordpress.org`
each reached `done` with three checks and one fast-task offset advance. Vercel showed Vercel and
Next.js. WordPress.org showed WordPress with a generator version, nginx, and Google Tag Manager.
The default local connections timed out. The successful smoke run preferred IPv4 in a temporary
worker build with netguard validation enabled.

Verification (2026-12-08), `feat/scoring`. `task test` with local Postgres, Kafka, and Redis,
`task lint`, and the web production build passed. The local API returned A (100/100) for
`github.com`. The HTTP-only `httpforever.com` scan returned C (100/100 from Security headers),
with SSL & DNS unavailable and a critical HTTPS finding capping the grade. Both local report
routes responded. Web tests rendered the grade and explanation, and browser access was unavailable.

Verification (2026-12-08), `feat/live-progress`. `task test` with local Postgres, Kafka, and Redis,
`task lint`, and the web production build passed. The actual report client received a queued
snapshot, check updates, and completion on one SSE request with no browser-side polling when run
through Node's EventSource. With local Redis stopped, a second scan completed on one stream
through the Postgres fallback. Redis was restarted. The browser Network tab remains unverified
because the browser host was unavailable.

Verification (2026-12-08), `test/ssrf-table`. `task test` with local Postgres, Kafka, and Redis,
`task lint`, and the web production build passed. All 35 SSRF cases and the Go source scan passed.
Vercel dashboard events still need deployment verification.

Verification (2026-12-08), `feat/egress-proxy`. `task test` with local Postgres, Kafka, and Redis
and `task lint` passed in a clean copy after npm hit a Windows file lock in the working tree.
`deploy/egress_test.sh` passed on Docker Desktop AMD64, and the ARM64 image built with UID 65532.

Verification (2026-12-08), `feat/worker-browser`. Both isolation scripts passed on Docker Desktop.
A browser task for `https://example.com` produced valid `perf` and `screenshot` results on
`scan.results`, and the Chrome watchdog closed an idle CDP session and removed its profile.
The ARM64 image built locally and its Chrome executable reported version `158.0.8127.107`.
`task test` and `task lint`, including the worker typecheck, passed in a clean copy after a Windows
file lock prevented npm from reinstalling the web dependencies in the working tree.

Verification (2026-12-09), `feat/browser-wiring`. `task test` with local Postgres, Kafka, and Redis
(no skipped integration tests), `task lint` including the worker typecheck, and the web production
build passed. Locally the Go integration tests need `TEST_DATABASE_URL` (the `sitecard_test`
database), `TEST_KAFKA_BROKERS`, and `TEST_REDIS_URL`; without them they skip. The `internal/db`
outbox-lock tests and the aggregator test now share a Postgres advisory lock, which fixes timeouts
when `go test` runs both packages at once. With the browser profile and `BROWSER_SCANS_ENABLED=true`,
the API on `127.0.0.1:8090` and a web-app scan of `example.com` reached `done` with all five checks:
grade D (69/100) from Security headers 40, SSL & DNS 70, and Performance 98, with the screenshot
shown. An earlier run was invalid because stale api, aggregator, and worker-fast processes from old
temp builds shared the Kafka consumer groups; check for them before a local end-to-end run.

Verification (2026-12-09), `feat/browser-prod`. `task test` with local Postgres, Kafka, and Redis,
`task lint` including the worker typecheck, `actionlint`, and `bash deploy/deploy_test.sh` passed.
`docker compose -f deploy/compose.prod.yaml config` rendered with dummy env files, and its service
and image lists matched the new `deploy.sh` expectations. `bash deploy/browser_isolation_test.sh`
passed: Chrome loaded `example.com` through the proxy and reached no private target, and a browser
task produced valid `perf` and `screenshot` results. The three production healthcheck commands ran
green inside real containers, including the new `/healthcheck` binary in the proxy image.
`deploy/prod_isolation_check.sh` ran against the local stack: 31 PASS, no FAIL, exit 0, and exit 1
with one FAIL when the VM public IP was unknown. Nothing was run on the VM.

Verification (2026-12-09), `feat/cache-coalesce`. `task test`, `task lint`, and the web production
build passed. Two integration runs submitted 50 concurrent POSTs with Redis enabled and then
disabled. Each run created one scan and one fast-task outbox row. In headless Chrome, 20 tabs sent
the same URL through the normal web form with distinct test client IPs. All got the same scan ID,
19 coalesced, and Postgres had one scan row. A repeat POST took 12.3 ms and returned the cached
partial report. “Scan again” created a new scan and a second request showed the cooldown. Redis
held the completed scan ID with a 24-hour TTL and had released the in-flight key. The final migration
was verified in isolated Postgres. The existing local development and test databases still have
the preliminary version of migration 00005 applied and need reconciliation before use with this branch.

Verification (2026-12-09), `feat/bot-detection`. `task test`, `task lint`, and the web production
build passed. The Go tests ran with isolated Postgres and local Redis and Kafka. With and without
Redis coalescing, 50 concurrent submissions produced one scan, one browser slot spent, and one
task per worker. Headless Chrome with Lighthouse flagged a Cloudflare fixture and left a plain
403 unflagged.

Verification (2026-12-09), `feat/ai-reporter`. `task test`, `task lint`, the TypeScript checks,
and the 25-fixture mock eval passed with local Postgres, Kafka and Redis. Completed scans returned
matching AI sections from GET and SSE using fallback and the keyless mock endpoint.

Verification (2026-12-09), `feat/ai-prod`. `task test` with local Postgres, Kafka and Redis
(all 40 reporter tests ran, none skipped), `task lint`, the web tests and production build,
`bash deploy/deploy_test.sh` and `actionlint` passed. `docker compose -f deploy/compose.prod.yaml
config` rendered with dummy env files, and its ten services and seven Sitecard images matched
`deploy.sh`. Reporter tests show that the switch off, an unknown value, each missing or invalid
setting, or an invalid cap returns fallback recommendations without a fetch, and that the
switch on with all settings calls the endpoint once. The web tests fail under Git Bash with
"failed to find the current suite" because the `/c/` working directory loads vitest twice.
Run them from PowerShell. Nothing was run on the VM.

Verification (2026-12-09), `fix/ai-eval`. In `services/ai-reporter`: lint, typecheck, `npm test`
(62 passed, the 2 Redis and Postgres integration tests skipped without `TEST_*` URLs) and
`npm run eval:mock` (25 scans all `ok`, pass bar PASS) passed. Against a closed loopback port,
`--check` recorded 25 `network` outcomes after one retry each and exited 1. The real eval was
not run.

Verification (2026-12-09), `ci/speed`. `actionlint`, `task test` with Postgres, Kafka and Redis,
`task lint`, the web production build, the reporter mock eval, both x64 isolation scripts with
prebuilt images, and `deploy/deploy_test.sh` passed.
The pinned filter returned no areas for a docs-only Git diff. Workflow checks selected just
`changes`, `secrets`, and `ci-ok` for docs-only PRs and every job on main, and rejected failed or
cancelled dependencies and skipped change detection. After `ci-ok` appears on a GitHub PR,
replace `go`, `contracts`, and `secrets` in the `protect-main` required checks with `ci-ok`.
Hosted timings and the GHCR cache export are pending a run of the new workflow.

Verification (2026-12-09), `fix/ai-quality`. `task lint`, web typechecking, and `task test` with
local Postgres, Kafka and Redis passed. All 70 reporter tests ran. The mock eval passed with
25 of 25 fixtures `ok` and 100% injection resistance across the five attack fixtures. The real
eval then returned 21 `ok`, three `invalid_json`, and one `schema`. Valid JSON and coverage were
84%, injection resistance and grounding were 100%, and p95 was 10.3 s.

Verification (2026-12-09), structured-output follow-up on `fix/ai-quality`. `task lint`, web
typechecking, and `task test` with local Postgres, Kafka and Redis passed. All 77 reporter tests
ran. The mock eval passed 25 of 25 fixtures. The real eval for this revision is pending.

Verification (2026-12-09), `fix/ai-fewer-fixes`. `task lint`, including reporter typechecking,
and `task test` with local Postgres, Kafka and Redis passed. All 77 reporter tests ran. The mock
eval passed 25 of 25 fixtures with 96% model coverage and 100% total coverage. The largest
fixture used five model fixes and three template fills. Rerun the real eval with `--check`.

Verification (2026-12-09), `fix/live-issues`. Live and cached reports pick up recommendations
after scan completion through SSE or uncached GETs. The regression tests release AI 12 s after
completion and cover both a dropped and a silent stream. The API serves pending reports with
`no-store` for 30 s. Redis and Postgres reuse scans only when every expected check succeeded or
encountered bot protection. Incomplete grades show the number of contributing scores, running
checks show scores as they become known, and the production CSP excludes the local API origin.
`task test` with disposable local Postgres and local Kafka and Redis, `task lint`, the web production
build and CSP check, the browser worker tests, `deploy/deploy_test.sh`, and
`deploy/browser_isolation_test.sh` passed.

Local Docker Desktop AMD64 timings use the existing egress proxy and one attempt per site per
configuration. The baseline used the performance category, a 25 s worker limit and 1 Chrome CPU.
The updated worker used six audits, a 45 s worker limit and 1.5 Chrome CPUs. Chrome used 1.2 GB
in both runs. Times cover the browser worker from launch to outcome.

| Site | Before | After |
| --- | --- | --- |
| vercel.com | 25.0 s, timed out | 26.7 s, performance and screenshot OK |
| github.com | 25.0 s, timed out | 42.9 s, performance and screenshot OK |
| example.net | 8.0 s, performance and screenshot OK | 6.5 s, performance and screenshot OK |

Verification (2026-12-09), `fix/ai-live-v2`. A completion timestamp slightly ahead of the browser
clock reproduced the live report showing Done and closing SSE without any follow-up requests.
The report now polls every 3 s until recommendations arrive or the 45 s window ends. Both live
and cached reports use uncached GETs, and the API uses the same pending window. The React regression
test uses the `jsdom` dev dependency to mount the report and verify that fixes appear when GET
returns them 12 s after completion.

Lighthouse waits 10 s for first contentful paint and 15 s for page load. Local Docker AMD64 smoke
tests returned both browser results in 37.5 s for `github.com` and 7.0 s for `example.net`. Each run
logged `scan_id` and `duration_ms`. The fast worker uses the final hostname or corroborating Pages
headers for GitHub Pages detection. The regression covers `github.com` and a Pages custom domain.
`task test` with local Postgres, Kafka and Redis, `task lint`, the web production build and typecheck,
and the worker-browser checks passed.
Production ARM timing is pending release verification.

Verification (2026-12-09), `fix/ai-prod-tokens`. `task lint` (including reporter typecheck) and
`task test` with local Postgres, Kafka and Redis passed. All 80 reporter tests ran. The mock eval
passed all 30 fixtures and met the pass bar. Next, run `npm run eval -- --check` from
`services/ai-reporter` against the configured endpoint.

Verification (2026-12-10), `feat/ui`. `task test` passed with disposable Postgres and local Kafka
and Redis (69 web tests). `task lint` and the web production build passed. Lighthouse 13.7.0 on
the local production `/` scored 100 in Performance, Accessibility, Best Practices, and SEO in
both themes. LCP was 0.77 s in light mode and 0.76 s in dark mode, with zero CLS and 149,976 bytes
of initial JavaScript transferred in each. Next, review the branch and verify telemetry on a Vercel
deployment with platform system environment variables exposed.

Landing visual follow-up (2026-12-10), `feat/ui`. Chrome confirmed the shared content edges and
10px example hint gap in dark desktop mode, a 250px sample screenshot, and no overflow at 320px.
The “How it works” header link stays hidden until `/how-it-works` ships in part 2. `task test`,
`task lint`, and the production build passed. Lighthouse on the final build scored 100 in all
four categories in both themes, with zero layout shift and 149,966 bytes of initial JavaScript.

Report visual follow-up (2026-12-10), `feat/ui`. Copy link sits below the placard and its polite
confirmation clears after two seconds. One status line shows live progress or the scored findings,
and the cache notice uses muted text with a text-style rescan button. Prompt version 4 makes
warning-only reports lead with the first ranked fix, including standard and gap-filled reports.
`task test` (73 web and 81 reporter tests), `task lint`, the production build, and the 30-fixture
mock eval passed. Chrome verified the report at 320px and confirmed the Next.js indicator was
absent from both production routes.

UI part 2 (2026-12-10), `feat/ui-part2`. The architecture page and header link are in place.
The landing cover prerenders, while report previews use the stored grade and hostname and show
unissued states when needed. The not-found and runtime-error pages offer a single recovery action.
`task test` (78 web tests), `task lint`, and the production build passed. Chrome verified visible
keyboard focus and layout at 375px, runtime retry, and 1200 × 630 previews. Lighthouse scored 100
in all four categories in both themes on `/`, with zero layout shift and 149,944 bytes of initial
JavaScript transferred.
Follow-up fixes: a plainer site description, a one-day immutable cache for final report previews
(pending and unavailable previews stay `no-store`), and How it works sections on reliability and
browser isolation with a link to the source. `task test` (78 web tests) and `task lint` passed. One
`task test` run failed to load all 13 web suites ("Vitest failed to find the current suite"), then
passed on rerun; the cause is not known.

Reporter summary follow-up (2026-12-10), `fix/ai-summary-lead`. Preserve substantive summaries
and remove an opening sentence that only states there are no critical findings. Use the first
ranked fix if no summary text remains. The change applies to generated and cached reports and
keeps prompt version 4. `task test` (82 reporter tests), `task lint`, and the 30-fixture mock eval
passed.

Backups (2026-12-10), `feat/backups`. `deploy/backup/pg_backup.sh` dumps Postgres and its roles
nightly, writes checksums, encrypts with age, uploads with rclone, and keeps 7 daily and 4 weekly
sets locally and remotely. `restore_test.sh` restores the newest set into a throwaway Postgres with
no network and checks tables, scan rows and the goose version. systemd units run both as `deploy`.
A new CI `backup` job runs them against a migrated, seeded Postgres. `backup_test.sh` passed in
Debian with fake tools, and mutating retention or encryption made it fail. A real local
backup and restore against Docker Postgres passed in about 1 s. The wrong-version, corrupted-dump and
empty-scans cases each exited 1 and left no container behind. shellcheck, actionlint and
`systemd-analyze calendar` passed. `task test` and `task lint` cover no shell scripts; see the PR
for their results. Removed leftover merge markers from the end of this file.

Observability part 1 (2026-12-11), `feat/otel`. `task test` (Go with disposable Postgres and
local Kafka and Redis, contracts 4, web 78, worker-browser 16, ai-reporter 85, none skipped),
`task lint`, `bash deploy/deploy_test.sh`, shellcheck, actionlint and
`bash deploy/otel/scrub_test.sh` passed. The scrub test reported 17 failures when the scrub
processor was taken out of the pipelines. The new integration tests check that a traceparent
written to an outbox row reaches the Kafka consumer's span through the real relay and broker. They
also check that, with an unreachable collector, a scan completes on the result and deadline paths
within 2 s, that both completion rows carry the request's trace, and that flush returns within its
timeout. The TS tests run the reporter and browser worker handlers against an unreachable
collector, and check that trace context survives awaits and reaches published results. A local
smoke run with `task otel` and the api, worker-fast and aggregator on the host took a scan of
`example.com` with a secret query string to `done`. All 12 of its spans were in one trace, including
both outbox publishes. The collector output had no query string, IP address or hostname. Kafka
consumer lag and the new `sitecard.*` metrics arrived on the 60 s interval. The TS services were
not run in containers against the local collector. Nothing was run on the VM.

Collector config permissions (2026-12-11), `fix/otel-config-perms`. In production the collector
crash-looped with `permission denied` on its config, because `deploy.sh` runs with umask 077 and
saved `releases/<sha>.otel.yaml` as 0600. The deploy still reported success, because the
collector has no healthcheck. `deploy.sh` now makes the config 0644 before every start,
including rollbacks to configs saved by the old script. After `up` it checks the collector state
once a second for 10 seconds and rolls back if it is ever not `running`. `deploy_test.sh` checks
the 0644 mode under umask 077, the repair of a 0600 config on rollback, and a rollback when the
collector is restarting. Removing either fix made it fail. It ran in no CI job before and now runs
in the `otel` job, which also triggers on `deploy/`. `scrub_test.sh` mounts the config as a single
file like Compose does, copied under umask 077. On Linux it first checks that the pinned
non-root image cannot read the 0600 file. That check passed in a Linux container. The full scrub
passed under Git Bash, where Docker Desktop ignores file modes. The exporter `otlphttp` is renamed
to `otlp_http`: collector 0.166 warned about the old alias twice at startup and warns about
nothing now. `validate` passes for the production and local configs. shellcheck and actionlint
passed. The api no longer starts a span for `/healthz`, which the
container healthcheck calls every few seconds. It is the only health route in any service.
`TestHealthzHasNoSpan` failed before the change and passes now.

Collector config reload (2026-12-14), `fix/otel-config-reload`. The deploy of 91403c7 (#41) left the
old collector running with its old config, because Compose leaves a config file's path and content
out of the service hash. `deploy.sh` now passes the sha256 of `releases/<sha>.otel.yaml` to Compose,
and `otel-collector` carries it as the label `sitecard.config-sha256`. `deploy_test.sh` checks the
hash each deploy and rollback passes. With the real Compose and manifest it also checks that the
service hash changes with the config and not with the release. It failed in all four variants tried:
no label, a label that follows the release, no hash passed, and the release SHA passed as the hash.
With the pinned collector image in a throwaway project, a new release with the same config kept the
container, and a changed config and a rollback each recreated it. Nothing was run on the VM.

Dashboard and SLOs (2026-12-14), `feat/dashboard`. `task test` with disposable Postgres, Kafka and
Redis (web 78, worker-browser 16, ai-reporter 86, contracts 4, none skipped), `task lint` and
actionlint passed. Renaming a Go metric, changing a TypeScript metric's unit, disabling the
collector's lag metric and dropping a `_ratio` suffix each made the dashboard test fail. Removing a
zero start or the panic handling made the other new tests fail. Prometheus 3.17 confirmed the
metric names after OTLP conversion. In a throwaway stack with the production collector config,
Prometheus and Grafana, every panel query returned data, and the first 5xx after an api restart was
counted. The SLO panels matched hand calculations on 35 days of synthetic data. worker-browser did
not run in that stack, so scans with browser checks ended partial at the deadline. Nothing was run
on the VM or against the production metrics backend.

Launch README (2026-12-14), `docs/launch`. The three commands under "Run locally" ran against an empty
Compose project, and a scan of `example.com` reached `done` with all three fast checks. `task test` with local
Postgres, Kafka and Redis and `task lint` passed.

HTTPS redirect false positive (2026-12-15), `fix/redirect-check`. `dns_tls.redirect` passed only when
the HTTPS target had the scanned hostname, so `http://python.org` redirecting to
`https://www.python.org/` got a warning. It now passes for a 301, 302, 307 or 308 to any absolute
https URL without userinfo, and shows the target's scheme and host as evidence. `ScoreVersion` is 3.
The report cache ignored that version before. Now Redis and Postgres reuse a scan only when its
report has the current version, so the first scan of each URL after the deploy runs again. Old report
links still work. The redirect cases failed on the old check, and the new cache test failed without
the version rule. `task test` with local Postgres, Kafka and Redis (contracts 4, web 78,
worker-browser 16, ai-reporter 86, none skipped) and `task lint` passed. On Windows, run `task test`
from `C:\`, because Vitest fails to load the web tests from a lowercase `c:\` path. Merged as #45.
Next: scan `http://python.org` in production and check that the redirect finding passes.

AI report reliability (2026-12-15), `fix/llm-reliability`. Before the change, the two largest eval
fixtures used 1,457 and 1,777 output tokens, of which 1,003 and 1,367 were reasoning, and took 26.9 s and
12.2 s. The endpoint rejects effort `none` and accepts `low`. The real eval for prompt version 5 passed
with `--check` on all 30 fixtures: valid JSON 100%, grounding 100%, covered total 100% (83.3% by model),
injection resistance 100% of 5, p50 3.4 s and p95 9.0 s, with no failed calls or repairs. The largest
answer used 801 output tokens. Thirty more calls on the five production-sized fixtures all returned a
report on the first attempt, with at most 822 output tokens and 10.2 s.
`task test` (contracts 4, web 78, worker-browser 16, ai-reporter 87 passed and 2 skipped) and `task lint`
passed. The Postgres, Kafka and Redis tests were skipped locally because Docker was not running. CI runs them.
