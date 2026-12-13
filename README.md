# Sitecard

Enter a public website address and get one report on its security headers, SSL and DNS, tech stack
and performance, with a ranked list of fixes.

**Live:** https://viratkohli.tech | **[How it works](https://viratkohli.tech/how-it-works)**

## Screenshots

Placeholders for now.

| Scan report | One scan as a trace | Production dashboard |
| --- | --- | --- |
| ![Scan report (placeholder)](docs/images/report.png) | ![Trace of one scan (placeholder)](docs/images/trace.png) | ![Grafana dashboard (placeholder)](docs/images/dashboard.png) |

## Architecture

```mermaid
flowchart TB
  B[Browser] -->|POST /v1/scans| API[api]
  API -->|scan and tasks in one transaction| OB[(Outbox in Postgres)]
  OB -->|relay| KT{{Kafka: tasks}}
  KT --> WF[worker-fast]
  KT --> WB[worker-browser]
  WF -->|SSRF guard| SITE((Scanned site))
  WB --> CH[Chrome] --> EP[egress proxy] --> SITE
  WF --> KR{{Kafka: results}}
  WB --> KR
  KR --> AG[aggregator]
  AG -->|scan and findings| DB[(Postgres and Redis)]
  AG -->|completion, through the outbox| KC{{Kafka: scan.completed}}
  KC --> AI[ai-reporter]
  AI <--> LLM[OpenAI-compatible endpoint]
  AI -->|fix list| DB
  DB -->|api streams updates over SSE| B2[Browser]
  SVC[All five services] -.->|traces and metrics| OT[OpenTelemetry collector]
```

| Service | Language | Job |
| --- | --- | --- |
| `api` | Go | Validates URLs, applies rate limits and caching, creates scans, streams progress |
| `worker-fast` | Go | Checks security headers, SSL and DNS, and the tech stack |
| `worker-browser` | TypeScript | Runs Lighthouse in an isolated Chrome and takes a screenshot |
| `aggregator` | Go | Stores each result once, scores the scan and closes it on time |
| `ai-reporter` | TypeScript | Turns findings into a ranked fix list |

All five are live in production, including browser checks and AI reports.
[PLAN.md](docs/PLAN.md#5-architecture) has the full scan sequence, Kafka topics and data model.

## Engineering highlights

- **Event pipeline:** a [transactional outbox](internal/outbox/relay.go), idempotent consumers and [dead-letter topics](docs/PLAN.md#kafka-topics).
- **Untrusted URLs:** an [SSRF guard](internal/netguard/netguard.go) checks every address at connect time, and Chrome has no route out except an [egress proxy](docs/SECURITY.md).
- **Repeat traffic:** [Redis rate limits](internal/ratelimit/limiter.go), a 24-hour report cache, and [coalescing](docs/PLAN.md#caching) that joins duplicate requests to the scan already running.
- **Grounded AI reports:** fixes that match no finding are dropped, templates cover failures, and an [eval](services/ai-reporter/evals/eval.ts) has a [pass bar](docs/PLAN.md#9-ai-reporter) that CI checks against a mock endpoint.
- **Observability:** OpenTelemetry follows a scan from the API request to the AI report in one trace, with [three SLOs](docs/SLO.md) and a [dashboard as code](deploy/grafana/sitecard-dashboard.json).
- **Backups:** nightly encrypted offsite backups with a weekly automated restore test ([setup](docs/PLAYBOOK.md#backups), [scripts](deploy/backup)).
- **CI and deploys:** one [`ci-ok`](.github/workflows/ci.yml) job sums up every check, merges to `main` deploy, and [`deploy.sh`](deploy/deploy.sh) rolls back if the new release is unhealthy.
- **Load test (partial run):** 1,800 scans/min on an instant target and about 120/min on a 500 ms target ([results](docs/LOADTEST.md)).

### Reading the load test numbers

They come from one laptop with production's container CPU and memory limits, not from production.

| Target | Highest rate that kept up | Held for | What slowed first |
| --- | --- | --- | --- |
| Responds instantly | 1,800 scans/min | 120 s, with the 5-minute confirmation cut short | Between the outbox relay and Kafka |
| Responds in 500 ms | 120 scans/min | 15 s smoke run | `worker-fast`, which handles one task at a time |

Both rows cover the fast checks only. The 500 ms row is closer to real sites. Production caps
submissions at 300 scans per hour. The load test also found a race that can start a second scan of
the same URL, which is [still open](docs/LOADTEST.md#known-race).

## Tech stack

Go, TypeScript on Node 24, Next.js, Tailwind CSS, Apache Kafka 4, Postgres 16, Redis 7, Lighthouse,
Smokescreen, OpenTelemetry, Grafana, k6, Docker Compose and GitHub Actions. The frontend runs on
Vercel, and the backend runs on one ARM64 VM behind Cloudflare.

## Run locally

You need Docker, Go 1.27, Node 24, [Task](https://taskfile.dev) and
[air](https://github.com/air-verse/air). Set these in your shell (Bash shown, and the
[playbook](docs/PLAYBOOK.md#5-local-development-windows-11) covers PowerShell):

```bash
export DATABASE_URL='postgres://sitecard:sitecard_dev@127.0.0.1:5432/sitecard?sslmode=disable'
export KAFKA_BROKERS=127.0.0.1:9092
export REDIS_URL=redis://127.0.0.1:6379/0
export ALLOWED_ORIGINS=http://localhost:3000
```

Then:

```bash
task up
task migrate
task --parallel api worker-fast aggregator web
```

Open http://localhost:3000 and scan a site. This runs the fast checks. Browser checks and AI reports
are [separate Compose profiles](compose.yaml). `task test` and `task lint` run the tests and static
checks.

## Docs

- [Context](docs/CONTEXT.md): environments and decision history
- [Plan](docs/PLAN.md): architecture, contracts and design decisions
- [Playbook](docs/PLAYBOOK.md): local setup, deploys and incidents
- [Security](docs/SECURITY.md): each threat, its defence and its test
- [SLOs](docs/SLO.md): targets and what they miss
- [Load test](docs/LOADTEST.md): every step, the limits and the method
- [Design](docs/DESIGN.md): interface and copy rules
- [ADR 0001](docs/adr/0001-kafka.md): why Kafka
- [Status](docs/STATUS.md): what is done and what is next

[License](LICENSE)
