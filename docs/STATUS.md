# Status

Step 0 (foundations) is complete. Step 1 (walking skeleton) is in progress. See `PLAN.md` section 11.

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

- Step 1 task 5 (production pipeline) is implemented on `feat/prod-pipeline`, not merged yet.
  CI builds three ARM64 images in a matrix (`sitecard-api` with `/migrate`, `sitecard-worker-fast`,
  `sitecard-aggregator`). worker-fast and aggregator expose no port; their healthcheck runs the
  binary with `healthcheck`, which checks a heartbeat file in `/tmp`. `deploy/compose.prod.yaml`
  runs all five containers read-only. Kafka needs tmpfs for its generated config and an `exec` tmpfs
  `/tmp`, because the broker loads snappy's native library from there. `deploy.sh` checks the
  service set and the three image SHAs, starts Postgres and Kafka, migrates with
  `compose run --rm`, starts the apps, and checks `/healthz`. Secrets come from
  `/opt/sitecard/env/*.env` (see `deploy/env.example` and `PLAYBOOK.md` section 6).

Next:

1. Before merging `feat/prod-pipeline`: create the VM env files and copy the new `deploy.sh` to the
   VM (PLAYBOOK section 6). Then merge, make the two new GHCR packages public, and re-run the
   deploy job.
2. Step 1: build a plain report page.

Open problems:

- All services share one Postgres user (`sitecard`, the database owner). Give api, aggregator and
  migrate their own roles with the least rights they need, together with Redis ACLs.
- The worker heartbeat proves the process is alive, not that Kafka polling makes progress.
- Kafka and Postgres images are pinned by tag, not digest.

Last session (2026-12-07): built `deploy/compose.prod.yaml` locally with dummy env files and the
three images, as a separate Compose project. Postgres and Kafka became healthy read-only, migrate
ran as a one-off, and `github.com` finished `done` through api → Kafka → worker-fast → aggregator.
`http://127.0.0.1` was refused with `blocked_host`. `deploy_test.sh`, shellcheck and actionlint pass.
