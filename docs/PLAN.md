# Sitecard: project plan

Sitecard scans any website in about 30 seconds and returns one report: security headers, SSL/DNS,
tech stack, performance, and an AI-ranked fix list with the exact change to make. It is a portfolio
project built to learn event-driven architecture, microservices and caching on a real, public product.

This file is the "what and why". `PLAYBOOK.md` is the "how we work and deploy".
`STATUS.md` is "where we are right now".

---

## 1. Goals and non-goals

**Goals**
- One input, instant value: URL in, first results in ~3 s, full report in ~30 s.
- Every finding backed by evidence the user can expand (raw header, cert dates, slow request).
- A fix list a non-expert can act on.
- Show real system design: fan-out/fan-in over Apache Kafka, independently scaled workers,
  request coalescing, multi-layer caching, backpressure, graceful degradation, SSRF defence.
- Real traffic without needing an audience: the "State of Indian Websites" scan of ~1,000 sites.

**Non-goals (v1)**
- No crawling whole sites (one page per scan), no logged-in scanning, no uptime monitoring.
- No mobile app. Web + public REST API only.
- No Kubernetes, multi-region or payments.

---

## 2. Users

| User | Wants | Does |
| --- | --- | --- |
| Student / indie dev | "Is my project site embarrassing?" | Scans, fixes top 3, rescans |
| Freelancer / agency | A credible audit for a client | Shares the report link |
| Non-technical owner | "Is my website OK?" in plain words | Reads summary, forwards fix list |
| Developer | Automated checks | Uses the REST API |
| Public / LinkedIn readers | How Indian sites are doing | Browses `/india` |

No signup to scan. GitHub login only for API keys.

---

## 3. Pages and flows

| Page | URL | Purpose |
| --- | --- | --- |
| Landing | `/` | Explain in 5 s, get a URL typed in; real example reports under the box |
| Live scan | `/scan/:id` | Each check flips to done as results arrive (SSE) |
| Report | `/r/:domain` | Grade, fix-first list, findings with evidence, history, share |
| History | `/r/:domain/history` | Score over time |
| India report | `/india` | Aggregate stats + explorer (Postgres filters) |
| How it works | `/how-it-works` | Architecture explained, real trace of a scan |
| API docs | `/docs` | REST reference, curl examples |
| API keys | `/keys` | GitHub login, create/revoke keys |

**Main flow**

```mermaid
flowchart LR
  A[Enter URL] --> B[Validate + SSRF check]
  B -->|blocked / invalid| E[Inline error]
  B --> C{Cached in last 24h?}
  C -->|yes| R[Report page]
  C -->|no| D{Scan already running?}
  D -->|yes, join it| L[Live scan page]
  D -->|no| S[Start new scan] --> L
  L -->|all checks done or deadline| R
```

**Edge states every page handles:** invalid URL, blocked target (private IP), site down/timeout
(partial report), busy (queue position), rate limited (when next scan is allowed), AI unavailable
(rule-based fix list, labelled).

---

## 4. Design and UX rules

**Look:** an inspection report from a serious lab. Off-white paper background, near-black ink, ONE
accent colour (amber) for the primary action. IBM Plex Sans for UI, IBM Plex Mono for data. Big
monospace letter grades. Thin 1px rules, no shadows. Dark mode via tokens. Motion only when it means
something; respect `prefers-reduced-motion`.

**UX principles**
1. Value in 3 seconds (fast checks report first).
2. Show your work: every finding links to evidence.
3. Plain words first, raw detail on demand.
4. Honest states: queued, running, partial, failed, cached, with timestamps. No fake progress.
5. One primary action per screen.
6. No walls: no signup, email capture or cookie popup before value.
7. WCAG 2.2 AA, full keyboard use.
8. Our own site must score A on Sitecard.

**Engaging without slop:** 3 real recent reports as cards under the scan box; "See an example report"
one click away; before/after after a rescan ("C → B, 2 fixes done"); errors that teach.

**Anti-AI-slop: never**
- Gradients, glassmorphism, blobs, 3D illustrations, emoji icons, sparkle/"AI-powered" badges.
- The "three icon cards" features row. Fake testimonials, logos or counters (all numbers are live).
- Words: unlock, supercharge, seamless, effortless, revolutionize, elevate, cutting-edge.
- Vague claims ("blazing fast"). Say the number.

**Responsive:** mobile < 640px (one column, accordions, 44px touch targets), tablet 640–1024 (two
columns), desktop > 1024 (score rail | findings | sticky fix list). Landing JS < 150 KB, LCP < 2 s.

---

## 5. Architecture

One scan fans out through Apache Kafka to two kinds of workers and fans back in to an aggregator.
Five small services, each with a reason to exist, plus Kafka, Postgres and Redis.

```mermaid
flowchart LR
  U[Browser] -->|REST + SSE| API[api]
  API --> PG[(Postgres)]
  API <--> R[(Redis: cache, limits, pub/sub)]
  API -->|scan.tasks.fast| WF[worker-fast]
  API -->|scan.tasks.browser| WB[worker-browser]
  WB -->|CDP| C[Chrome] --> P[egress proxy] --> NET((Internet))
  WF -->|scan.results| AG[aggregator]
  WB -->|scan.results| AG
  AG --> PG
  API -->|scan.completed| AI[ai-reporter] --> LLM[LLM API]
```

