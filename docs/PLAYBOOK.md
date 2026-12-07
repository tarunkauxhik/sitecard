# Sitecard: playbook

How we build, ship and run Sitecard. `PLAN.md` says what we build; `STATUS.md` says where we are.

---

## 1. Who does what

| Who | Does |
| --- | --- |
| AI coding tools (Claude Code, Codex, Cursor, Kilo Code) | Write code and tests, one task at a time, following `AGENTS.md` |
| You | Pick the task, approve the plan, run and check it, review the diff, commit, push, merge, do all VM / DNS / secrets work |
| Claude (chat) | Planning, decisions, reviewing tricky parts, infra and debugging help when the tools get stuck |

Rules that never change:
1. The repo is the memory. Rules in `AGENTS.md`, progress in `docs/STATUS.md`, decisions in `docs/adr/`.
2. One task = one branch = one pull request.
3. A task is done when `task test` and `task lint` pass, CI is green, and you checked it yourself.
4. If you can't explain a diff, don't merge it yet.
5. Production broken? Roll back first, debug second.

---

## 2. Same setup in every AI tool

All four tools read the same rules file, so switching never changes behaviour.

| Tool | Reads | Notes |
| --- | --- | --- |
| Codex (app / VS Code) | `AGENTS.md` | native |
| Cursor | `AGENTS.md` | native (also reads `CLAUDE.md`) |
| Kilo Code | `AGENTS.md` | native |
| Claude Code (app / VS Code) | `CLAUDE.md` → `@AGENTS.md` | the one-line `CLAUDE.md` imports `AGENTS.md` |

Do not add tool-specific rule files (`.cursor/rules`, `.kilo/rules`, ...). One file, one truth.

**codebase-memory MCP:** enable it once in each tool's own MCP settings (it is a per-tool, per-machine
setting, so it is not committed to the repo). The first time in a tool, say "Index this project".
After that the graph refreshes itself on file changes. `AGENTS.md` tells every tool to use it before
reading files one by one.

---

## 3. Sessions and switching tools

**Start of a session** (paste, fill the task):

```
Read AGENTS.md, docs/STATUS.md and the relevant section of docs/PLAN.md.
Task: <one task from "Next" in STATUS.md>
Done when: <test or behaviour>
Stay inside: <folder>
First give me your plan in at most 6 bullets and wait.
```

Read the plan. Ask "why" about anything unclear before you say OK.

**End of a session / tokens running out:**

```
Stop here. Update docs/STATUS.md: done, half-done, exact next step,
failing tests and why.
```

**Switching tools:** Tarun commits unfinished work as `wip: <task>` before opening the other tool in the
same folder and pasting the same start prompt. Run one tool at a time.
Squash the `wip:` commits when merging.

**Keep AI code clean:** tests first for logic; after it works ask "explain this diff as if to an
interviewer and list what could break"; if answers drift, start a fresh session.

---

## 4. The daily loop

Use the main checkout for every task. Start one branch per task directly from up-to-date `main` and
keep `main` as the pull request base. Tarun handles every commit and push.

1. Pick the top task from "Next" in `docs/STATUS.md`.
2. `git switch main; git pull; git switch -c feat/<task>`.
3. Start prompt → approve plan.
4. AI writes tests first, then code.
5. You run `task test`, `task lint`, and try it.
6. Read the diff in VS Code Source Control; ask for the interviewer explanation.
7. Tarun commits, pushes, and opens a pull request on GitHub.
8. CI green → "Squash and merge".
9. CI deploys to the VM (once Step 0 deploy is set up); smoke test passes or it rolls back.
10. Check the live site; update `docs/STATUS.md`.

Branch names: `feat/`, `fix/`, `chore/`, `docs/`. Commit messages: `feat: ...`, `fix: ...`, `chore: ...`.
Turn on branch protection for `main` in GitHub settings: require the `ci` check to pass before merging.

---

## 5. Local development (Windows 11)

Everything runs natively on Windows. Docker only runs Kafka, Postgres and Redis (and badsite later).

| Command | Does |
| --- | --- |
| `task up` | start Kafka + Postgres + Redis, wait until healthy |
| `task ps` | show containers |
| `task down` | stop containers (data kept) |
| `task api` | run the api with live reload (air) on http://127.0.0.1:8090 |
| `task migrate` | apply the embedded Postgres migrations using `DATABASE_URL` |
| `task kafka:tail TOPIC=scan.tasks.fast` | print new messages from a local Kafka topic |
| `task test` | run Go tests, install the locked contract dependencies, then run the contract tests |
| `task lint` | static checks (same as CI) |

