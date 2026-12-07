# Status

Step: 0, foundations (see docs/PLAN.md section 11)

Now: Step 0 API deployment prepared on `feat/deploy-step0`

Done:
- Repo, starter files, CI green on GitHub (arm64)
- Local Postgres + Redis healthy (`task up`)
- Hello-world api: GET /healthz with test, runs with `task api`
- Laptop and VM checked; 2 GB swap added on VM; api port on VM will be 127.0.0.1:8090
- docs/CONTEXT.md, docs/PLAN.md, docs/PLAYBOOK.md, AGENTS.md in the repo
- Decision: Apache Kafka for task/result events (ADR 0001)
- Local Kafka merged (#2). `task up` waits for Kafka on `127.0.0.1:9092` and all five topics and their DLQs.
- Three JSON Schema 2020-12 contracts and passing example tests merged (#3).
- Contract tests run via `task test` and GitHub Actions.
- Domain is `viratkohli.tech`. The API will use `api.viratkohli.tech`.
- Step 0 includes the API image, production Compose file, rollback script, and main-branch CI deploy jobs.

Next:
1. Review the deploy changes. Follow `PLAYBOOK.md` section 6 to install `deploy.sh` by hand, configure
   CI secrets and GHCR pull access, and set up Cloudflare DNS and nginx for `api.viratkohli.tech`.
2. Verify the API at `https://api.viratkohli.tech/healthz`.

Open problems: none

Last session: 2026-12-07, verified the Docker build and local `/healthz` response. The deploy script
tests, `task test`, `task lint`, and `actionlint` passed. The first production deploy is pending the
VM setup and a green CI run on `main`.
