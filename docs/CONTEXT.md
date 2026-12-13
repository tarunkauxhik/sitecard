# Sitecard: context

Everything a new person or AI tool needs to continue this project without any earlier chat.
Read once at the start; keep it up to date when environments or big decisions change.

---

## What and why

- **Sitecard:** paste any website, get a security/SSL/DNS/tech/performance report in ~30 s with an
  AI-ranked fix list. Public web app + REST API. Details: `PLAN.md`.
- **Owner:** Tarun (GitHub `tarunkauxhik`), recent graduate looking for a backend job.
- **Purpose:** learn and show senior-level skills: event-driven architecture (Kafka), microservices,
  caching, security, observability, AI with guardrails. Must be explainable in interviews.
- **Working style:** AI tools write the code; Tarun reviews, tests, merges, and does all VM/DNS/secrets
  work. Keep everything clean, minimal and fast to ship. No hard deadlines; steps in order.
- **Language for docs and replies:** short, plain English. No AI-slop wording.

---

## Environments

| Where | What | Details |
| --- | --- | --- |
| Laptop | Development | Windows 11 x64, PowerShell, VS Code. Repo at `C:\Users\tarun\projects\siteCard`. Go 1.27, air 1.67, Node 24, npm 11, Git, Docker Desktop, Task. No WSL setup (Docker Desktop uses it internally). |
| AI tools | Coding | Claude Code, Codex, Cursor, Kilo Code (apps / VS Code extensions). All read `AGENTS.md`. codebase-memory MCP enabled per tool. |
| GitHub | Code + CI | `github.com/tarunkauxhik/sitecard`, public. CI on GitHub Actions, arm64 runners. CI builds seven images and deploys after checks pass on every merge to `main`. The VM pulls the public GHCR packages `sitecard-api`, `sitecard-worker-fast`, `sitecard-aggregator`, `sitecard-ai-reporter`, `sitecard-egress-proxy`, `sitecard-chrome` and `sitecard-worker-browser` anonymously. |
| VM | Backend production | Oracle Cloud Always Free, Ubuntu, **aarch64 (ARM)**, 2 CPU, 11 GiB RAM (~9 GiB free), 2 GiB swap, ~68 GB disk free. Docker 29.8, Compose v5.6, nginx 1.24. Hostname `tarun-vcn`, admin user `ubuntu`. |
| Vercel | Frontend production | Next.js app, preview deploy per PR (set up in a later step). |
| Cloudflare | DNS, CDN, protection | Proxies `api.viratkohli.tech` with Full (strict) TLS and an Origin Certificate. |
| Domain | Public URL | `viratkohli.tech`. The Step 0 API is live at `https://api.viratkohli.tech/healthz` and returns `ok`. |
| LLM API | AI reporter | Endpoint settings live in the reporter's gitignored `.env.local` locally and in `/opt/sitecard/env/ai-reporter.env` on the VM. |

---

## The VM is shared: rules

Other projects already run on this VM. Sitecard must never break them.

**Already in use (do not touch):**

| Port / service | What |
| --- | --- |
| 80, 443 | nginx serves `multimodal-rag` and `sitecard-api` |
| 22 | SSH |
| 127.0.0.1:3000 | a Next.js server |
| 127.0.0.1:3001 | a Node server |
| 127.0.0.1:8000 | a uvicorn (Python) app |
| 127.0.0.1:6333 | Qdrant (Docker) |
| 127.0.0.1:46487 | `hermes` |
| 127.0.0.1:3389 / [::1]:3350 | xrdp remote desktop |
| 127.0.0.1:631 | cups |

**Sitecard rules on the VM**
- Lives in `/opt/sitecard`, Docker Compose project name `sitecard`, owned by user `deploy`.
- The production manifest runs `api`, `worker-fast`, `aggregator`, `ai-reporter`, `chrome`, `egress-proxy`, `worker-browser`,
  `otel-collector`, `postgres`, `kafka` and `redis` from `deploy/compose.prod.yaml`. Only the API publishes a port
  (`127.0.0.1:8090`). The app containers share an `internal: true` network. The `api`, `worker-fast`
  and `ai-reporter` also join `egress`. The browser stack uses its own internal networks: `browser`
  (Chrome and the proxy), `cdp` (Chrome and the worker) and `worker-kafka` (Kafka and the worker),
  each with an isolated gateway. Kafka's `BROWSER` listener on `kafka:29092` is bound to Kafka's
  `worker-kafka` address. `worker-otel` links only `worker-browser` and `otel-collector`. The
  collector also joins `internal` and `egress` to export to the OTLP backend. Memory limits add up
  to about 4.03 GB, just over the ~4 GB budget (Chrome 1.2 GB, Kafka 1 GB, Postgres 512 MB,
  `worker-browser` and Redis 256 MB each, `ai-reporter` 192 MB, the rest including
  `otel-collector` 128 MB each).
  Set CPU and memory limits on every new container.