- Start Docker Desktop before `task up`; quit it when not coding (it holds memory).
- npm workspaces for TypeScript packages. Never `npm -g`, never global installs from AI tools.
- Laptop is x86_64, VM is arm64: production images are built only by CI.
- Repo lives in `C:\Users\tarun\projects\siteCard` (outside OneDrive).

Set `DATABASE_URL` and `KAFKA_BROKERS` in PowerShell using the values in `.env.example`. Run
`task migrate` before `task api`. The relay starts when both variables are set. Start `task kafka:tail`
before submitting a scan to watch it reach Kafka. Set `BLOCKED_IPS` to a comma-separated list of
IP addresses to block in addition to the built-in policy.

To run the Postgres store and relay tests, create the separate database once with
`docker compose exec -T postgres createdb -U sitecard sitecard_test`. Then, in PowerShell:

```powershell
$env:TEST_DATABASE_URL = 'postgres://sitecard:sitecard_dev@127.0.0.1:5432/sitecard_test?sslmode=disable'
$sitecardDevURL = $env:DATABASE_URL
$env:DATABASE_URL = $env:TEST_DATABASE_URL
task migrate
$env:DATABASE_URL = $sitecardDevURL
$env:TEST_KAFKA_BROKERS = '127.0.0.1:9092'
task test
```

The Kafka adapter test runs when `TEST_KAFKA_BROKERS` is set and creates a temporary topic.
CI starts the Kafka service from the same Compose file and waits for it to be healthy. The
adapter uses franz-go (`kgo`) for acknowledged Kafka publishing and `kadm` for test topic setup.

---

## 6. Deploying

The Step 0 API is live on the Oracle VM as Docker Compose project `sitecard` in `/opt/sitecard`,
behind nginx and Cloudflare. `https://api.viratkohli.tech/healthz` returns `ok`. Every merge to
`main` triggers CI. After checks pass, CI publishes the ARM64 image to GHCR with the full commit SHA
as its tag and deploys that SHA over SSH. GitHub Actions and the VM serialize deployments. Frontend
deploys and PR previews on Vercel come in a later step.

**VM facts (checked):** aarch64, 2 CPU, 11 GiB RAM (~9 GiB free), 2 GiB swap, 68 GB disk free,
Docker 29.8, Compose v5.6, nginx 1.24. Ports in use: 22, 80, 443, 3000, 3001, 3389, 6333, 8000.
Step 0 runs only the API, with a 128 MB limit, a read-only filesystem, and a nonroot user. Docker
publishes the API on `127.0.0.1:8090`. Compose checks `/healthz` from inside the container.
Scope any Docker cleanup to the `project=sitecard` label.

### VM setup

Tarun logs in from the laptop as `ubuntu` using `C:\Users\tarun\.ssh\oracle_vm.key`. The VM's
existing `multimodal-rag` site shares nginx with Sitecard.

1. The `deploy` user is in the Docker group and owns `/opt/sitecard`. To recreate this setup, run
   the commands below.
   ```bash
   id deploy || sudo adduser --disabled-password --gecos "" deploy
   sudo usermod -aG docker deploy
   sudo install -d -o deploy -g deploy -m 0750 /opt/sitecard
   ```
2. After every change to `deploy/deploy.sh`, Tarun copies it to `/opt/sitecard/deploy.sh` by hand
   and sets owner `deploy` and mode `0755`. CI sends the release SHA to the installed script.
   The separate CI SSH key is an Ed25519 key with an empty passphrase. Its public key is installed
   in `/home/deploy/.ssh/authorized_keys` as a forced command.
   `restrict,command="/opt/sitecard/deploy.sh" ssh-ed25519 AAAA... ci-deploy`
3. GitHub repository secrets hold `DEPLOY_HOST` (the VM SSH host), `DEPLOY_SSH_KEY` (the CI private
   key), and `DEPLOY_KNOWN_HOSTS` (the full pinned host entry). Tarun built the host entry on the VM
   from `/etc/ssh/ssh_host_ed25519_key.pub` because the laptop's Windows `ssh-keyscan` is too old for
   the VM's key exchange. To rebuild it, use a trusted VM session and put the exact `DEPLOY_HOST`
   value, the key type, and the public key on one line.
4. The GHCR package `ghcr.io/tarunkauxhik/sitecard-api` is public. The VM pulls it anonymously.
5. Cloudflare proxies the `api` A record to the VM and uses Full (strict) TLS. nginx uses
   `/etc/ssl/cloudflare/viratkohli.tech.pem` (mode `0644`) and
   `/etc/ssl/cloudflare/viratkohli.tech.key` (mode `0600`).
