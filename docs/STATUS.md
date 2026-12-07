# Status

Step: 0, foundations (see docs/PLAN.md section 11)

Now: contract tests wired into `task test` and GitHub Actions

Done:
- Repo, starter files, CI green on GitHub (arm64)
- Local Postgres + Redis healthy (`task up`)
- Hello-world api: GET /healthz with test, runs with `task api`
- Laptop and VM checked; 2 GB swap added on VM; api port on VM will be 127.0.0.1:8090
- docs/CONTEXT.md, docs/PLAN.md, docs/PLAYBOOK.md, AGENTS.md in the repo
- Decision: Apache Kafka for task/result events (ADR 0001)
- Local Kafka merged (#2). `task up` waits for Kafka on `127.0.0.1:9092` and all five topics and their DLQs.
- Three JSON Schema 2020-12 contracts and passing example tests merged (#3).
- Domain is `viratkohli.tech`. The API will use `api.viratkohli.tech`.

Next:
1. Configure DNS for `viratkohli.tech` and prepare the Step 0 deploy for `api.viratkohli.tech`. Add the API Dockerfile, `deploy/compose.prod.yaml`, `deploy.sh`, and the CI deploy job. Follow `PLAYBOOK.md` section 6 for nginx and Cloudflare.
2. Verify the API at `https://api.viratkohli.tech/healthz`.

Open problems: none

Last session: 2026-12-07, `task test` passed with the Go and contract suites, and `task lint` passed.
The GitHub `contracts` result is pending the pull request run.
