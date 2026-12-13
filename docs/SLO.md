# Service level objectives

Three targets, each over a rolling 30 days. The **SLOs** row of
[`deploy/grafana/sitecard-dashboard.json`](../deploy/grafana/sitecard-dashboard.json) shows the
current value of each one and how much of its error budget is burned. Nothing alerts on them yet.

| SLO | SLI (good / all) | Target | Error budget |
| --- | --- | --- | --- |
| API availability | Responses that are not 5xx / all responses, on `POST /v1/scans` and `GET /v1/scans/{id}` | 99.5% | 0.5% of responses |
| Scan latency | Scans completed within 60 s of the request / all completed scans | 95% | 5% of completed scans |
| AI report | Reports stored within 45 s of scan completion / all stored reports | 95% | 5% of stored reports |

Error budget burned is the share of bad events divided by the budget. At 100% the SLO is missed.

## How each one is measured

| SLO | Metric | Name in a Prometheus backend |
| --- | --- | --- |
| API availability | `sitecard.http.requests` by `http.route` and `status_class`, counted in the api | `sitecard_http_requests_total` |
| Scan latency | `sitecard.scan.duration`, recorded when the completion commits | `sitecard_scan_duration_seconds_bucket`, `_count` |
| AI report | `sitecard.ai.ready_time`, taken from Postgres timestamps when the report is stored | `sitecard_ai_ready_time_seconds_bucket`, `_count` |

60 s and 45 s are bucket boundaries in those histograms, so both ratios are exact. If you change a
target time, add a matching bucket in the code first.

## What counts

- **4xx responses are good.** That includes rate-limited requests (429) and unknown scan IDs (404).
  A handler that panics counts as 5xx.
- **Completed scans** are `done`, `partial` and `failed`, including scans ended by their deadline.
- **Cached and coalesced submissions** start no new scan, so they don't count towards scan latency.
- **Every report source counts:** `llm`, `fallback` and `cache`.

## What these numbers can't show

- **The api being down.** Availability is counted inside the api, so requests that never reach it
  are missing. An outside uptime check would cover that.
- **Scans cut short.** A deadline ends every scan after 30 s, or 50 s with browser checks, so scan
  latency mostly catches a stalled pipeline. Scans that lost checks show up in the dashboard's
  error rate panel as partial or failed.
- **Reports that were never stored.** Look for them in dead-lettered messages and consumer lag.
- **Days the backend no longer keeps.** With 14 days of retention, a 30-day panel covers 14 days.
- **Events right after a first start.** Prometheus measures growth between samples. The counters
  start at zero to avoid losing the first event, but a histogram can't, so its first minute after a
  restart can be missed.

Run one instance of each service. Two instances would write to the same series, and the backend
would read the mix as counter resets. Give each one a `service.instance.id` before scaling out.