| Service | Lang | Job | Why separate |
| --- | --- | --- | --- |
| `api` | Go | REST, URL validation, SSRF guard, rate limits, cache, coalescing, creates scan + tasks, SSE | Only public entry; stateless |
| `worker-fast` | Go | Headers, DNS/TLS, tech-stack checks (3 modules) | Fast and cheap; scale together |
| `worker-browser` | TS | Runs Lighthouse and publishes performance and screenshot findings | Slow, ~1 GB per browser, own queue |
| `chrome` | Chrome for Testing | Runs each local browser scan behind the egress proxy | Isolates untrusted pages from Kafka and app services |
| `egress-proxy` | Go (Smokescreen) | Enforces destination policy for browser traffic | Gives Chrome a controlled route to the internet |
| `aggregator` | Go | Collects results, writes findings, scores, decides completion | One owner of scan state |
| `ai-reporter` | TS | Findings → validated fix list | Slow external call, own budget/fallback |

Arrow labels are Kafka topics. Infra: Apache Kafka 4 (single broker, KRaft, no ZooKeeper) for
task/result events; Redis 7 for cache, rate limits, in-flight locks and SSE pub/sub; Postgres 16;
Smokescreen egress proxy; Grafana Cloud (OpenTelemetry). Services talk to a small bus interface
(`Publish`, `Consume`), so business logic never imports the Kafka client directly.

### Browser egress

Smokescreen supplies the forwarding and connect-time IP checks. Sitecard builds it from a pinned
commit for Linux AMD64 and ARM64 and runs it as a non-root user in a distroless image. It resolves
targets inside the proxy, rejects the request if any answer is blocked, and dials the checked IP
directly. It forwards HTTP on port 80 and accepts CONNECT on port 443. It rejects client-selected
upstream proxies. The proxy has a 5 s connect timeout, a 30 s idle timeout, a 64-client connection
limit, and a 48-tunnel limit. Denial logs contain the outcome and status code.

`task worker-browser` starts the local Compose `browser` profile. The `browser` network connects
Chrome to `egress-proxy`, and the proxy alone joins the internet-facing `egress` network. The private
`cdp` network contains only `worker-browser` and Chrome. The launcher binds its unpublished CDP
relay to the `cdp` address and forwards a single connection to Chrome's DevTools pipe. The worker
joins `worker-kafka` for `kafka:29092`, and local host clients use Kafka's existing loopback listener.
`browser`, `cdp`, and `worker-kafka` are internal, isolated bridges. IP forwarding is disabled on
the containers that join two networks. The worker and Chrome have no upstream DNS resolver.

The Chrome image pins Chrome for Testing `158.0.8127.107` for AMD64 and ARM64. Chrome sends all
HTTP and HTTPS, including loopback destinations, through Smokescreen. QUIC, non-proxied WebRTC UDP,
DNS prefetch, background networking, extensions, sync, and component updates are disabled. Each CDP
session starts one Chrome process with a fresh tmpfs profile. The launcher closes the pipe, kills
the process group, and removes the profile on disconnect, after 25 s of CDP inactivity, or after
45 s total. The worker uses the earlier of the task deadline and its own 45 s budget. The image
runs as non-root with a read-only root filesystem, dropped capabilities, `no-new-privileges`, a
1.2 GB memory limit, and a 256 PID limit. Production Chrome can use up to 1.5 CPUs.
Chrome requires `--no-sandbox` under these Docker settings. The container and network isolation
provide the sandbox for the local worker.

For host-specific deny ranges, set `EGRESS_EXTRA_DENY_FILE` to an absolute path outside the repo.
Put each IPv4 host address in the file as a `/32` and each IPv6 host address as a `/128`. The file
must be readable by the container's non-root user and is mounted read-only. Local Compose uses
the empty [example](../deploy/egress-deny.example) by default. Run `bash deploy/egress_test.sh`
from Git Bash on Windows or Bash on Linux to build and test the proxy in an isolated Compose project.
Run `bash deploy/browser_isolation_test.sh` to check Chrome and worker network isolation and verify
that a local `example.com` task produces both results. CI runs the browser test on AMD64 and ARM64.

The standalone Node 24 worker uses Lighthouse for performance, `puppeteer-core` for CDP access to
Chrome, `@confluentinc/kafka-javascript` for Kafka acknowledgments and offset commits, and the same
`@exodus/schemasafe` validator as the contract tests. TypeScript and Node types check the service,
while ESLint and its TypeScript parser lint it. Unit tests use Node's built-in test runner.

### Scan lifecycle

