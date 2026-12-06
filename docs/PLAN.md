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
- Show real system design: fan-out/fan-in over a message bus, independently scaled workers,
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

One scan fans out through Redis Streams to two kinds of workers and fans back in to an aggregator.
Five small services, each with a reason to exist, plus Postgres and Redis.

```mermaid
flowchart LR
  U[Browser] -->|REST + SSE| API[api]
  API --> PG[(Postgres)]
  API <--> R[(Redis)]
  API -->|tasks:fast| WF[worker-fast]
  API -->|tasks:browser| WB[worker-browser]
  WB --> P[egress proxy] --> NET((Internet))
  WF -->|results| AG[aggregator]
  WB -->|results| AG
  AG --> PG
  AG -->|completed| AI[ai-reporter] --> LLM[LLM API]
```

| Service | Lang | Job | Why separate |
| --- | --- | --- | --- |
| `api` | Go | REST, URL validation, SSRF guard, rate limits, cache, coalescing, creates scan + tasks, SSE | Only public entry; stateless |
| `worker-fast` | Go | Headers, DNS/TLS, tech-stack checks (3 modules) | Fast and cheap; scale together |
| `worker-browser` | TS | Lighthouse + screenshots in headless Chromium, via egress proxy | Slow, ~1 GB per browser, own queue |
| `aggregator` | Go | Collects results, writes findings, scores, decides completion | One owner of scan state |
| `ai-reporter` | TS | Findings → validated fix list | Slow external call, own budget/fallback |

Infra: Postgres 16, Redis 7 (cache, rate limits, streams, pub/sub), Smokescreen egress proxy,
Grafana Cloud (OpenTelemetry). The bus is behind a Go interface (`Publish`, `Consume`), so Kafka
can replace Redis Streams later by writing one adapter.

### Scan lifecycle

```mermaid
sequenceDiagram
  participant B as Browser
  participant A as api
  participant R as Redis
  participant W as workers
  participant G as aggregator
  participant AI as ai-reporter
  B->>A: POST /v1/scans {url}
  A->>A: normalise, SSRF check, rate limit
  A->>R: cached? running? (coalescing)
  A->>A: scan + outbox row in one DB transaction
  A->>R: outbox relay → tasks:fast, tasks:browser
  A-->>B: 202 {scan_id}; browser opens SSE
  W->>R: XREADGROUP task, run checks
  W->>R: XADD results, then XACK
  G->>R: read results, upsert, publish progress
  A-->>B: SSE progress events
  G->>R: XADD completed (all checks or deadline)
  AI->>R: read completed, call LLM, validate
  A-->>B: SSE report.ready
```

Key rules:
- **Outbox pattern:** the scan row and its tasks are never saved separately.
- **At-least-once + idempotency:** results are upserted on `(scan_id, check)`, so redelivery is harmless.
- **Coalescing:** `SET inflight:{domain} {scan_id} NX EX 60`; a second caller joins the running scan.
- **Deadline:** 30 s per scan; missing checks become "not available", never a blank page.
- **Redelivery:** tasks not acked in 60 s are reclaimed (`XAUTOCLAIM`); after 3 attempts → `dlq`.

### Streams

| Stream | Producer | Consumer group | Notes |
| --- | --- | --- | --- |
| `tasks:fast` | api (outbox relay) | worker-fast | headers + dns_tls + tech |
| `tasks:browser` | api (outbox relay) | worker-browser | concurrency 1 on the VM |
| `tasks:bulk` | bulk scan script | worker-browser | only when `tasks:browser` is empty |
| `results` | workers | aggregator | |
| `completed` | aggregator | ai-reporter | |
| `dlq` | any consumer | `task replay-dlq` | after 3 failed attempts |

All streams capped with `MAXLEN ~`. Redis `maxmemory-policy volatile-lru` so only keys with a TTL
(cache) can be evicted, never stream keys.

### Contracts (`contracts/*.schema.json`, JSON Schema 2020-12)

Source of truth for messages. Go and TS types are generated from them. Adding an optional field is
safe; renaming/removing a field means `version: 2`.

**ScanRequest** (`POST /v1/scans` body): `url` string, required, max 2048. Query and fragment dropped.

**Task** (`tasks:*`):

| Field | Type | Notes |
| --- | --- | --- |
| `version` | const 1 | |
| `scan_id` | uuid | |
| `kind` | `fast` \| `browser` | |
| `url` | string | already normalised + SSRF-checked |
| `deadline` | date-time | worker reports `timeout` after this |
| `attempt` | int ≥ 1 | increments on redelivery |
| `trace_id` | string, optional | OpenTelemetry |

