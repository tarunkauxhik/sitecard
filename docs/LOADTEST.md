# Load test

How many scans per minute one instance of each service can handle, and what gives out first.
`task loadtest` runs it on a laptop against a local container. It never touches production or any
real website.

<!-- results:start -->

## Results, 2026-12-14 (incomplete run)

**The run was stopped early.** A full `task loadtest` ran for 22 minutes at commit `d89a3f9` and
was cut during the first ramp. The 500 ms target and browser numbers below come from an earlier
smoke run with 15-second steps, taken before that commit. Treat those as a first look.

| Scenario | State | Source |
| --- | --- | --- |
| Steady, 30 scans/min for 5 min | finished | full run |
| Burst on one URL | finished, request latency not saved | full run, plus latency from the smoke run |
| Ramp, instant target | steps finished, **5-minute confirmation cut at 103 s** | full run |
| Ramp, 500 ms target | **not run in full** | smoke run, 15 s steps |
| Browser scans | **not run in full** | smoke run, 5 scans |

### Highest rate that kept up

| | Instant target | 500 ms target (smoke run) |
| --- | --- | --- |
| **Highest rate that kept up** | **1,800 scans/min** | **120 scans/min** |
| Held for | 120 s (5 min not confirmed) | 15 s only |
| Scans done | 3,601 of 3,601 | 31 of 31 |
| Completion p50 / p95 | 2.24 s / 2.87 s | 1.36 s / 1.74 s |
| Lowest rate that fell behind | 1,920/min | 240/min |
| What happened there | p95 of the last 30 s reached 5.6 s (limit 5 s). All 1,921 scans still finished | p95 reached 13.1 s. All 52 submitted scans finished, and k6 skipped 9 |

"Kept up" means at least 99% of scans done and a p95 of at most 5 s over the last 30 s. No rate in
this run was high enough to lose scans, so the point where scans start to fail is unknown.

### Where it slows down

**Instant target: between the outbox and Kafka.** At 1,920 scans/min the median scan spent 4.30 s
waiting for the outbox relay, 0.72 s from there to its first stored result, and 0.01 s after that.
The relay publishes one row at a time and waits for Kafka to acknowledge each one. During the last
hold at 1,800/min, two CPU samples showed Kafka at 100% and 104% of one core, which is its limit.
Postgres showed 98% and 110% of its one core, but the query that saved these results was running on
it at the time, so that reading is too high and Postgres is not ruled out. The api, worker-fast and
aggregator stayed below 60% of their limits, and consumer lag was small (16 fast tasks, 110 results).

**500 ms target: worker-fast.** It handles one task at a time, so a site that takes half a second
limits it to roughly 120 scans/min. At 240/min the median scan waited 5.22 s between Kafka and its
first result while the relay took 0.26 s, and 21 tasks queued up. This is the more realistic
number: real sites are slow, and the worker spends that time waiting, not using CPU.

### Steady load, 30 scans/min for 5 minutes

| Done | Completion p50 | p95 | max |
| --- | --- | --- | --- |
| 150 of 150 | 0.31 s | 0.53 s | 0.60 s |

### Burst on one URL

| Part | Run | Requests | New scans | Submit p50 | Submit p95 | Errors |
| --- | --- | --- | --- | --- | --- | --- |
| 200 clients at once, then cached requests | full, 500 ms target | not saved | 1 | not saved | not saved | not saved |
| 200 clients at once | smoke, instant target | 200 | **2** | 511 ms | 593 ms | 0 |
| Cached, 500 requests/s for 30 s | smoke, instant target | 15,001 | 0 | 18 ms | 72 ms | 0 |

The smoke run's 200 clients missed the 500 ms submit target, and made two scans instead of one. See
"Known race" below.

### Browser scans, one at a time (smoke run)

| Done | Completion p50 | p95 | max |
| --- | --- | --- | --- |
| 5 of 5 | 12.3 s | 14.1 s | 14.5 s |

Chrome runs one scan at a time, so this points to about 5 browser scans per minute.

### Every ramp step

Instant target, full run. "To Kafka" is the median wait for the outbox relay in the last 30 s.

