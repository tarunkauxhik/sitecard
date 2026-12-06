# Status

Step: 0, foundations (see docs/PLAN.md section 11)

Now: local Kafka and message contracts verified on their feature branches

Done:
- Repo, starter files, CI green on GitHub (arm64)
- Local Postgres + Redis healthy (`task up`)
- Hello-world api: GET /healthz with test, runs with `task api`
- Laptop and VM checked; 2 GB swap added on VM; api port on VM will be 127.0.0.1:8090
- docs/CONTEXT.md, docs/PLAN.md, docs/PLAYBOOK.md, AGENTS.md in the repo
- Decision: Apache Kafka for task/result events (ADR 0001)
- Local Kafka healthy on `127.0.0.1:9092`; `task up` waits for all five topics and their DLQs
- Three JSON Schema 2020-12 contracts and passing example tests on `feat/contracts`

Next:
1. Review and merge the local Kafka and contracts changes
2. Buy domain, then Step 0 deploy: Dockerfile for api, deploy/compose.prod.yaml, deploy.sh, CI deploy job, nginx + Cloudflare (see PLAYBOOK section 6)
3. Hello-world api live at https://api.<domain>/healthz

Open problems: none

Last session: 2026-12-06, verified Kafka host access, topic settings and repeated `task up`; all three contract tests passed after a clean npm install. Both `task test` and `task lint` passed.