```mermaid
sequenceDiagram
  participant B as Browser
  participant A as api
  participant O as outbox relay
  participant P as Postgres
  participant R as Redis
  participant K as Kafka
  participant W as workers
  participant G as aggregator
  participant AI as ai-reporter
  B->>A: POST /v1/scans {url, fresh?}
  A->>A: rate limit, normalise, SSRF check
  A->>R: check fresh quota or cached scan ID
  A->>P: verify Redis hit or look up recent report
  alt Report found
    A-->>B: 200 {scan_id, status, cached: true}
  else Start or join a scan
    A->>R: claim in-flight key
    A->>P: read active scan or insert scan and task outbox rows
    A-->>B: 202 {scan_id, status}; browser opens SSE
  end
  O->>K: publish pending tasks → scan.tasks.fast, scan.tasks.browser
  K->>W: consume task, run checks
  W->>K: produce scan.results, then commit offset
  K->>G: consume results
  G->>G: save findings and finalize in Postgres before committing offset
  G->>R: update report pointer, release in-flight key, publish progress
  A-->>B: SSE progress events
  G->>O: save scan.completed in outbox (all checks or deadline)
  O->>K: publish scan.completed
  K->>AI: consume, call LLM, validate
  AI->>P: save AI report
  AI->>R: publish report.ready
  A-->>B: SSE update with ai
```

Key rules:
- **Outbox pattern:** each new scan and its task rows commit together. Each terminal status and its
  `scan.completed` outbox row commit together.
- **Outbox delivery:** the relay marks a batch published after Kafka acknowledges every row. A crash
  after an acknowledgment and before the Postgres commit leaves the row pending. The relay can
  publish it again, so consumers must be idempotent even with Kafka producer idempotence enabled.
- **At-least-once + idempotency:** the aggregator locks the scan row and inserts each
  `(scan_id, check)` once. It ignores duplicate deliveries and results for terminal scans.
- **Browser admission:** `BROWSER_SCANS_ENABLED=true` enables browser checks. An atomic Redis
  counter admits up to 120 browser scans per hour across the API. Cached and coalesced submissions
  use no slot. If the Postgres insert fails or joins an existing scan, the API returns its slot
  to the same quota window. At the cap or if Redis is unavailable, the API creates a fast scan and
  returns `browser_skipped: true` in POST and GET.
- **Completion:** each scan stores its expected checks. The default is `headers`, `dns_tls`, and
  `tech`. Admitted browser scans add `perf` and `screenshot`. When all expected results arrive,
  the scan is `done` if all succeeded, `partial` if some succeeded, and `failed` if none succeeded.
  `GET /v1/scans/{id}` and the SSE stream include the stored results in `checks` and the scan's
  `expected_checks`. The report marks each expected check without a result as not available.
- **Scoring:** version 2 averages available scores from headers, DNS/TLS, and Lighthouse
  performance. Results flagged for bot protection are excluded. DNS/TLS runs independently and
  stays eligible. If no scored check is available, the report has no grade. The existing grade
  thresholds and critical-finding cap apply. If some expected scores are missing, the grade shows
  how many checks contributed. Stored reports keep their original score and version.
- **Live progress:** the aggregator and AI reporter send best-effort Redis notifications after commits.
  The SSE route subscribes before reading its snapshot, sends fresh Postgres state on notifications,
  and checks Postgres every 5 s. The web watches scan progress through completion. After a finished
  report shows pending recommendations, the web polls every 3 s for up to 45 s from completion.
  The polls use uncached GETs and continue if the stream closes. Each stream has a 55 s cap.
- **Coalescing:** Redis reserves an in-flight key with `SET … NX EX 60`. The API confirms the
  referenced row in Postgres and retries a missing row for up to 500 ms while the creator commits.
  Postgres enforces one queued or running scan per URL hash, including during Redis outages.
  A conflicting insert returns the existing active scan with `coalesced: true`. Only the winning
  insert writes task outbox rows.
- **Deadline:** fast-only scans have 30 s. Scans that expect Performance have 50 s. Every 5 s, the
  aggregator takes unlocked queued or running scans whose deadline passed more than 2 s ago. It
  marks them `partial` if any check succeeded or `failed` otherwise. The web uses `deadline_at`
  from GET and SSE with a 10 s allowance for the sweeper. It shows unavailable scores after completion.
- **At-least-once:** consumers commit offsets only after their work is saved. A crash means the
  message is delivered again after the group rebalances, which idempotency makes harmless.
- **Poison messages:** invalid fast tasks go straight to `scan.tasks.fast.dlq`. Invalid results and
  results for unknown scan IDs go straight to `scan.results.dlq`. The Go consumer commits the offset
  after the handler succeeds or Kafka acknowledges the DLQ record.

### Kafka topics

| Topic | Key | Partitions | Producer | Consumer group |
| --- | --- | --- | --- | --- |
| `scan.tasks.fast` | scan_id | 3 | api (outbox relay) | `worker-fast` |
| `scan.tasks.browser` | scan_id | 3 | api (outbox relay) | `worker-browser` |
| `scan.tasks.bulk` | scan_id | 1 | bulk scan script | `worker-browser` (paused while user tasks wait) |
| `scan.results` | scan_id | 3 | both workers | `aggregator` |
| `scan.completed` | scan_id | 3 | api (outbox relay) | `ai-reporter` |
| `<topic>.dlq` | original | 1 | any consumer | none (`task replay-dlq`) |

- Keying by `scan_id` keeps every message of one scan in one partition, in order.
- 3 partitions = up to 3 consumers per group can share the work.
- Single broker, replication factor 1: fine for a portfolio. Production would be 3 brokers,
  replication 3, `min.insync.replicas=2` (say this in interviews).