- Secrets live in `/opt/sitecard/env/<service>.env` (owner `deploy`, mode 600), never in git. The
  VM public IP is kept out of git too (it is in `BLOCKED_IPS` in those files) because Cloudflare
  hides the origin.
- Tarun's laptop key for the `ubuntu` login is `C:\Users\tarun\.ssh\oracle_vm.key`. After each
  change to `deploy/deploy.sh`, Tarun copies it to `/opt/sitecard/deploy.sh` by hand, with owner
  `deploy` and mode `0755`.
- Own Docker networks only. Docker cleanup always filters by label `project=sitecard`.
- Sitecard's nginx config is `/etc/nginx/sites-available/sitecard-api`. It includes
  `/etc/nginx/snippets/cloudflare-allow.conf` to allow Cloudflare IPs and deny all other traffic.
  Run `sudo nginx -t` before every reload. Certificate paths and nginx limits are in
  `PLAYBOOK.md` section 6.
- The browser worker can reach the internet only through the egress proxy, which also blocks
  private IPs and the VM's own public IP, so scanned pages can't reach other projects. The VM public
  IP for the proxy lives in `/opt/sitecard/env/egress-deny.txt` (owner `deploy`, group `65532`,
  mode `0640`), mounted read-only. `deploy/prod_isolation_check.sh` proves the boundary on the
  running containers. Browser scans are on (`BROWSER_SCANS_ENABLED=true`). `PLAYBOOK.md` section 6
  has the steps to turn them off.
- AI tools never get SSH access to the VM. Tarun runs every VM command.

---

## Security in one screen

- **SSRF** is the main risk: users submit URLs and pages run in a real browser. Defence: IP check at
  connect time on every hop, egress proxy for the browser, isolated Docker networks.
- **Secrets:** The local LLM key lives in `services/ai-reporter/.env.local` (gitignored).
  The LLM is on in production (`LLM_ENABLED=true`). With the switch off, the reporter stores standard
  recommendations and makes no endpoint call. Tarun types the production key directly into nano as
  `deploy`. Only the reporter receives its VM env file. `PLAYBOOK.md` section 6 has the steps to turn
  it off fast.
  CI runs mock evals without a key. Gitleaks and GitHub push protection check committed files.
  Never paste secrets into AI chats.
- **Abuse:** per-IP / per-key / per-target rate limits, Turnstile on spikes, passive checks only.
- **Data:** query strings stripped from submitted URLs; aggregate-only publishing of India findings;
  serious issues disclosed privately (CERT-In for government sites).
- Full threat table: `PLAN.md` section 6.

---

## Architecture in one paragraph

Browser → `api` (Go) validates the URL, checks cache and coalescing (Redis), saves the scan + outbox row
(Postgres) and publishes tasks to Kafka. `worker-fast` (Go: headers, DNS/TLS, tech) and
`worker-browser` (TypeScript: Lighthouse, screenshots, via egress proxy) consume tasks and publish
results. `aggregator` (Go) saves results idempotently, streams progress (Redis pub/sub → SSE), and
completes the scan. `ai-reporter` (TypeScript) turns findings into a validated fix list. Diagrams:
`PLAN.md` section 5.

---

## Decision history

| Decision | Why |
| --- | --- |
| Project idea: website health scanner | Real users without an audience, maps to known system design problems |
| Name "Sitecard" (was "SiteScope") | SiteScope is an existing commercial product |
| Kafka for events (was Redis Streams briefly) | Industry standard, better interview story; VM has room for one broker |
| 5 services, not 9 | Shared 2-core VM; minimal but complete |
| Native Windows, no WSL | Existing tools and logins keep working; only databases run in Docker |
| npm, no pnpm, no global installs | Minimal; npm already installed |
| Task instead of make | Same commands on Windows, CI and VM |
| Frontend on Vercel, backend on VM | Saves VM memory; free previews and web metrics |
| Self-hosted Postgres + Redis | No extra accounts; explainable; limits + backups |
| No Typesense, no GraphQL, no Kubernetes | Not needed at this scale; each "no" is documented |
| Steps without dates | Ship as fast as possible, in order |

ADRs with full reasoning: `docs/adr/`.

---

## Where things are

| File | Purpose |
| --- | --- |
| `AGENTS.md` | Rules every AI tool follows |
| `CLAUDE.md` | Makes Claude Code read `AGENTS.md` |
| `docs/CONTEXT.md` | This file |
| `docs/PLAN.md` | What we build: architecture, contracts, security, design, build steps |
| `docs/PLAYBOOK.md` | How we work: sessions, daily loop, deploy, VM, incidents |
| `docs/STATUS.md` | Where we are now and what's next |
| `docs/adr/` | Decision records |
