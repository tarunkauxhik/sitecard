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

Next:

1. Verify the Go job with Postgres 16 and Kafka in GitHub CI after the repo owner pushes the changes.
2. Implement the aggregator to consume `scan.results`, upsert the headers findings, and complete the scan.
3. Build a plain report page and ship the end-to-end scan flow to production.

Open problems: the hosted CI run with Postgres and Kafka is pending a push by the repo owner.

Last session (2026-12-07): `task test` passed with the separate `sitecard_test` database and local
Kafka broker. `task lint` passed. A local scan of `github.com` returned HTTP 202 and produced a
matching `headers` result with status `ok` and seven findings in `task kafka:tail TOPIC=scan.results`.
