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

### CI checks

Every PR runs `changes`, `secrets` (Gitleaks), and `ci-ok`. The `changes` job uses
`dorny/paths-filter` to classify the PR's Git diff. Changes under `.github/workflows/` or
`.github/actions/` run all PR checks. A docs-only PR runs just the three jobs above.

| PR check | Other paths that trigger it |
| --- | --- |
| `go` | Go sources and modules, `cmd/`, `internal/`, `pkg/`, Go service directories, `contracts/`, root Compose and Docker ignore file. Also the TypeScript services' `src/`, because `go test ./deploy/grafana` checks that every dashboard query reads a metric the code emits, and every Dockerfile, `deploy/`, `services/egress-proxy/`, `services/chrome/` and `loadtest/`, because `internal/ssrftest` checks that nothing in production refers to the load test build |
| `contracts` | `contracts/` |
| `web` | `web/`, `contracts/`, `.nvmrc` |
| `worker-browser` | `services/worker-browser/`, `contracts/`, `.nvmrc`, root Docker ignore file |
| `ai-reporter` | `services/ai-reporter/`, `contracts/`, `.nvmrc` |
| `egress-proxy` | `services/egress-proxy/`, root Compose, `deploy/` |
| `browser-isolation` | `services/chrome/`, proxy and browser-worker inputs, root Compose, `deploy/` |
| `backup` | `deploy/backup/`, `internal/db/migrations/`, `cmd/migrate/`, root Compose |
| `otel` | `deploy/`: validates the collector config with the pinned image, runs `scrub_test.sh` (including a 0600 config the collector must refuse) and `deploy_test.sh` |
| `loadtest` | `loadtest/`, `internal/netguard/`, `internal/ratelimit/`, `services/egress-proxy/`, root Compose: tests the `loadtest` build tag and the runner, and builds the load test images. It runs no load |

Both isolation jobs run on x64 and ARM64. Buildx loads each test image once, then the scripts
run Compose with `--no-build`. They import registry cache from GHCR at `sitecard-<image>:buildcache`
with `packages: read`. Only the main image job gets `packages: write` and exports the cache with
`mode=max`. The cache is seeded by ARM64 release builds, so x64 can reuse compatible layers.

A push to `main` runs every check regardless of the diff. The deploy waits for all checks and
all seven image builds. Workflow concurrency groups runs by workflow and ref. New commits to a
PR cancel its superseded run, while an active main run can finish its deploy.

`ci-ok` waits for every job. It requires `changes` to succeed and fails on any failed or cancelled
job. In the `protect-main` ruleset, replace `go`, `contracts`, and `secrets` under **Require
status checks to pass** with `ci-ok` from GitHub Actions once that check has appeared on a PR.

To add an area, add its paths under `changes` in `.github/workflows/ci.yml`. Include shared
inputs in the affected job conditions. Make the new job depend on `changes`, use the same main
push and `workflows` conditions as the existing test jobs, and add it to `ci-ok.needs` and the
deploy dependencies. Pin any actions to full commit SHAs with version comments. Keep the push
and PR triggers free of path filters so the required check is always reported.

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
| `task otel` | start the local OpenTelemetry collector and follow the spans and metrics it prints |
| `task web` | run the web app (Next.js dev server) on http://localhost:3000 |
| `task loadtest` | load test an isolated local stack and rewrite the results in [LOADTEST.md](LOADTEST.md) (about an hour; `task loadtest -- --smoke` takes about 7 minutes and only prints them) |
| `task test` | run Go tests, contract tests and web unit tests (installs locked npm dependencies) |
| `task lint` | `go vet` and the web ESLint config (same as CI) |

- Start Docker Desktop before `task up`; quit it when not coding (it holds memory).
- npm workspaces for TypeScript packages. Never `npm -g`, never global installs from AI tools.
- Laptop is x86_64, VM is arm64: production images are built only by CI.
- Repo lives in `C:\Users\tarun\projects\siteCard` (outside OneDrive).

Set `DATABASE_URL` and `KAFKA_BROKERS` in PowerShell using the values in `.env.example`. Run
`task migrate` before `task api`. The relay starts when both variables are set. Start `task kafka:tail`
before submitting a scan to watch it reach Kafka. Set `BLOCKED_IPS` to a comma-separated list of
IP addresses to block in addition to the built-in policy.
Telemetry is off unless `OTEL_EXPORTER_OTLP_ENDPOINT` is set. To watch traces locally, run
`task otel` in its own terminal and set `$env:OTEL_EXPORTER_OTLP_ENDPOINT = 'http://127.0.0.1:4318'`
in the shells that run `task api`, `task worker-fast` and `task aggregator`. The local browser
worker and AI reporter containers already send to the collector, and drop their data quietly
when it is not running. One scan's spans share one `Trace ID` in the collector output. Metrics
print once a minute.
Set `$env:REDIS_URL = 'redis://127.0.0.1:6379/0'` in the shells that run `task api` and
`task aggregator` for rate limits and live progress. The local API uses the connection's address
by default.

To try the web app against the local api, start the api with
`$env:ALLOWED_ORIGINS = 'http://localhost:3000'` (also run `task worker-fast` and `task aggregator`),
then run `task web`. The web app calls `http://localhost:8090` unless `NEXT_PUBLIC_API_URL` is set;
the development Content-Security-Policy (`web/next.config.ts`) allows that origin and the production API.
The production policy allows the production API origin.
Without `ALLOWED_ORIGINS` the api sends no CORS headers and the browser blocks every call.
In the browser Network tab, a healthy report uses one `GET /v1/scans/{id}/events` request through
completion. With local Redis stopped, the same stream gets changes from the API's 5-second
Postgres check.

To run the Postgres store and relay tests, create the separate database once with
`docker compose exec -T postgres createdb -U sitecard sitecard_test`. Then, in PowerShell:

```powershell
$env:TEST_DATABASE_URL = 'postgres://sitecard:sitecard_dev@127.0.0.1:5432/sitecard_test?sslmode=disable'
$sitecardDevURL = $env:DATABASE_URL
$env:DATABASE_URL = $env:TEST_DATABASE_URL
task migrate
$env:DATABASE_URL = $sitecardDevURL
$env:TEST_KAFKA_BROKERS = '127.0.0.1:9092'
$env:TEST_REDIS_URL = 'redis://127.0.0.1:6379/0'
task test
```

The Kafka adapter test runs when `TEST_KAFKA_BROKERS` is set and creates a temporary topic.
CI starts the Kafka service from the same Compose file and waits for it to be healthy. The
adapter uses franz-go (`kgo`) for acknowledged Kafka publishing and `kadm` for test topic setup.
The Redis integration tests run when `TEST_REDIS_URL` is set. CI provides a Redis service.