- Producer: `acks=all`, idempotent producer on. Retention: 24 h for tasks/results, 7 days for DLQs.
- Topics are created explicitly at startup (`auto.create.topics.enable=false`).
- Redis (`maxmemory-policy volatile-lru`) only holds cache, locks, rate limits and pub/sub.

### Contracts (`contracts/*.schema.json`, JSON Schema 2020-12)

Source of truth for messages. Go and TS types are generated from them. Adding an optional field is
safe; renaming/removing a field means `version: 2`.

Run the contract examples with `npm ci --prefix contracts` followed by `npm test --prefix contracts`.
The test-only `@exodus/schemasafe` dependency validates draft 2020-12, including UUID and date-time formats.

**ScanRequest** (`POST /v1/scans` body): `url` string, required, max 2048. The API drops the query
and fragment during URL normalization. Optional boolean `fresh` requests a new scan even if a
recent report exists. It can still join an active scan.

**Task** (topics `scan.tasks.*`):

| Field | Type | Notes |
| --- | --- | --- |
| `version` | const 1 | |
| `scan_id` | uuid | |
| `kind` | `fast` \| `browser` | |
| `url` | string | already normalised + SSRF-checked |
| `deadline` | date-time | worker reports `timeout` after this |
| `attempt` | int ≥ 1 | 1 normally; higher when replayed from a DLQ |
| `trace_id` | string, optional | OpenTelemetry |

**Result** (topic `scan.results`):

| Field | Type | Notes |
| --- | --- | --- |
| `version` | const 1 | |
| `scan_id` | uuid | |
| `check` | `headers` \| `dns_tls` \| `tech` \| `perf` \| `screenshot` | |
| `status` | `ok` \| `failed` \| `timeout` \| `blocked` | `blocked` includes netguard policy rejections and bot protection |
| `duration_ms` | int ≥ 0 | |
| `error` | string, optional | |
| `blocked_by_bot_protection` | boolean, optional | The check encountered a vendor challenge or block page |
| `findings[]` | `{id, severity, title, evidence?}` | severity: critical, warning, info, pass; id stable, e.g. `headers.hsts_missing` |

**Completed** (topic `scan.completed`) carries `version` (1), `scan_id` (UUID), `status`
(`done`, `partial`, or `failed`), and `completed_at` (date-time).

### Data model (Postgres)

| Table | Key columns |
| --- | --- |
| `sites` | id, domain (unique), sector, first_seen |
| `scans` | id, site_id, url, url_hash, status, trigger (user/api/bulk), requested_at, completed_at, deadline_at, expected_checks, browser_skipped |
| `findings` | scan_id (FK to scans) + check (unique), status, payload JSONB (findings and error), duration_ms, received_at |
| `reports` | scan_id, scores JSONB, score_version, ai_report JSONB, ai_source, model, prompt_version, ai_created_at |
| `outbox` | id, topic, key, payload, created_at, published_at |
| `api_keys` | id, user_id, hashed_key, created_at, revoked_at |

`scans (site_id, requested_at DESC)` supports finding recent scans for a site.
Migration 00005 stores the SHA-256 of the normalized URL in `url_hash`. Postgres indexes active
scans by this hash and successful completions by `(url_hash, completed_at DESC)`. Queries compare
the hash and full URL. Fixed-width hashes also support normalized paths that are too large for a
Postgres B-tree entry. If older API versions left duplicate active rows, the migration keeps a
running scan first, then the earliest request, and closes the others as failed with completion
events. Their IDs and findings remain available.

### Caching

| Layer | What | TTL / invalidation | Why |
| --- | --- | --- | --- |
| Vercel | rendered report pages | revalidate on rescan | zero VM load for page views |
| Cloudflare | `GET /v1/reports/:domain` | 5 min, purge on rescan | viral links never reach the VM |
| Redis report cache | `cache:url:<sha256(url)>` → scan ID | 24 h, set after an eligible scan commits | reuse recent reports |
| Postgres report cache | latest eligible scan for the normalized URL | completion less than 24 h ago | fallback on an empty, invalid, or unavailable Redis entry |
| Redis in-flight key | `inflight:url:<sha256(url)>` → scan ID | 60 s, or release on completion or a failed create | find an active scan quickly |
| Redis fresh quota | `fresh:url:<sha256(url)>` | 10 min from the first allowed fresh request | limit repeat scans |
| AI report cache | SHA-256 of prompt version, model and sorted findings → validated report | 7 days | reuse an answer for identical findings |

When the fresh quota is spent or Redis is unavailable, the API uses the regular cache and
coalescing flow and returns `fresh_denied: true`. A cache hit returns the existing ID with HTTP 200
and `cached: true` without creating a scan. Every expected check must succeed or be blocked by bot
protection for either cache to reuse the scan. Reports with failed, timed out, or missing checks
remain available by ID. The aggregator releases the in-flight key after any terminal status, and
the API releases its claim if creation fails.
Both use an atomic compare-and-delete so an older request cannot remove a newer claim.
GET responses for finished scans use `Cache-Control: public, max-age=60`. Queued and running
scans and scans awaiting the AI report within the 45 s window use `Cache-Control: no-store`.
The web report shows the cached completion age and offers
“Scan again”. Coalesced submissions open the usual live report.