6. The API nginx config is `/etc/nginx/sites-available/sitecard-api`. It includes
   `/etc/nginx/snippets/cloudflare-allow.conf`, which allows Cloudflare IP ranges and ends with
   `deny all;`. The API proxy forwards to `127.0.0.1:8090` with
   `client_max_body_size 16k` and `proxy_read_timeout 30s`. The SSE location is a Step 2 change.
   Run `sudo nginx -t && sudo systemctl reload nginx` after nginx changes. The VM already has ports
   80 and 443 open for nginx.

From the laptop, run `curl.exe -fsS https://api.viratkohli.tech/healthz` to check for `ok`.

### How a deploy works

1. The forced SSH command supplies `SSH_ORIGINAL_COMMAND`. For a manual run, pass the SHA to
   `/opt/sitecard/deploy.sh <sha>`. The script accepts a 40-character hexadecimal commit SHA.
2. Download `deploy/compose.prod.yaml` from that commit to `releases/<sha>.yaml` and pull the matching
   GHCR image with `docker compose -p sitecard`.
3. Check the `project=sitecard` label on existing containers in the Compose project. Start the API
   with `docker compose -p sitecard up -d --wait`, then verify `/healthz` on the VM loopback address.
4. On success, append `<time> <sha> ok` to `/opt/sitecard/deploys.log`. On failure, restore the last
   recorded successful release and exit 1. The first failed deployment reports that there is no
   release to restore. Step 0 has no migrations.

Run `bash deploy/deploy_test.sh` to check SHA validation, rollback, and container label enforcement
using simulated deploy commands.

**Migration rule:** every migration must work with both the new and previous code (add first, use next
deploy, remove later), so rollbacks never break.

### Secrets

| Secret | Lives in | Never in |
| --- | --- | --- |
| LLM key (prod) | `/opt/sitecard/env/ai-reporter.env` | git, images, frontend, logs, other containers |
| LLM key (dev) | `.env.local` (gitignored), separate key, low spend limit | git |
| LLM key (CI evals) | GitHub Actions secret, third key, low limit | fork PRs |
| DB / Redis passwords | per-service env files on VM | git |
| Deploy SSH key | GitHub Actions secret | anywhere else |
| Deploy SSH host and pinned host key | GitHub Actions secrets | workflow files |

Never paste secrets into an AI chat. Never give an AI tool SSH access to the VM.

### Commands you'll use on the VM

| Need | Command |
| --- | --- |
| What's running | `docker ps --filter label=project=sitecard` |
| API logs | `docker logs --tail=100 sitecard-api-1` |
| Deploy history | `sudo -u deploy cat /opt/sitecard/deploys.log` |
| Roll back | `sudo -u deploy /opt/sitecard/deploy.sh <older-sha>` |
| Resource use | `docker stats --no-stream` |
| Frontend rollback | Vercel → Deployments → previous → Promote |

---

## 7. When something breaks

Follow the trail: `scan_id` in the UI → trace in Grafana → log line → code.

| Symptom | Check | Fix |
| --- | --- | --- |
| 502 / Cloudflare error | `curl -s 127.0.0.1:8090/healthz`; `docker compose ps`; `sudo tail /var/log/nginx/error.log` | restart api; roll back if just deployed |
| Scans stuck "running" | consumer lag: `docker compose exec kafka /opt/kafka/bin/kafka-consumer-groups.sh --bootstrap-server localhost:9092 --describe --all-groups`; worker logs | restart worker; check `*.dlq` topics |
| Kafka won't start / disk | `docker compose logs kafka`; `df -h` | check retention settings; free disk |
| Progress arrives all at once | response headers on events URL | `proxy_buffering off`; heartbeat |
| Deploy failed | Actions log; `deploys.log` | auto-rollback ran; fix forward in a PR |
| VM slow / other projects hit | `docker stats --no-stream` | stop worker-browser; lower limits |
| Disk full | `df -h`; `docker system df` | `docker image prune -af --filter label=project=sitecard` |
| No AI fix list | ai-reporter logs; provider dashboard | fallback should show; check key/budget/breaker |
| Report wrong | scan same URL locally | reproduce in badsite, failing test, fix |
| Works locally, fails in CI | CI log (CI is arm64) | test in an arm64 container; pin versions |

After a real incident, 5 lines in `docs/incidents.md`: what, impact, cause, fix, prevention.

---

## 8. When AI can't help

1. Make the task smaller ("make this one test pass").
2. Give the exact error + file + what you tried; ask "explain why", not "fix it".
3. Fresh session or the other tool, with only the start prompt and the error.
4. Read the official docs or the library source.
5. Reproduce it alone in 20 lines or one badsite page.
6. After 45 min stuck, ask a human or bring it to Claude chat with the minimal repro.
7. Write down what broke and why in `STATUS.md` or an ADR.

Always yours, never the AI's: the VM, DNS/Cloudflare, secrets, merging, and deciding what "correct" means.