---

## 6. Deploying

Sitecard runs on the Oracle VM as Docker Compose project `sitecard` in `/opt/sitecard`, behind
nginx and Cloudflare: `api`, `worker-fast`, `aggregator`, `ai-reporter`, `chrome`,
`egress-proxy`, `worker-browser`, `postgres`, `kafka` and `redis`, all from `deploy/compose.prod.yaml`.
`https://api.viratkohli.tech/healthz` returns `ok`. Every merge to
`main` triggers CI. After checks pass, CI publishes seven ARM64 images to GHCR (`sitecard-api`,
`sitecard-worker-fast`, `sitecard-aggregator`, `sitecard-ai-reporter`, `sitecard-egress-proxy`,
`sitecard-chrome`, `sitecard-worker-browser`) with the full commit SHA as their tag and deploys that
SHA over SSH. GitHub Actions and the VM serialize deployments. The frontend deploys on Vercel
(see "Frontend on Vercel" below).

**VM facts (checked):** aarch64, 2 CPU, 11 GiB RAM (~9 GiB free), 2 GiB swap, 68 GB disk free,
Docker 29.8, Compose v5.6, nginx 1.24. Ports in use: 22, 80, 443, 3000, 3001, 3389, 6333, 8000.
Memory limits are 128 MB each for `api`, `worker-fast`, `aggregator` and `egress-proxy`, 512 MB for
`postgres`, 1 GB for `kafka`, 256 MB for `redis` and `worker-browser`, 192 MB for `ai-reporter`,
and 1.2 GB for `chrome` (about 3.9 GB in total). Each container has a read-only root filesystem (with
tmpfs where it must write),
`no-new-privileges`, the `project=sitecard` label, and a healthcheck. Only the API publishes a port,
`127.0.0.1:8090`. The app containers share the `internal` network, which has no internet access;
`api` (DNS checks), `worker-fast` (fetching scanned sites), and `ai-reporter` (chat completions)
also join `egress`. Postgres and Kafka keep data in the named volumes `sitecard_pgdata` and
`sitecard_kafkadata`. Never remove them.
Scope any Docker cleanup to the `project=sitecard` label.

The browser stack adds three isolated networks. `browser` links only `chrome` and `egress-proxy`,
and the proxy alone also joins `egress`. `cdp` links only `chrome` (alias `chrome-cdp`) and
`worker-browser`. `worker-kafka` links only `kafka` and `worker-browser`. All three are internal
bridges with an isolated gateway, and the containers that join two networks have IP forwarding
disabled. Kafka's `BROWSER` listener on `kafka:29092` is bound to Kafka's `worker-kafka` address, so
only `worker-browser` can reach it. Chrome runs one scan at a time.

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
2. After every change to `deploy/deploy.sh`, Tarun installs it as `/opt/sitecard/deploy.sh` by hand
   with owner `deploy` and mode `0755` (see "Install deploy.sh from a commit"). CI sends the release SHA to the installed script.
   The separate CI SSH key is an Ed25519 key with an empty passphrase. Its public key is installed
   in `/home/deploy/.ssh/authorized_keys` as a forced command.
   `restrict,command="/opt/sitecard/deploy.sh" ssh-ed25519 AAAA... ci-deploy`
3. GitHub repository secrets hold `DEPLOY_HOST` (the VM SSH host), `DEPLOY_SSH_KEY` (the CI private
   key), and `DEPLOY_KNOWN_HOSTS` (the full pinned host entry). Tarun built the host entry on the VM
   from `/etc/ssh/ssh_host_ed25519_key.pub` because the laptop's Windows `ssh-keyscan` is too old for
   the VM's key exchange. To rebuild it, use a trusted VM session and put the exact `DEPLOY_HOST`
   value, the key type, and the public key on one line.
4. The GHCR packages `sitecard-api`, `sitecard-worker-fast` and `sitecard-aggregator` under
   `ghcr.io/tarunkauxhik/` are public. The VM pulls them anonymously. GHCR makes a new package
   private, so after the first push of a new image set it to public in GitHub → Packages → the
   package → Package settings → Change visibility.
5. Cloudflare proxies the `api` A record to the VM and uses Full (strict) TLS. nginx uses
   `/etc/ssl/cloudflare/viratkohli.tech.pem` (mode `0644`) and
   `/etc/ssl/cloudflare/viratkohli.tech.key` (mode `0600`).