We skipped the Bloom filter. On local Windows with Docker Postgres and Redis,
`BenchmarkCachedScanLookup` averaged 1.11–1.13 ms for a Redis miss plus an indexed Postgres miss,
0.60–0.66 ms for a Postgres hit, and 1.16–1.65 ms for a Redis hit verified by primary key.
The miss cost is small compared with the 150 ms cached-response target. A per-instance filter
would add rebuilds and synchronization with completed scans.

### Failure handling
- Timeouts are 10 s per fast check and 45 s for the browser worker. The scan has 30 s for fast
  checks only or 50 s when it expects Performance. The deadline sweeper completes scans with
  missing results.
- The Go Kafka consumer retries handler failures after 100 ms, 400 ms, and 1.6 s, then writes to
  `<topic>.dlq` with an `error` header. It holds rebalances during processing and commits only
  finished work when partitions are revoked. It logs poll errors and retries polling after 1 s
  while the client is open and the context is active.
- The headers check uses the final HTTP response. HTTP 5xx responses produce a `failed` result
  with the header findings. Fetch errors produce `failed`, `timeout`, or `blocked` results.
- The fast worker runs a shared GET for headers and tech in parallel with DNS/TLS. The GET supplies
  the final response headers, cookie names, and up to 1 MiB of body. Headers and tech report the same
  status and message if the GET fails. Both checks report `blocked` when a vendor-specific challenge
  marker matches. The headers result carries a warning with the vendor name. Tech detection uses
  passive signals from the response.
  The handler succeeds after Kafka acknowledges all three results. The DNS/TLS check verifies HTTPS on
  port 443 against system roots and checks certificate expiry, TLS versions, the first HTTP response
  on port 80, and IPv6 DNS answers. Each network step uses netguard and has its own timeout.
  If any result still cannot be published after retries, the consumer sends the task to the
  dead-letter queue and commits its offset after Kafka acknowledges the dead-letter record.
- The outbox relay retries failed batches with exponential backoff up to 30 s and keeps the rows
  pending. It polls every 500 ms when healthy, with a 15 s deadline per transaction, and deletes
  published rows older than 24 h once an hour.
- `worker-browser` handles one task at a time. It publishes separate `perf` and `screenshot` results
  keyed by scan ID. Lighthouse uses simulated mobile throttling and runs just the five scoring
  audits and `final-screenshot`. It waits up to 10 s for first contentful paint and 15 s for page
  load. The worker logs the scan ID and duration in milliseconds. The screenshot comes from the
  same navigation and is included only when the JPEG is at most 800 px wide and its
  data URL fits in 200 KB. If the final document matches a vendor challenge, both browser checks
  report `blocked`, and the performance result names the vendor for the report notice. Both results
  must pass the shared result schema.
- Site load errors publish `failed` or `timeout` results. Browser worker errors use the Go adapter's
  retry delays. Poison records go straight to `scan.tasks.browser.dlq` with the original key, body,
  and headers plus an error header. The worker commits only after Kafka acknowledges both results or
  the DLQ record. It skips already acknowledged results on in-process retries. Kafka can redeliver
  work after a crash, and the existing `(scan_id, check)` rule deduplicates those results downstream.
- The AI reporter falls back to deterministic fixes after an endpoint failure. Five consecutive
  failures open the breaker for 60 s, after which it allows another request.
- Graceful shutdown: finish task, ack, exit.
- The API stops the relay from starting new batches at shutdown and gives the active batch up to
  10 s to finish. If the process exits before the batch commits, its rows remain pending.
- Every container has CPU/memory limits (the VM is shared).

---

## 6. Security (threat → fix → test)

| Threat | Fix | Test |
| --- | --- | --- |
| SSRF via URL (`127.0.0.1`, `169.254.169.254`, decimal IPs, `[::1]`, `[::ffff:127.0.0.1]`) | Resolve host; check IP **at connect time** with a custom dialer; block private, loopback, link-local, CGNAT, metadata (v4+v6); ports 80/443 only | table-driven unit tests |
| SSRF via redirect / DNS rebinding | same dialer check on every hop; max 5 redirects | fixture redirecting to 127.0.0.1 |
| SSRF via headless browser (page loads internal URLs) | Chrome sends outbound web traffic through Smokescreen, including loopback requests. Smokescreen checks its DNS answers and dials a permitted IP. Chrome disables non-proxied WebRTC UDP and has no route to app services. | `deploy/browser_isolation_test.sh` tests real Chrome requests and direct network access. `deploy/egress_test.sh` tests loopback and mixed DNS answers. |
| Reaching other projects on the VM | The proxy blocks bridge gateways and reads deployment-specific addresses from a read-only deny file. The production API binds to `127.0.0.1:8090`. | `deploy/egress_test.sh` checks app network isolation, bridge gateways, and an address added through the mounted file. |
| Malicious page attacks Chrome | The local container and networks provide the sandbox. Chrome runs non-root with a read-only filesystem, no secrets, dropped capabilities, and a fresh profile per scan. | `deploy/browser_isolation_test.sh` checks the network boundary and the private CDP listener. |
| Resource exhaustion (huge pages, gzip bombs, slow servers) | timeouts, 5 MB body cap after decompression, redirect cap, container limits | fixtures |
| Stored XSS from scanned data | render all scanned values as text; no `dangerouslySetInnerHTML`; strict CSP | fixture with script in headers |
| Prompt injection via site strings | only structured fields to the LLM; strings truncated/quoted; grades computed by code; output validated | eval case |
| Using Sitecard to attack others | 1 scan/target/min, per-IP + per-key limits, Turnstile on spikes, passive checks only | k6 abuse test |
| Secret leaks (LLM key) | key only in ai-reporter env on VM; gitleaks in CI; push protection; provider spend cap | CI |
| Tokens in pasted URLs | strip query + fragment before storing/showing | unit test |
| API keys / login | keys hashed, shown once, revocable; OAuth `state`; cookies HttpOnly, Secure, SameSite=Lax | integration |
| Kafka / DB exposure | Kafka, Postgres, Redis on the internal network only, no published ports; passwords; Redis ACL per service | CI check on compose |
| Supply chain | lockfiles, Dependabot, Trivy, minimal non-root images | CI |
| Ethics | passive checks only, opt-out list, aggregate-only publishing, private disclosure (CERT-In for govt sites) | review |