**Result** (`results`):

| Field | Type | Notes |
| --- | --- | --- |
| `version` | const 1 | |
| `scan_id` | uuid | |
| `check` | `headers` \| `dns_tls` \| `tech` \| `perf` \| `screenshot` | |
| `status` | `ok` \| `failed` \| `timeout` \| `blocked` | `blocked` = bot-protection page |
| `duration_ms` | int ≥ 0 | |
| `error` | string, optional | |
| `findings[]` | `{id, severity, title, evidence?}` | severity: critical, warning, info, pass; id stable, e.g. `headers.hsts_missing` |

### Data model (Postgres)

| Table | Key columns |
| --- | --- |
| `sites` | id, domain (unique), sector, first_seen |
| `scans` | id, site_id, status, trigger (user/api/bulk), requested_at, completed_at, deadline_at |
| `findings` | scan_id + check (unique), status, payload JSONB, duration_ms |
| `reports` | scan_id, scores JSONB, ai_report JSONB, model, prompt_version, findings_hash, score_version |
| `outbox` | id, topic, key, payload, published_at |
| `api_keys` | id, user_id, hashed_key, created_at, revoked_at |

### Caching

| Layer | What | TTL / invalidation | Why |
| --- | --- | --- | --- |
| Vercel | rendered report pages | revalidate on rescan | zero VM load for page views |
| Cloudflare | `GET /v1/reports/:domain` | 5 min, purge on rescan | viral links never reach the VM |
| Redis report cache | latest report per domain | 24 h, overwrite on completion | repeat scans cost nothing |
| Redis in-flight key | running scan per domain | 60 s or delete on completion | coalescing |
| In-memory Bloom filter (api) | "scanned in last 24 h?" | rebuilt daily | skip lookups for unseen domains |
| AI report cache | fix list by findings hash | until prompt version changes | same findings → no new LLM call |

### Failure handling
- Timeouts: 10 s per fast check, 25 s Lighthouse, 30 s per scan → partial report.
- Retries: backoff + jitter, max 3, then `dlq`.
- Backpressure: worker-browser takes a task only when its browser is free; queue length → "position in line".
- Circuit breaker on LLM: rule-based fixes for 5 min after repeated failures.
- Graceful shutdown: finish task, ack, exit.
- Every container has CPU/memory limits (the VM is shared).

---

## 6. Security (threat → fix → test)

| Threat | Fix | Test |
| --- | --- | --- |
| SSRF via URL (`127.0.0.1`, `169.254.169.254`, decimal IPs, `[::1]`, `[::ffff:127.0.0.1]`) | Resolve host; check IP **at connect time** with a custom dialer; block private, loopback, link-local, CGNAT, metadata (v4+v6); ports 80/443 only | table-driven unit tests |
| SSRF via redirect / DNS rebinding | same dialer check on every hop; max 5 redirects | fixture redirecting to 127.0.0.1 |
| SSRF via headless browser (page loads internal URLs) | Chromium only reaches the internet through the egress proxy; worker-browser is on an `internal: true` network; WebRTC off | badsite page requesting internal URLs |
| Reaching other projects on the VM | only api publishes a port (127.0.0.1:8090); block the VM's own public IP | port scan from browser container |
| Malicious page attacks Chromium | sandbox on, non-root, read-only fs, no secrets in container, fresh context per scan, weekly rebuild | image scan |
| Resource exhaustion (huge pages, gzip bombs, slow servers) | timeouts, 5 MB body cap after decompression, redirect cap, container limits | fixtures |
| Stored XSS from scanned data | render all scanned values as text; no `dangerouslySetInnerHTML`; strict CSP | fixture with script in headers |
| Prompt injection via site strings | only structured fields to the LLM; strings truncated/quoted; grades computed by code; output validated | eval case |
| Using Sitecard to attack others | 1 scan/target/min, per-IP + per-key limits, Turnstile on spikes, passive checks only | k6 abuse test |
| Secret leaks (LLM key) | key only in ai-reporter env on VM; gitleaks in CI; push protection; provider spend cap | CI |
| Tokens in pasted URLs | strip query + fragment before storing/showing | unit test |
| API keys / login | keys hashed, shown once, revocable; OAuth `state`; cookies HttpOnly, Secure, SameSite=Lax | integration |
| DB exposure | internal network, passwords, Redis ACL per service, no published ports | CI check on compose |
| Supply chain | lockfiles, Dependabot, Trivy, minimal non-root images | CI |
| Ethics | passive checks only, opt-out list, aggregate-only publishing, private disclosure (CERT-In for govt sites) | review |

