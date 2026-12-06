# Status

Step: 0, foundations (see docs/PLAN.md section 11)

Now: merge docs (branch docs/plan), then Kafka in local compose

Done:
- Repo, starter files, CI green on GitHub (arm64)
- Local Postgres + Redis healthy (`task up`)
- Hello-world api: GET /healthz with test, runs with `task api`
- Laptop and VM checked; 2 GB swap added on VM; api port on VM will be 127.0.0.1:8090
- docs/CONTEXT.md, docs/PLAN.md, docs/PLAYBOOK.md, AGENTS.md in the repo
- Decision: Apache Kafka for task/result events (ADR 0001)

Next:
1. Add Kafka to compose.yaml: official apache/kafka image, single node KRaft, heap 512 MB, listener on 127.0.0.1:9092, health check, topics from PLAN.md section 5 created at startup; `task up` waits for it
2. contracts/: scan-request, task, result JSON Schemas exactly as in docs/PLAN.md section 5, plus a test that validates example messages against them
3. Buy domain, then Step 0 deploy: Dockerfile for api, deploy/compose.prod.yaml, deploy.sh, CI deploy job, nginx + Cloudflare (see PLAYBOOK section 6)
4. Hello-world api live at https://api.<domain>/healthz

Open problems: none

Last session: 2026-12-06, set up by hand with Claude chat