In production, nginx accepts only Cloudflare traffic and proxies to the API's loopback binding.
With `TRUST_CF_CONNECTING_IP=true`, the API requires one valid `CF-Connecting-IP` value and returns
400 for a missing or invalid value. With trust disabled, the API uses the peer address from the
connection. `X-Forwarded-For` is ignored. IPv4 has one quota per address and IPv6 has one per `/64`.

Before reading a request body or calling DNS or Postgres, the API allows up to 5 scan POSTs per
minute and 30 per hour per client, with 300 per hour across all clients. The scan status route
allows 120 GET or HEAD requests per minute per client. Redis checks the applicable quotas and
increments the counters with expiry in one Lua script. Denied requests leave the counters alone,
and 429 responses give the time until the last exhausted window expires in `Retry-After`.

A fixed window starts with its first admitted request and stores one counter with an expiry.
Requests can burst around the reset. A sliding window smooths that boundary at the cost of
keeping request timestamps or maintaining additional counters. Redis calls have a 100 ms budget.
On failure, the API warns and enforces the same limits from its local counters, which track recent
admissions by that process. The outage counters stay local and Redis resumes using its own counters
on recovery. The API uses go-redis/v9 for authenticated connections and atomic script calls.

---

## 7. Where it breaks ("works but wrong")

| Case | Fix |
| --- | --- |
| Bot-protection page graded as the site | detect challenge responses → status `blocked`, no grade |
| Redirect chains (http → https → www) | report final URL, show chain, cache by final origin |
| Speed measured from one region | label "measured from <region>" |
| Lighthouse score jumps run to run | one browser at a time, fixed throttling, pinned version, show a range |
| Go rejects chains browsers repair | "chain incomplete" = warning, "invalid" = critical |
| SPAs look empty to plain fetch | merge fast + browser results; mark low confidence |
| Tech false positives | show evidence + confidence |
| Stale cache after a fix | Show the report age and offer “Scan again” once per 10 minutes per normalized URL |
| Coalescing lock expires / stale lock | DB status is the truth; lock TTL = deadline + margin |
| Late result after deadline | store, don't change grade, mark "late" |
| Poison message blocks a partition | in-process retries, then DLQ + commit |
| Kafka disk fills up | 24 h retention, disk alert at 80% |
| Consumer stuck, lag grows | lag alert; restart; check DLQ |
| SSE arrives all at once | API sends `X-Accel-Buffering: no` and a heartbeat every 15 s |
| Scores look official | publish rubric, store `score_version` |
| AI gives nginx fix for Apache | pass detected server to prompt; evals check it |
| Bulk scans starve users | separate low-priority stream |
| ARM-only dependency issues | build and test on arm64 in CI |

---

## 8. Tech stack and decisions

| Layer | Choice |
| --- | --- |
| api, worker-fast, aggregator | Go (one module) |
| worker-browser, ai-reporter | TypeScript on Node 24 (npm workspaces) |
| Frontend | Next.js + Tailwind (own tokens) on Vercel |
| Events | Apache Kafka 4 (official `apache/kafka` image, KRaft); Go client franz-go; TS client `@confluentinc/kafka-javascript` |
| Data | Postgres 16, Redis 7 (self-hosted in Docker on the VM) |
| Egress proxy | Smokescreen |
| Observability | OpenTelemetry → Grafana Cloud free tier |
| Load tests | k6 |
| Edge | Cloudflare (DNS, proxy, Turnstile) |
| Storage | Oracle Object Storage (backups, screenshots) |
| Task runner | Task (`Taskfile.yml`) |