| Scans/min | Held | Done | p50 | p95 | Last 30 s p95 | To Kafka | Result |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 60 | 60 s | 60 of 60 | 0.32 s | 0.54 s | 0.52 s | 0.28 s | kept up |
| 120 | 60 s | 121 of 121 | 0.35 s | 0.56 s | 0.55 s | 0.29 s | kept up |
| 240 | 60 s | 240 of 240 | 0.36 s | 0.58 s | 0.58 s | 0.28 s | kept up |
| 480 | 60 s | 480 of 480 | 0.45 s | 0.63 s | 0.65 s | 0.33 s | kept up |
| 960 | 60 s | 961 of 961 | 0.70 s | 1.62 s | 1.71 s | 0.47 s | kept up |
| 1,920 | 60 s | 1,921 of 1,921 | 3.61 s | 5.52 s | 5.62 s | 4.30 s | fell behind |
| 1,440 | 120 s | 2,880 of 2,880 | 0.98 s | 1.48 s | 1.66 s | 0.59 s | kept up |
| 1,680 | 120 s | 3,361 of 3,361 | 1.36 s | 2.14 s | 2.08 s | 0.78 s | kept up |
| 1,800 | 120 s | 3,601 of 3,601 | 2.24 s | 2.87 s | 3.16 s | 1.69 s | kept up |
| 1,800 | cut at 103 s | 3,031 done, 73 in progress | 2.02 s | 2.57 s | 2.59 s | 1.60 s | stopped early |

500 ms target, smoke run:

| Scans/min | Held | Done | p50 | p95 | Submit p95 | Result |
| --- | --- | --- | --- | --- | --- | --- |
| 60 | 15 s | 16 of 16 | 0.79 s | 1.01 s | 14 ms | kept up |
| 120 | 15 s | 31 of 31 | 1.36 s | 1.74 s | 9 ms | kept up |
| 240 | 15 s | 52 of 52, 9 not sent | 6.15 s | 13.1 s | 14 ms | fell behind |

### Machine

| | |
| --- | --- |
| CPU | AMD Ryzen 5 5600H, 12 threads |
| Memory | 15.4 GiB, 7.5 GiB available to Docker |
| OS | Windows 11 Home (x64) |
| Docker | 29.9.1, linux/x86_64 |
| api, worker-fast, aggregator | 0.5 CPU and 128 MB each, one instance (same limits as production) |
| Postgres / Kafka / Redis | 1 CPU, 512 MB / 1 CPU, 1 GB / 0.5 CPU, 256 MB (same limits as production) |

<!-- results:end -->

## What these numbers can't show

- **Production capacity.** The VM has ARM cores and other projects on it. The laptop also ran k6.
- **Real websites.** The target is one hop away with a tiny page and no DNS or network delay. The
  500 ms target only delays the page itself, and real sites vary far more.
- **What visitors can trigger.** Production allows 300 scans per hour in total. The test raises the
  rate limits.
- **Everything else.** The AI reporter, telemetry, nginx and Cloudflare are not in the test.

## Known race

One URL should have one active scan, and it does. But if a scan finishes while a duplicate request
is still being handled, that request can start a second one: it missed the cache, and by the time it
claims the URL the first scan is gone. With 200 clients at once, requests take about 500 ms and a
scan of the instant target takes about 400 ms. Three of six repeats of that burst made extra scans.
The same burst on the 500 ms target made one scan in all six. The burst scenario uses the 500 ms
target for this reason. Checking the cache again after claiming the URL should close the gap. That
is not done yet.

## How it works

- [`loadtest/compose.yaml`](../loadtest/compose.yaml) runs the stack as its own Compose project,
  `sitecard-loadtest`, with its own volumes. No ports are published and no network reaches the
  internet. The target is an nginx container that returns the same page for every path.
- The images use the Go build tag `loadtest`. It allows one private hostname through netguard and
  reads rate limits from the environment. Production builds ignore both
  ([SECURITY.md](SECURITY.md)).
- [`loadtest/scan.js`](../loadtest/scan.js) holds the k6 scenarios. Every scan gets its own URL path
  to avoid the cache. Thresholds: submit p95 under 500 ms, 99% of submissions accepted, completion
  p95 under 60 s, and 99% of scans `done`. The last one matters because a deadline closes every fast
  scan after 30 s, so a time limit alone would always pass.
- [`loadtest/run.mjs`](../loadtest/run.mjs) doubles the rate until a step falls behind, narrows the
  gap to 10%, and then holds the best rate for five minutes. Latency comes from Postgres timestamps.

`task loadtest` takes about an hour and replaces the results above. `task loadtest -- --smoke` takes
about 7 minutes and only prints them. Results are saved when the run ends, so a stopped run loses
them. If you stop one, remove what is left with
`docker compose -p sitecard-loadtest down -v --remove-orphans`.