6. The API nginx config is `/etc/nginx/sites-available/sitecard-api`. It includes
   `/etc/nginx/snippets/cloudflare-allow.conf`, which allows Cloudflare IP ranges and ends with
   `deny all;`. The API proxy forwards to `127.0.0.1:8090` with
   `client_max_body_size 16k` and `proxy_read_timeout 30s`. The existing location serves SSE.
   The API sends `X-Accel-Buffering: no` to turn off response buffering for the stream.
   The 15-second heartbeat keeps the interval between reads below the 30-second nginx timeout.
   The API closes each stream after at most 55 seconds. SSE requires no nginx change or reload.
   See the [nginx proxy module documentation](https://nginx.org/en/docs/http/ngx_http_proxy_module.html#proxy_read_timeout).
   Run `sudo nginx -t && sudo systemctl reload nginx` after nginx changes. The VM already has ports
   80 and 443 open for nginx.

7. Secrets live in `/opt/sitecard/env/` (owner `deploy`, mode `0700`), one file per service, each
   mode `0600`. `deploy/env.example` lists every variable. Create them once as `ubuntu`. The
   commands refuse to overwrite an existing file, because Postgres keeps the password it got on
   its first start. The password comes from `openssl rand -base64 32` with `/`, `+` and `=`
   removed, because those characters break `DATABASE_URL`. Type the VM public IP when asked; it
   stays out of git because Cloudflare hides it.
   ```bash
   sudo install -d -o deploy -g deploy -m 0700 /opt/sitecard/env
   sudo -u deploy bash -c 'set -euo pipefail -o noclobber
   umask 077
   cd /opt/sitecard/env
   read -rp "VM public IP: " ip
   pw=$(openssl rand -base64 32 | tr -d "/+=")
   url="postgres://sitecard:$pw@postgres:5432/sitecard?sslmode=disable"
   printf "POSTGRES_PASSWORD=%s
" "$pw" >postgres.env
   printf "DATABASE_URL=%s
BLOCKED_IPS=%s
ALLOWED_ORIGINS=https://viratkohli.tech,https://www.viratkohli.tech
" "$url" "$ip" >api.env
   printf "BLOCKED_IPS=%s
" "$ip" >worker-fast.env
   printf "DATABASE_URL=%s
" "$url" >aggregator.env'
   sudo ls -l /opt/sitecard/env
   ```
   Each file must show `-rw------- deploy deploy`. Compose stops with `env file ... not found`
   when one is missing.

   If `api.env` already exists, add the `ALLOWED_ORIGINS` line from `deploy/env.example` to it as
   `deploy` before merging the change that needs it. The deploy after the merge recreates `api`
   with a new image, and the new container reads the line.

8. Before merging `feat/rate-limit`, verify that the API nginx site still includes the
   Cloudflare-only allowlist and proxies to `127.0.0.1:8090` with `CF-Connecting-IP` passed through.
   Copy the updated `deploy/deploy.sh` to the VM, then install it as `/opt/sitecard/deploy.sh` with
   owner `deploy`, group `deploy` and mode `0755`. If you copy it to `~/sitecard-deploy.sh` as
   `ubuntu`, run:

   ```bash
   sudo install -o deploy -g deploy -m 0755 "$HOME/sitecard-deploy.sh" /opt/sitecard/deploy.sh
   ```

   Run these commands as `ubuntu` to create `redis.env` and append the two settings to the existing
   `api.env`. On a fresh VM, create `api.env` in step 7 first. The commands keep existing settings
   and stop if either Redis setting conflicts with a value already present.

   ```bash
   sudo -u deploy bash <<'BASH'
   set -euo pipefail -o noclobber
   umask 077
   cd /opt/sitecard/env
   [[ -f api.env && -O api.env ]]
   if [[ ! -e redis.env ]]; then
     pw=$(openssl rand -hex 32)
     printf 'REDIS_PASSWORD=%s\n' "$pw" > redis.env
   fi
   [[ -f redis.env && -O redis.env ]]
   chmod 600 redis.env api.env
   pw=$(sed -n 's/^REDIS_PASSWORD=//p' redis.env)
   [[ $pw =~ ^[0-9a-fA-F]{64}$ ]]
   url="REDIS_URL=redis://:$pw@redis:6379/0"
   trust='TRUST_CF_CONNECTING_IP=true'
   existing_url=$(grep '^REDIS_URL=' api.env || true)
   existing_trust=$(grep '^TRUST_CF_CONNECTING_IP=' api.env || true)
   if [[ ( -n $existing_url && $existing_url != "$url" ) ||
         ( -n $existing_trust && $existing_trust != "$trust" ) ]]; then
     printf 'Conflicting Redis or Cloudflare setting in api.env.\n' >&2
     exit 1
   fi
   if [[ -z $existing_url ]]; then printf '\n%s\n' "$url" >> api.env; fi
   if [[ -z $existing_trust ]]; then printf '\n%s\n' "$trust" >> api.env; fi
   BASH
   sudo ls -l /opt/sitecard/env/{api,redis}.env
   ```

   Both files must show `-rw------- deploy deploy`. The merge deploy starts Redis with the new release.

9. Before merging `feat/live-progress`, make sure the Redis setup in step 8 is in place. Run this
   on the VM as `ubuntu` to append the exact `REDIS_URL` from `api.env` to `aggregator.env`.
   It preserves existing settings and stops on conflicting or duplicate values.

   ```bash
   sudo -u deploy bash <<'BASH'
   set -euo pipefail
   cd /opt/sitecard/env
   [[ -f api.env && -O api.env && -f aggregator.env && -O aggregator.env ]]
   mapfile -t api_redis < <(grep '^REDIS_URL=' api.env)
   mapfile -t aggregator_redis < <(grep '^REDIS_URL=' aggregator.env)
   if (( ${#api_redis[@]} != 1 )) || [[ ${api_redis[0]} == REDIS_URL= ]]; then
     printf 'Expected one nonempty REDIS_URL in api.env.\n' >&2
     exit 1
   fi
   if (( ${#aggregator_redis[@]} == 0 )); then
     printf '\n%s\n' "${api_redis[0]}" >> aggregator.env
   elif (( ${#aggregator_redis[@]} != 1 )) || [[ ${aggregator_redis[0]} != "${api_redis[0]}" ]]; then
     printf 'Conflicting or duplicate REDIS_URL in aggregator.env.\n' >&2
     exit 1
   fi
   BASH
   sudo ls -l /opt/sitecard/env/aggregator.env
   ```

   The file must show `-rw------- deploy deploy`. Redis and the aggregator already share the
   internal network. The merge deploy recreates the aggregator with the updated environment.

From the laptop, run `curl.exe -fsS https://api.viratkohli.tech/healthz` to check for `ok`.

### Browser stack in production (two-stage rollout)

Browser scans are on in production (`BROWSER_SCANS_ENABLED=true`). To stop them, go to "Turn it off
again" at the end of this section.

The two stages below are the rollout, kept for setting up a new VM. Stage A brings the containers up
with the switch `false`, so no scan queues a browser task, and proves their isolation. Stage B turns
the switch on.

**Stage A, before the merge**

1. Check that the VM itself does not use `10.254.0.0/24`. The `worker-kafka` network takes that range, and
   a host interface or route in it would break the isolated broker listener:
   ```bash
   ip -4 addr; ip -4 route
   ```
   Neither output may mention `10.254.0.`. If one does, pick another range in
   `deploy/compose.prod.yaml` before merging.
2. Create the extra deny file. It holds the VM public IP, stays out of git, and must be readable by
   the proxy's uid 65532. `deploy` cannot change the group, so the file is created as `deploy` and
   the ownership and mode are set as `ubuntu`. The command refuses to overwrite an existing file.
   ```bash
   read -rp "VM public IP: " ip
   sudo -u deploy env VM_IP="$ip" bash -c 'set -euo pipefail -o noclobber
   umask 077
   cd /opt/sitecard/env
   [[ ! -e egress-deny.txt ]] || { printf "egress-deny.txt already exists.\n" >&2; exit 1; }
   [[ $VM_IP =~ ^[0-9]+(\.[0-9]+){3}$ ]] || { printf "Not an IPv4 address.\n" >&2; exit 1; }
   printf "%s/32\n" "$VM_IP" >egress-deny.txt'
   sudo chown deploy:65532 /opt/sitecard/env/egress-deny.txt
   sudo chmod 0640 /opt/sitecard/env/egress-deny.txt
   sudo ls -l /opt/sitecard/env/egress-deny.txt
   ```
   The file must show `-rw-r----- deploy 65532`. Use one line per public address: `/32` for IPv4
   and `/128` for IPv6. Without the file, the deploy fails when Compose starts the proxy.
3. Copy `deploy/prod_isolation_check.sh` to the VM, for example to `~/prod_isolation_check.sh`. It
   only reads state and runs probes inside the running containers, so it needs no install step.
4. Copy the updated `deploy/deploy.sh` to the VM and install it:
   ```bash
   sudo install -o deploy -g deploy -m 0755 "$HOME/sitecard-deploy.sh" /opt/sitecard/deploy.sh
   ```
5. Pull nothing by hand. `deploy.sh` pulls every image of the release manifest.

**Stage A, after the merge**

6. Merge to `main`. CI builds the six images and deploys. The first deploy fails and rolls back
   while the three new GHCR packages are still private.
7. Make `sitecard-egress-proxy`, `sitecard-chrome` and `sitecard-worker-browser` public in
   GitHub → Packages → the package → Package settings → Change visibility.
8. Re-run the deploy with the SHA of the merge commit:
   ```bash
   sudo -u deploy /opt/sitecard/deploy.sh <sha>
   ```
9. Prove the isolation on the real containers:
   ```bash
   bash ~/prod_isolation_check.sh
   ```
   Every line must print `PASS`. Fix any `FAIL` before stage B. The script reads the VM public IP
   from `/opt/sitecard/env/egress-deny.txt` with `sudo -n`; if that is not passwordless, pass the
   address instead: `bash ~/prod_isolation_check.sh <vm-public-ip>`.

**Stage B, turn browser scans on**

1. Set the flag in `api.env` as `deploy`. The file keeps mode 600.
   ```bash
   sudo -u deploy bash -c 'set -euo pipefail
   cd /opt/sitecard/env
   [[ -f api.env && -O api.env ]]
   if grep -q "^BROWSER_SCANS_ENABLED=" api.env; then
     sed -i "s/^BROWSER_SCANS_ENABLED=.*/BROWSER_SCANS_ENABLED=true/" api.env
   else
     printf "\nBROWSER_SCANS_ENABLED=true\n" >>api.env
   fi
   chmod 600 api.env
   grep -n "^BROWSER_SCANS_ENABLED=" api.env'
   ```
2. Recreate `api` so it reads the new file. Compose does not restart a container when only an env
   file changes, so the deploy script alone is not enough. Use the SHA of the running release (the
   last line of `deploys.log`):
   ```bash
   sha=$(sudo -u deploy tail -n 1 /opt/sitecard/deploys.log | awk '{ print $2 }')
   cd /opt/sitecard
   sudo -u deploy env IMAGE_SHA="$sha" docker compose -p sitecard --env-file /dev/null \
     -f "releases/$sha.yaml" up -d --no-deps --force-recreate --wait api
   ```
3. Verify a real scan from the laptop, through Cloudflare. The API rejects a loopback request
   without `CF-Connecting-IP`, so do not test from the VM.
   ```powershell
   curl.exe -sS -X POST https://api.viratkohli.tech/v1/scans -H "content-type: application/json" -d "{\"url\":\"https://example.com\"}"
   curl.exe -sS https://api.viratkohli.tech/v1/scans/<scan-id>
   ```
   The response must list `perf` and `screenshot` in `checks` and in `expected_checks`, and the web
   report shows Performance and the screenshot. `docker logs --tail=50 sitecard-worker-browser-1`
   shows the published results.

**Turn it off again**

Set `BROWSER_SCANS_ENABLED=false` in `api.env` with the command from stage B step 1 and run the
`up -d --no-deps --force-recreate --wait api` command from step 2. The API stops queueing browser
tasks at once; already queued tasks still run. To stop the worker too:

```bash
sudo -u deploy docker stop sitecard-worker-browser-1
```

### AI reporter in production

The LLM is on in production (`LLM_ENABLED=true`). To stop it, go to "Turn it off fast" at the end of
this section. The setup steps are kept for a new VM, where the LLM starts off.

With `LLM_ENABLED=false` (the default), or with any of
`LLM_BASE_URL`, `LLM_MODEL` or `LLM_API_KEY` empty, the reporter stores standard
recommendations (source `fallback`) and never calls the endpoint. The web report labels them
"Standard recommendations". The reporter logs one line at start, `{"msg":"AI reporter started","llm":"off"}`
or `"llm":"on"`, without any setting values.

**Keep the key unprinted.** Once the key is in `ai-reporter.env`, never print the file or the
reporter's environment. Do not use `cat`, `less`, `grep` without `-c`, `docker inspect` on the
reporter, `docker exec ... env`, or `docker compose config` without `--quiet`, `--services` or
`--images`. Each of those would print the key. The checks below print only metadata and counts.

**On the VM before merging**

1. As `ubuntu`, create the reporter's env file as `deploy`. The command refuses to overwrite an
   existing file. It copies the documented, unquoted connection strings from existing env files,
   turns the LLM off, and leaves the endpoint settings empty, so switching it on alone cannot call
   anything.

   ```bash
   sudo -u deploy bash <<'BASH'
   set -euo pipefail -o noclobber
   umask 077
   cd /opt/sitecard/env
   if [[ -e ai-reporter.env || -L ai-reporter.env ]]; then
     printf 'ai-reporter.env already exists. Use nano to edit it.\n' >&2
     exit 1
   fi
   [[ -f aggregator.env && -O aggregator.env && -f api.env && -O api.env ]]
   mapfile -t db < <(grep '^DATABASE_URL=' aggregator.env)
   mapfile -t redis < <(grep '^REDIS_URL=' api.env)
   if (( ${#db[@]} != 1 || ${#redis[@]} != 1 )) ||
      [[ ${db[0]} != DATABASE_URL=postgres://?* || ${redis[0]} != REDIS_URL=redis://?* ]]; then
     printf 'Expected one unquoted DATABASE_URL in aggregator.env and one unquoted REDIS_URL in api.env.\n' >&2
     exit 1
   fi
   printf '%s\n' "${db[0]}" "${redis[0]}" \
     'LLM_ENABLED=false' \
     'LLM_BASE_URL=' \
     'LLM_MODEL=' \
     'LLM_DAILY_CALL_CAP=500' \
     'LLM_API_KEY=' > ai-reporter.env
   BASH
   ```

2. Verify ownership, permissions and the switch. The commands print only metadata and counts.

   ```bash
   sudo -u deploy stat -c '%U %G %a' /opt/sitecard/env/ai-reporter.env
   sudo -u deploy grep -cx 'LLM_ENABLED=false' /opt/sitecard/env/ai-reporter.env
   sudo -u deploy grep -cx 'LLM_API_KEY=' /opt/sitecard/env/ai-reporter.env
   ```

   Expect `deploy deploy 600`, `1` and `1`.
3. Copy the updated `deploy/deploy.sh` from the feature branch to `~/sitecard-deploy.sh` on the
   VM and install it as the forced deploy command.

   ```bash
   sudo install -o deploy -g deploy -m 0755 "$HOME/sitecard-deploy.sh" /opt/sitecard/deploy.sh
   ```

**After merging**

CI publishes `sitecard-ai-reporter` and deploys after the image push. The VM must be able to
pull it anonymously. If the first pull fails because the package is private, the deploy
restores the previous release. Set the package to public in GitHub Packages and rerun
`sudo -u deploy /opt/sitecard/deploy.sh <merge-sha>`. On a new VM, check that the reporter runs
with the LLM off:

```bash
sudo -u deploy docker logs sitecard-ai-reporter-1 2>&1 | grep -c '"llm":"off"'
```

Expect at least `1`. A fresh scan in the web report shows "Standard recommendations" shortly
after completion.

**Turn the LLM on**

1. Open the file with `sudo -u deploy nano /opt/sitecard/env/ai-reporter.env`. Set
   `LLM_BASE_URL` and `LLM_MODEL`, type the key directly after `LLM_API_KEY=`, and change
   `LLM_ENABLED=false` to `LLM_ENABLED=true`. Only Tarun types the key, and only in nano. Never
   paste it into a chat or a command line. Keep values unquoted. Compose reads the file in raw
   format, so characters such as dollar signs stay literal. Save with Ctrl+O, Enter, then exit
   with Ctrl+X.
2. Verify with counts only:

   ```bash
   f=/opt/sitecard/env/ai-reporter.env
   sudo -u deploy stat -c '%U %G %a' "$f"
   sudo -u deploy grep -cx 'LLM_ENABLED=true' "$f"
   sudo -u deploy grep -c '^LLM_BASE_URL=https\?://.' "$f"
   sudo -u deploy grep -c '^LLM_MODEL=.' "$f"
   sudo -u deploy grep -c '^LLM_API_KEY=.' "$f"
   ```

   Expect `deploy deploy 600`, then `1` four times.
3. Recreate only the reporter so it reads the file. Compose does not restart a container when
   only an env file changes. Use the SHA of the running release:

   ```bash
   sha=$(sudo -u deploy tail -n 1 /opt/sitecard/deploys.log | awk '{ print $2 }')
   cd /opt/sitecard
   sudo -u deploy env IMAGE_SHA="$sha" docker compose -p sitecard --env-file /dev/null \
     -f "releases/$sha.yaml" up -d --no-deps --force-recreate --wait ai-reporter
   sudo -u deploy docker logs --since 2m sitecard-ai-reporter-1 2>&1 | grep -c '"llm":"on"'
   ```

   Expect `1`. If it prints `0`, a setting is missing or invalid and the reporter is still on
   standard recommendations. Fix it in nano and recreate again. A fresh scan then shows
   "AI-generated, check before applying". `LLM_DAILY_CALL_CAP` limits endpoint calls per UTC
   day. Past the cap, scans get standard recommendations.

**Turn it off fast**

```bash
sudo -u deploy sed -i 's/^LLM_ENABLED=.*/LLM_ENABLED=false/' /opt/sitecard/env/ai-reporter.env
sudo -u deploy grep -cx 'LLM_ENABLED=false' /opt/sitecard/env/ai-reporter.env
```

Expect `1`. Then run the recreate command from step 3, with `'"llm":"off"'` in place of
`'"llm":"on"'` in its log check, and expect `1`.
New scans get standard recommendations at once, and saved recommendations stay. To remove the
key as well, delete the value after `LLM_API_KEY=` in nano. To stop the reporter entirely:

```bash
sudo -u deploy docker stop sitecard-ai-reporter-1
```

New scans then finish without recommendations, and the pending message disappears after
45 seconds. The next deploy starts the reporter again.

### OpenTelemetry collector in production

Every app service sends traces and metrics over OTLP/HTTP to `otel-collector:4318` on the
internal Docker networks. `deploy/compose.prod.yaml` sets the endpoint, the release SHA as
`service.version`, and `deployment.environment=production`. The collector drops client
addresses and query strings, adds Kafka consumer lag, and forwards everything to an OTLP backend.
It publishes no host port. Its only secret is the backend's auth header, and only the collector
receives that env file. Compose stops with "env file ... not found" until the file exists, so
create it before merging.

**Keep the auth header unprinted.** As with the reporter's key, never `cat` the file, run
`docker inspect` or `docker exec ... env` on the collector, or run `docker compose config`
without `--quiet`, `--services` or `--images`.

**On the VM before merging**

1. As `ubuntu`, create the env file as `deploy` with placeholder values. The command refuses to
   overwrite an existing file.

   ```bash
   sudo -u deploy bash <<'BASH'
   set -euo pipefail -o noclobber
   umask 077
   cd /opt/sitecard/env
   printf '%s\n' 'OTLP_BACKEND_ENDPOINT=https://otlp.example.com' 'OTLP_BACKEND_AUTHORIZATION=' > otel-collector.env
   BASH
   ```

2. Open it with `sudo -u deploy nano /opt/sitecard/env/otel-collector.env`. Set
   `OTLP_BACKEND_ENDPOINT` to the backend's OTLP/HTTP base URL. The collector adds `/v1/traces`
   and `/v1/metrics`. After `OTLP_BACKEND_AUTHORIZATION=`, type the full `Authorization` header
   value the backend asks for, such as `Basic <base64 of instance-id:token>` or
   `Bearer <token>`. Keep values unquoted. Save with Ctrl+O, Enter, then exit with Ctrl+X.
3. Verify with metadata and counts only:

   ```bash
   f=/opt/sitecard/env/otel-collector.env
   sudo -u deploy stat -c '%U %G %a' "$f"
   sudo -u deploy grep -c '^OTLP_BACKEND_ENDPOINT=https://.' "$f"
   sudo -u deploy grep -c '^OTLP_BACKEND_AUTHORIZATION=.' "$f"
   ```

   Expect `deploy deploy 600`, then `1` twice.
4. Optional: to sample fewer traces, create `/opt/sitecard/env/telemetry.env` (owner `deploy`,
   mode `0600`) with one line such as `OTEL_TRACES_SAMPLER_ARG=0.25`. All five app services read
   it. Missing or invalid values sample every trace, which is fine at current traffic. Sampling
   follows the parent, so a scan's trace is kept or dropped whole.
5. Copy the updated `deploy/deploy.sh` from the feature branch to `~/sitecard-deploy.sh` and
   install it with the `sudo install` command in step 3 of "AI reporter in production". It
   downloads the collector config for each release and expects eleven services.

**After merging**

The deploy pulls the pinned collector image from Docker Hub. When the merged PR changed
`deploy/deploy.sh`, install it from the merge commit and rerun the deploy first ("Install
deploy.sh from a commit"). Then check that the collector runs steadily, started without warnings
and stays under its memory limit:

```bash
sudo -u deploy docker ps --all --filter name=sitecard-otel-collector-1 --format '{{.Status}}'
sudo -u deploy docker logs --since 10m sitecard-otel-collector-1 2>&1 | grep -c -i -E 'error|warn'
docker stats --no-stream sitecard-otel-collector-1
```

Expect `Up ...` (not `Restarting`), `0`, and memory well under 128 MiB. In the backend, one scan shows as one trace across
`api`, `worker-fast`, `aggregator` and `ai-reporter` (plus `worker-browser` when browser scans
are on). Metrics arrive once a minute. `kafka.consumer_group.lag_sum` shows lag per group and
topic, and `sitecard.worker.last_success` shows when each consumer group last finished a message.

**Turn it off fast**

```bash
sudo -u deploy docker stop sitecard-otel-collector-1
```

Scans keep working. The services' exporters time out after 5 seconds in the background and drop
their queued data. The next deploy starts the collector again.

### Grafana dashboard

`deploy/grafana/sitecard-dashboard.json` is the source of truth. [`SLO.md`](SLO.md) explains its
SLO row.

**Import or update it**

1. Download `deploy/grafana/sitecard-dashboard.json` from `main`.
2. In Grafana, open **Dashboards → New → Import** and upload the file. If the dashboard already
   exists, confirm that you want to overwrite it.
3. Pick the Prometheus data source that receives Sitecard's metrics in the **Data source** menu at
   the top of the dashboard.
4. Run a scan and wait two minutes. **Scans per minute by result** should show it. The error budget
   panels draw one point an hour, so they can stay empty for the first hour. The browser quota panel
   stays empty while `BROWSER_SCANS_ENABLED` is off.
5. Replace the placeholder `docs/images/dashboard.png` with a real screenshot. Check that it shows no
   account name or backend URL.

**Change it**

Edit it in Grafana, export the JSON, replace the file and open a PR. Every panel must keep the
`${datasource}` variable. Run `go test ./deploy/grafana` before pushing. It fails on invalid JSON, a
hardcoded data source, or a query that reads a metric no service emits. Metric names change on the
way to a Prometheus backend:

| In the code | In a query |
| --- | --- |
| dots | underscores |
| unit `s` or `ms` | ends in `_seconds` or `_milliseconds` |
| counter | ends in `_total` |
| histogram | ends in `_bucket`, `_count` or `_sum` |
| gauge with unit `1` | ends in `_ratio`, as in `kafka_consumer_group_lag_sum_ratio` |

### Frontend on Vercel

The Vercel project builds `web/` from this GitHub repo. Production follows `main`; every PR gets a
preview deployment.

1. Vercel → Add New → Project → import `tarunkauxhik/sitecard`.
2. Root Directory: `web`. Framework preset: Next.js (detected). Leave the build and install
   commands at their defaults (`npm ci` runs because of `web/package-lock.json`).
3. Settings → Build and Deployment → Node.js Version: 24.x, the same as `.nvmrc`.
4. Settings → Environment Variables: `NEXT_PUBLIC_API_URL=https://api.viratkohli.tech` for
   Production and Preview. It is public: Next.js inlines it into the browser bundle at build time,
   so redeploy after changing it, and never put a secret in a `NEXT_PUBLIC_` variable.
5. Settings → Domains: add `viratkohli.tech` and `www.viratkohli.tech`, then create the DNS
   records Vercel shows in Cloudflare as DNS only (grey cloud).
6. Enable Web Analytics and Speed Insights in the Vercel project and redeploy. The two Vercel
   SDKs collect page views and Core Web Vitals from the shared layout on deployed builds.

The api accepts browser calls only from the origins in `ALLOWED_ORIGINS` (`api.env`), so preview
deployments on `*.vercel.app` load but cannot start scans. Test the scan flow locally or in
production.

### Install deploy.sh from a commit

CI runs the `deploy.sh` that is installed on the VM, so the deploy of a merge commit that changes
the script still runs the old one. After such a merge, install the script from the merge commit and
deploy that commit again.

1. On the laptop, in Git Bash, get the merge commit and the script's checksum:

   ```bash
   git fetch origin
   git rev-parse origin/main
   git show <merge-sha>:deploy/deploy.sh | sha256sum
   ```

   Don't save or move the script with PowerShell redirection (`>` or `Out-File`). It writes
   UTF-16, which bash cannot run.
2. On the VM, download the script at that commit, check it, install it and deploy:

   ```bash
   sha=<merge-sha>
   curl --fail --silent --show-error --max-time 30 -o "$HOME/sitecard-deploy.sh" \
     "https://raw.githubusercontent.com/tarunkauxhik/sitecard/$sha/deploy/deploy.sh"
   echo "<sha256-from-step-1>  $HOME/sitecard-deploy.sh" | sha256sum -c -
   sudo install -o deploy -g deploy -m 0755 "$HOME/sitecard-deploy.sh" /opt/sitecard/deploy.sh
   sudo -u deploy /opt/sitecard/deploy.sh "$sha"
   ```

   Expect `OK` from `sha256sum`, then `Deployed Sitecard at <sha>.` If the check reports `FAILED`,
   stop and install nothing.

### How a deploy works

1. The forced SSH command supplies `SSH_ORIGINAL_COMMAND`. For a manual run, pass the SHA to
   `/opt/sitecard/deploy.sh <sha>`. The script accepts a 40-character hexadecimal commit SHA.
2. Download `deploy/compose.prod.yaml` and `deploy/otel/collector.yaml` from that commit. The
   collector config is saved as `releases/<sha>.otel.yaml`, next to the manifest that references
   it, so rollbacks and backups find the matching config. Check that the manifest renders with the
   env files, that its services are exactly
   `aggregator ai-reporter api chrome egress-proxy kafka otel-collector postgres redis worker-browser worker-fast`,
   and that all seven Sitecard images carry the SHA. Save it as `releases/<sha>.yaml` and pull its images with
   `docker compose -p sitecard`.
3. Check the `project=sitecard` label on existing containers in the Compose project. Start
   `postgres`, `kafka` and `redis` and wait until they are healthy (Kafka creates its topics on start).
   Apply migrations with a one-off `docker compose run --rm -T --entrypoint /migrate api`. Every Compose
   command gets an empty stdin, so the script also works from an interactive terminal. Start
   `api`, `worker-fast`, `aggregator`, `ai-reporter`, `egress-proxy`, `chrome`, `worker-browser` and
   `otel-collector` with `up -d --wait`, then verify `/healthz` on the VM loopback address. The
   collector config is made readable (`0644`) for the non-root collector first, because the script
   runs with umask 077. The collector has no healthcheck, so the script then checks its state once a
   second for 10 seconds and fails the deploy if it is ever not `running` (for example a crash loop).
   Compose ignores changes to a config file's content, so `deploy.sh` passes its sha256 as a label on
   `otel-collector`. A changed config recreates the collector, and an unchanged one leaves it running.
   An unchanged collector keeps using the config file of the release that created it, so don't delete
   old `releases/*.otel.yaml` files by hand.
4. On success, append `<time> <sha> ok` to `/opt/sitecard/deploys.log`. On failure, restore the last
   recorded successful release and exit 1. A rollback starts the app services of that release's
   manifest, stops the AI reporter if the manifest predates it, and skips migrations.
   A failed first deployment reports that there is no release to restore.

Run `bash deploy/deploy_test.sh` to check SHA validation, manifest checks, step order, rollback,
container label enforcement, the collector config mode, the config hash and the crash-loop check
using simulated deploy commands. With Docker Compose installed, it also checks on the real manifest
that the collector's service hash changes only with its config. CI runs it in the `otel` job.

**Migration rule:** every migration must work with both the new and previous code (add first, use next
deploy, remove later), so rollbacks never break.

### Backups

Two systemd timers run as `deploy`, using the scripts in `deploy/backup/`:

- **Nightly at 02:40 IST**, `pg_backup.sh` runs `pg_dump -Fc` on the `sitecard` database and
  `pg_dumpall --globals-only` for roles, through `docker compose exec` on the last good release.
  It writes both files and a `.sha256` file to `/opt/sitecard/backups/daily/` with a UTC
  timestamp. The first backup of each ISO week is also hard-linked into `weekly/`. Each file is
  then encrypted with age to the backup public key and uploaded with rclone to an S3-compatible
  bucket. Both places keep 7 daily and 4 weekly sets.
- **Sunday at 04:00 IST**, `restore_test.sh` checks the newest local set against its checksums and
  restores it into a throwaway `postgres:16-alpine` container with no network. It checks the
  tables, that `scans` has rows, and that the goose version matches the live database, then logs
  the restore time in seconds.

Both scripts share a lock, log to the journal, and exit non-zero on any failure. If ping URLs are
set, they request the URL on success and `URL/fail` on failure. CI runs the same backup and
restore against a migrated, seeded Postgres, plus `backup_test.sh` for retention and encryption.

**Why Redis and Kafka are not backed up.** Redis holds only cached reports, rate-limit counters,
locks, and live-progress pub/sub. All of it expires within minutes or can be rebuilt from Postgres.
Losing it means some cache misses and reset quotas. Kafka carries scan tasks and results that are
in flight. Postgres is the source of truth: the outbox relay republishes any row not yet marked
published, and the aggregator finishes scans that pass their deadline. Restoring an old Kafka log
would replay stale tasks, so it would do harm, not help.

**VM setup (Tarun, as `ubuntu`)**

1. On the laptop, not the VM, create the backup key pair with age v1.3 or newer:
   `age-keygen -pq -o sitecard-backup.key`. We use a post-quantum key. v1.4 creates one by default,
   and v1.3 needs `-pq`. Store the private key file offline, in a password manager plus one offline
   copy. It never goes on the VM. Note the public key it prints. It starts with `age1pq1` and is
   almost 2,000 characters long.
2. Create a private bucket with an S3-compatible provider. Use an access key scoped to that
   bucket only.
3. Install the tools on the VM. Ubuntu 24.04's apt package is age 1.1.1, which can't encrypt to an
   `age1pq1` key, so install age from its [official release](https://github.com/FiloSottile/age/releases)
   and remove the apt package. `sha256` is the digest GitHub shows for the linux-arm64 file. To use
   another version, change both values.
   ```bash
   sudo apt-get install -y rclone
   bash <<'BASH'
   set -euo pipefail
   version=v1.4.0
   sha256=2d6f8a8c3eb30f365103993601a71fce71e57eeccf6a4c43c42192f899eab436
   dir=$(mktemp -d)
   trap 'rm -rf -- "$dir"' EXIT
   curl -fsSL -o "$dir/age.tar.gz" \
     "https://github.com/FiloSottile/age/releases/download/$version/age-$version-linux-arm64.tar.gz"
   printf '%s  %s\n' "$sha256" "$dir/age.tar.gz" | sha256sum -c -
   tar -xzf "$dir/age.tar.gz" -C "$dir"
   sudo install -o root -g root -m 0755 "$dir/age/age" "$dir/age/age-keygen" /usr/local/bin/
   if dpkg -s age >/dev/null 2>&1; then sudo apt-get remove -y age </dev/null; fi
   BASH
   hash -r
   sudo -u deploy sh -c 'command -v age; age --version'
   ```
   Expect `/usr/local/bin/age` and the version you installed. apt no longer updates age, so repeat
   this step for new releases.
4. Configure the remote as `deploy`, typing the access key directly into the prompts:
   `sudo -u deploy rclone config`. Create a remote named `offsite` of type `s3`. rclone saves it to
   `/home/deploy/.config/rclone/rclone.conf` with mode `0600`. Check it with
   `sudo -u deploy rclone lsd offsite:`.
5. Create the env file from `deploy/backup/backup.env.example`:
   ```bash
   sudo -u deploy install -m 0600 /dev/null /opt/sitecard/env/backup.env
   sudo -u deploy nano /opt/sitecard/env/backup.env
   ```
   Set `AGE_RECIPIENT` to the whole public key, on one line, and `BACKUP_REMOTE` to `offsite:<bucket>/sitecard`.
   For pings, create two checks with a healthchecks-style service: backup with a 1-day period and
   1-hour grace, restore test with a 7-day period and 2-hour grace. Paste the URLs. Leave them
   empty to skip.
6. Copy `deploy/backup/` to `~/sitecard-backup/` on the VM with `scp`, then install it:
   ```bash
   cd ~/sitecard-backup
   sudo install -d -o deploy -g deploy -m 0750 /opt/sitecard/backup
   sudo install -d -o deploy -g deploy -m 0700 /opt/sitecard/backups
   sudo install -o deploy -g deploy -m 0755 pg_backup.sh restore_test.sh /opt/sitecard/backup/
   sudo install -o deploy -g deploy -m 0644 lib.sh /opt/sitecard/backup/
   sudo install -m 0644 sitecard-backup.service sitecard-backup.timer \
     sitecard-restore-test.service sitecard-restore-test.timer /etc/systemd/system/
   sudo systemctl daemon-reload
   ```
   Repeat this step after every change to `deploy/backup/`.
7. Run both once by hand and read the logs:
   ```bash
   sudo systemctl start sitecard-backup.service
   journalctl -u sitecard-backup -n 30 --no-pager
   sudo -u deploy rclone ls offsite:<bucket>/sitecard
   sudo systemctl start sitecard-restore-test.service
   journalctl -u sitecard-restore-test -n 30 --no-pager
   ```
   The remote should list only `.age` files. The restore log ends with `restore test passed`.
8. Enable the timers: `sudo systemctl enable --now sitecard-backup.timer sitecard-restore-test.timer`,
   then check `systemctl list-timers 'sitecard-*'`.

If a deploy adds a migration after the nightly backup, the restore test fails until the next
backup. Run `sudo systemctl start sitecard-backup.service` and test again.

**Restore drill (offsite copy, on the laptop, once a quarter)**

This proves the encrypted offsite copy and the offline key work together. It never touches the VM.

1. Download one set from the bucket, using the provider's console or rclone on the laptop, into
   `drill\daily\`. That's three `.age` files with the same timestamp.
2. Decrypt each file with age v1.3 or newer: `age -d -i sitecard-backup.key -o <name> <name>.age`. Then delete the `.age`
   files.
3. Run the restore test against the folder in Docker. Set `EXPECTED_MIGRATION` to the newest
   number in `internal/db/migrations`:
   ```powershell
   docker run --rm -v /var/run/docker.sock:/var/run/docker.sock -v "${PWD}:/repo" -w /repo `
     -e BACKUP_DIR=/repo/drill -e EXPECTED_MIGRATION=<n> docker:cli `
     sh -c 'apk add -q bash coreutils findutils util-linux && bash deploy/backup/restore_test.sh'
   ```
   It verifies the checksums, restores, and prints `restore_seconds`. Write that number down; it is
   the restore time to plan for.
4. Delete `drill\`. The script also left its lock file and an empty `weekly\` folder there.

**Real recovery (Postgres data lost on the VM)**

1. Stop the app services so nothing writes:
   `cd /opt/sitecard && sudo -u deploy env IMAGE_SHA=<sha> docker compose -p sitecard --env-file /dev/null -f releases/<sha>.yaml stop api worker-fast aggregator ai-reporter worker-browser`.
2. Use the newest local set in `/opt/sitecard/backups/daily/`. If the disk is gone, decrypt an
   offsite set on the laptop as in the drill and copy only the decrypted `.dump` to the VM. The
   private key stays on the laptop.
3. With Postgres running and healthy (a fresh volume gets the `sitecard` role from
   `postgres.env`), restore:
   `sudo -u deploy env IMAGE_SHA=<sha> docker compose -p sitecard --env-file /dev/null -f releases/<sha>.yaml exec -T postgres pg_restore -U sitecard -d sitecard --clean --if-exists --exit-on-error < <file>.dump`.
   The globals file is needed only on a cluster without the `sitecard` role.
4. Run `sudo -u deploy /opt/sitecard/deploy.sh <sha>`. It applies any newer migrations and
   starts the apps.

### Secrets

| Secret | Lives in | Never in |
| --- | --- | --- |
| LLM key (prod) | `/opt/sitecard/env/ai-reporter.env` | git, images, frontend, logs, other containers |
| LLM key (dev) | `.env.local` (gitignored), separate key, low spend limit | git |
| LLM key (CI evals) | CI uses a keyless mock endpoint | CI configuration and logs |
| DB / Redis passwords | per-service env files in `/opt/sitecard/env/` | git |
| VM public IP (`BLOCKED_IPS`) | `api.env`, `worker-fast.env` | git (Cloudflare hides the origin) |
| VM public IP (proxy deny file) | `/opt/sitecard/env/egress-deny.txt` | git |
| Deploy SSH key | GitHub Actions secret | anywhere else |
| Deploy SSH host and pinned host key | GitHub Actions secrets | workflow files |
| Backup age private key | offline: password manager plus one offline copy | the VM, git, CI, any cloud storage |
| Backup bucket access key | `/home/deploy/.config/rclone/rclone.conf` (mode `0600`) | git, env files, logs |
| Backup ping URLs | `/opt/sitecard/env/backup.env` | git, logs |
| OTLP backend endpoint and auth header | `/opt/sitecard/env/otel-collector.env` | git, logs, app containers |

Never paste secrets into an AI chat. Never give an AI tool SSH access to the VM.

### Commands you'll use on the VM

| Need | Command |
| --- | --- |
| What's running | `docker ps --filter label=project=sitecard` |
| Logs of one service | `docker logs --tail=100 -f sitecard-<service>-1` (`api`, `worker-fast`, `aggregator`, `ai-reporter`, `chrome`, `egress-proxy`, `worker-browser`, `otel-collector`, `postgres`, `kafka`, `redis`) |
| Kafka topics | `docker exec -e KAFKA_HEAP_OPTS=-Xmx128m sitecard-kafka-1 /opt/kafka/bin/kafka-topics.sh --bootstrap-server kafka:9092 --list` |
| Consumer lag | `docker exec -e KAFKA_HEAP_OPTS=-Xmx128m sitecard-kafka-1 /opt/kafka/bin/kafka-consumer-groups.sh --bootstrap-server kafka:9092 --describe --all-groups` (`LAG` column per partition) |
| Recent scans | `docker exec sitecard-postgres-1 psql -U sitecard -d sitecard -c 'SELECT id, status, requested_at FROM scans ORDER BY requested_at DESC LIMIT 10'` |
| Run migrations by hand | `cd /opt/sitecard && sudo -u deploy env IMAGE_SHA=<sha> docker compose -p sitecard --env-file /dev/null -f releases/<sha>.yaml run --rm --no-deps --entrypoint /migrate api` |
| Deploy history | `sudo -u deploy cat /opt/sitecard/deploys.log` |
| Roll back | `sudo -u deploy /opt/sitecard/deploy.sh <older-sha>` |
| Resource use | `docker stats --no-stream` |
| Browser isolation proof | `bash ~/prod_isolation_check.sh` |
| Frontend rollback | Vercel → Deployments → previous → Promote |
| Backup and restore-test timers | `systemctl list-timers 'sitecard-*'` |
| Backup logs | `journalctl -u sitecard-backup -u sitecard-restore-test -n 50 --no-pager` |
| Back up now | `sudo systemctl start sitecard-backup.service` |
| Local backups | `sudo -u deploy ls -l /opt/sitecard/backups/daily /opt/sitecard/backups/weekly` |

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