Client IP comes only from `CF-Connecting-IP`, and nginx accepts the API only from Cloudflare IPs,
otherwise rate limits can be bypassed with a fake header.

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
| Stale cache after a fix | "scanned 3 h ago" + Rescan (1/min/domain) |
| Coalescing lock expires / stale lock | DB status is the truth; lock TTL = deadline + margin |
| Late result after deadline | store, don't change grade, mark "late" |
| Redis evicts tasks | `volatile-lru`, `MAXLEN`, memory alert |
| SSE arrives all at once | nginx `proxy_buffering off`, `X-Accel-Buffering: no`, heartbeat 15 s |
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
| Data | Postgres 16, Redis 7 (self-hosted in Docker on the VM) |
| Egress proxy | Smokescreen |
| Observability | OpenTelemetry → Grafana Cloud free tier |
| Load tests | k6 |
| Edge | Cloudflare (DNS, proxy, Turnstile) |
| Storage | Oracle Object Storage (backups, screenshots) |
| Task runner | Task (`Taskfile.yml`) |

ADRs live in `docs/adr/`. Planned:
- 0001 Redis Streams instead of Kafka for v1 (written)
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

- **Input:** structured findings only (`{id, severity, value, evidence summary}`), plus detected server/platform.
- **Output (validated with Zod):** `summary` (≤ 2 sentences), `fixes[]` (`finding_ids`, `title`,
  `why_it_matters`, `impact`, `effort`, `how_to_fix[]`, `snippet {platform, code}`), `not_checked[]`.
- **Guardrails:** schema validation (1 retry → rule-based fallback); every `finding_id` must exist;
  numbers in text must exist in input; every critical finding must be covered; max 6 fixes; 15 s timeout;
  circuit breaker; cache by findings hash; daily token budget; store model + prompt version.
- **Evals:** badsite fixtures with labelled expected findings. Metrics: critical coverage (100%),
  invented claims (0), schema pass rate, cost per report. Run in CI when prompt/model changes.

---

## 10. Observability and testing

**SLO targets:** first result p95 < 3 s; full report p95 < 30 s; cached report p95 < 150 ms;
AI fix list p95 < 15 s after completion; api availability 99.5%.

**Instrument:** one trace per scan (trace context inside each stream message); metrics for scans,
check durations, pending tasks per group, cache hit ratio per layer, coalesced requests, browser queue,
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

---

## 11. Build steps (no dates; ship each as fast as possible)

- **Step 0 – Foundations:** repo, docs, CI, local Postgres/Redis, hello-world api ✅; contracts;
  deploy pipeline + nginx + Cloudflare; hello-world live over HTTPS.
- **Step 1 – Walking skeleton:** `POST /v1/scans`, SSRF guard v1, outbox → `tasks:fast`, worker-fast
  headers check, aggregator completes scan, plain report page. Live in production.
- **Step 2 – More checks, live progress:** DNS/TLS + tech checks, scoring v1, SSE progress, full SSRF
  test table, rate limiting with real client IP.
- **Step 3 – Slow path + caching:** worker-browser behind egress proxy, queue position, deadlines,
  partial reports, retries, dlq, bot-protection detection, report cache, coalescing, Bloom filter.
- **Step 4 – AI + real UI:** ai-reporter with guardrails + evals, landing + report pages to the design
  rules, responsive, history.
- **Step 5 – Hardening:** tracing, dashboards, alerts, k6 + chaos numbers, API keys + docs, backups.
- **Step 6 – India report + launch:** bulk scan 1,000 sites politely, `/india`, `/how-it-works`,
  README numbers, demo video, launch.
- **Step 7 (optional) – Kafka adapter:** implement the bus interface on Kafka (Redpanda) and switch
  by config, without touching business logic.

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
~30 s. Each scan fans out over Redis Streams to independent workers, with coalescing and caching so a
viral site costs one scan. It's live, load-tested, and I scanned 1,000 Indian websites with it."

**Be ready for:** why Redis Streams not Kafka (ADR 0001); aggregator crashes mid-scan (idempotent
upserts, ack after write); duplicate messages; outbox; 1,000 people scanning one site; SSRF; how you
know the AI isn't inventing things; scaling 100×; why not GraphQL/Kubernetes; what you'd do differently.

**3-min demo:** live scan → 20 tabs, 1 scan → kill worker-browser, partial report → AI fixes with
evidence → Grafana trace → `/india`.