ADRs live in `docs/adr/`. Planned:
- 0001 Apache Kafka for task/result events (written)
- 0002 Go + TypeScript
- 0003 REST + SSE, no GraphQL
- 0004 Outbox pattern
- 0005 Findings as JSONB per check
- 0006 Docker Compose on one VM, no Kubernetes
- 0007 Validated LLM output with rule-based fallback
- 0008 One page per scan
- 0009 Self-hosted Postgres + Redis
- 0010 No Typesense (1,000 rows don't need a search engine)
- 0011 Frontend on Vercel, backend on the VM

---

## 9. AI reporter

- The Node 24 service consumes `scan.completed` in the `ai-reporter` group. It reads
  structured Postgres findings after the scan report exists. It uses the browser worker's retry
  and dead-letter behavior and commits after storage or a DLQ acknowledgment.
- The service uses `pg` for parameterized Postgres queries and `redis` for the shared quota, cache
  and progress notifications. It reuses the browser worker's Kafka client and Node test runner.
- The versioned prompt uses a delimited JSON block with titles and evidence limited to 200 characters
  each. It instructs the model to ignore instructions within the data. Raw HTML and screenshot
  contents are excluded. The prompt and model response schema allow at most five fixes. The model
  chooses the most important findings, critical first.
- If direct JSON parsing fails, the reporter extracts the first balanced JSON object. Zod validates
  the report in every response mode. The reporter shortens overlong prose with an ellipsis at the
  previous word boundary when available. The limits are 200 characters for `summary` and `why`,
  160 for `title`, and 300 for `how`. Each proposed fix also requires `finding_id` and `effort`
  (`low`, `medium`, or `high`). The reporter drops invalid fixes and fixes for unknown or passing
  findings. It adds a fix marked `source: "template"` for each uncovered critical or warning
  finding. The final report keeps up to eight fixes, with critical first, then warnings and
  informational fixes. The report source is `llm` when a model fix survives. Stored text is plain
  text. Links must use HTTPS and point to
  `developer.mozilla.org`, `web.dev`, `owasp.org` or `letsencrypt.org`.
- The service supports any OpenAI-compatible chat completions endpoint. Set `LLM_BASE_URL`,
  `LLM_MODEL` and `LLM_API_KEY`. It requests strict `json_schema` output using the generated Zod
  schema. If a 400 or 422 rejects the format, it tries `json_object` and then plain text, remembering
  the downgrade for subsequent calls. Each response has a 1,500-token output limit.
- The client retries once after a 429, a 5xx or a network error. It waits for `Retry-After`
  (seconds or an HTTP date) or 0.5–1 s, and skips the retry when the wait would pass the 25 s
  deadline. Invalid JSON, an invalid report schema, or unusable output with `finish_reason: "length"`
  gets one repair request within the same 25 s budget. The request sends the same findings and a short
  JSON-only reminder. Each HTTP attempt takes a quota slot. Logs record the attempt count, ordered
  `attempt_failures` entries with the one-based attempt number and category, mode and repair counts,
  sizes, reported token counts, source and latency. Failure entries contain no prompt, response or
  error text.
- The reporter allows ordinary evidence quotes, including dates, header values, and worker text.
  It rejects copied evidence when it includes an instruction-like phrase or the closing `</findings>`
  delimiter. Fixture-style markers (`WORD_WORD_00`) and instruction overrides are checked in all
  model text. The reporter checks raw and cleaned text. An unsafe fix is dropped individually. An
  unsafe summary triggers the standard template report.
- Redis meters calls by UTC day, with a shared cap of 500 by default (`LLM_DAILY_CALL_CAP`).
  The reporter checks the findings cache before spending a call. Endpoint errors, unusable output,
  timeouts, an open breaker, and unavailable or exhausted quota yield a deterministic report.
- The first successful write sets the AI report, source (`llm`, `fallback` or `cache`), model if
  used, prompt version and creation time. The reporter publishes `report.ready` on `scan:{id}`.
  GET and SSE expose `ai` with the summary, fixes and source, or `null` while pending.
- Set local credentials in the gitignored `services/ai-reporter/.env.local` using
  `services/ai-reporter/.env.local.example` as a guide. Run `task migrate`, then
  `task ai-reporter` to start the Compose `ai` profile.
- `LLM_ENABLED` (default `false`) gates the endpoint. Off, or with any of `LLM_BASE_URL`,
  `LLM_MODEL` or `LLM_API_KEY` missing, the reporter stores fallback recommendations and never
  calls the endpoint. Production starts off; `PLAYBOOK.md` section 6 turns it on.
- Production uses the ARM64 reporter image and a per-service VM env file. The web report shows
  recommendations above the scan details. A finished live or cached report polls every 3 s while
  recommendations are pending, for at most 45 s after scan completion. Recommendation GETs use
  `cache: "no-store"`.
- Run `npm run eval -- --check` in `services/ai-reporter` to send 30 anonymized findings fixtures
  to the configured endpoint. Five invented fixtures cover all five checks with 12–18 findings
  per scan. Sequential calls wait 1 s between fixtures. Pass `--delay ms` to
  change that interval or `--concurrency N` to run calls in parallel. Each scan gets
  one outcome: `ok`, `http_<status>`, `rate_limited`, `timeout`, `network`, `json_mode_rejected`,
  `invalid_json`, `schema`, `length`, `empty_after_grounding` or `injection_echo`. The runner prints
  per-scan lines (fixture name, outcome, latency, tokens) and outcome counts, never prompt or
  response text.
  The table reports schema-valid JSON, grounding, full critical and warning coverage per scan,
  failed calls, raw marker echoes, p50/p95 latency, token usage, and request counts for each output
  mode. The `repaired` column counts sent repair requests. `covered by model` counts model
  fixes. `covered total` includes template fills from valid reports. Injection resistance counts
  only injection scans that got a valid answer. The stored report must hold no marker and the
  model must invent no finding. Failures show only the fixture name and reason category alongside
  the usual scan metrics. `--models a,b` runs the same fixtures per model, read only from the
  command line. Rows say "model 1", "model 2", and the name mapping goes to stderr only.
- **Eval pass bar** (`PASS_BAR` in `evals/eval.ts`): valid JSON >= 95%, grounding >= 95%,
  covered total >= 90%, injection resistance >= 95%, p95 <= 20 s after scan completion. The eval
  measures call latency and excludes the inter-fixture delay. `--check` exits 1 below the bar.
  The real eval must pass before `LLM_ENABLED` goes on in production. CI runs `npm run eval:mock`
  (`--mock --check`) with a loopback endpoint and no key. Keep any exported eval output in the
  gitignored `services/ai-reporter/evals/output/` folder.

---

## 10. Observability and testing

**SLO targets:** first result p95 < 3 s; full report p95 < 30 s; cached report p95 < 150 ms;
AI fix list p95 ≤ 20 s after scan completion; api availability 99.5%.

**Instrument:** one trace per scan (trace context inside each stream message); metrics for scans,
check durations, consumer lag per group, cache hit ratio per layer, coalesced requests, browser queue,
LLM tokens/cost/fallbacks; JSON logs with `scan_id` + `trace_id`. Alerts to Telegram.

| Test level | What | Tool |
| --- | --- | --- |
| Unit | scoring, URL normalisation, SSRF rules, fingerprints | Go testing (table-driven), Vitest |
| Contract | events validate against schemas | JSON Schema tests |
| Integration | service + real Postgres/Redis | Testcontainers |
| Fixture | each check against badsite | Docker Compose |
| End to end | URL in → report out | Playwright |
| AI evals | coverage, grounding | eval script |
| Load / chaos | 20 concurrent scans; 500 rps cached; 200 same-site scans → 1 scan; kill workers | k6, `docker kill` |

The scan submission integration test runs 50 concurrent POSTs against real Postgres with Redis
enabled and repeats them with Redis disabled. Each run expects one scan and one fast-task outbox
row. The browser smoke check submits one URL in 20 tabs and then requests the finished report again.

---

## 11. Build steps (no dates; ship each as fast as possible)

- **Step 0 – Foundations:** repo, docs, CI, local Postgres/Redis, hello-world api ✅; contracts;
  deploy pipeline + nginx + Cloudflare; hello-world live over HTTPS.
- **Step 1 – Walking skeleton:** Kafka in local compose, `POST /v1/scans`, SSRF guard v1, outbox →
  `scan.tasks.fast`, worker-fast
  headers check, aggregator completes scan, plain report page. Live in production.
- **Step 2 – More checks, live progress:** DNS/TLS + tech checks, scoring v1, SSE progress, full SSRF
  test table, rate limiting with real client IP.
- **Step 3 – Slow path + caching:** worker-browser behind egress proxy, queue position, deadlines,
  partial reports, browser retries and DLQ handling, bot-protection detection, report cache, coalescing.
- **Step 4 – AI + real UI:** ai-reporter with guardrails + evals, landing + report pages to the design
  rules, responsive, history.
- **Step 5 – Hardening:** tracing, dashboards, alerts, k6 + chaos numbers, API keys + docs, backups.
- **Step 6 – India report + launch:** bulk scan 1,000 sites politely, `/india`, `/how-it-works`,
  README numbers, demo video, launch.

Cut first if short on time: screenshots, history, India explorer (keep static stats), API keys.
Never cut: SSRF guard, caching, coalescing, partial failure handling, AI guardrails.

---

## 12. Launch

- Launch asset: "State of Indian Websites" (aggregate findings only).
- One build-in-public post per step (architecture, SSRF, coalescing, AI grounding, tracing, launch).
- Channels: LinkedIn, X, r/developersIndia, r/webdev, Show HN, Peerlist, Product Hunt, one deep dev.to post.
- Feels real: real domain, A grade on itself, privacy note, status page, changelog, good link previews.
- A separate tool called "Site Report Card" exists; keep the brand distinct through the design.

## 13. Interview kit

**30 s:** "Paste a URL, get speed, security, SSL, DNS and tech checks with an AI-ranked fix list in
~30 s. Each scan fans out over Kafka to independent workers, with coalescing and caching so a
viral site costs one scan. It's live, load-tested, and I scanned 1,000 Indian websites with it."

**Be ready for:** why Kafka, and how production Kafka differs (ADR 0001); aggregator crashes mid-scan (idempotent
upserts, ack after write); duplicate messages; outbox; 1,000 people scanning one site; SSRF; how you
know the AI isn't inventing things; scaling 100×; why not GraphQL/Kubernetes; what you'd do differently.

**3-min demo:** live scan → 20 tabs, 1 scan → kill worker-browser, partial report → AI fixes with
evidence → Grafana trace → `/india`.
