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

Next:

1. Verify Step 1b in GitHub CI with the new Postgres 16 service, then implement the task 2 relay
   that publishes pending outbox rows to `scan.tasks.fast`.
2. Implement the `worker-fast` headers check and have the aggregator complete the scan.
3. Build a plain report page and ship the end-to-end scan flow to production.

Open problems: GitHub CI for Step 1b is pending a push by the repo owner.

Last session (2026-12-07): `task test` passed with the separate `sitecard_test` database, and
`task lint` passed. A local POST returned 202 and added one scan and one unpublished outbox row.
GET returned 200 for that scan. The API also passed the no-database and five-second timeout checks.
