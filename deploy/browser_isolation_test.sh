#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
export MSYS_NO_PATHCONV=1
project="sitecard-browser-test-$$"
build=--build
if [[ ${1:-} == --prebuilt ]]; then
  # Compose uses the project and service names for images without an explicit tag.
  project=sitecard-ci
  docker image inspect "$project-egress-proxy" "$project-chrome" "$project-worker-browser" >/dev/null
  build=--no-build
fi
override=$(mktemp)
compose_override=$override
if command -v cygpath >/dev/null; then
  compose_override=$(cygpath -m "$override")
fi
compose=(docker compose --profile browser -p "$project" -f compose.yaml -f "$compose_override")
cleanup() {
  local status=$?
  if (( status != 0 )); then "${compose[@]}" logs --tail 60 chrome worker-browser egress-proxy >&2 || true; fi
  "${compose[@]}" down --volumes >/dev/null 2>&1 || true
  rm -f -- "$override"
}
trap cleanup EXIT

# Keep the test independent of an existing local Sitecard stack.
cat >"$override" <<'YAML'
services:
  kafka:
    ports: !reset []
  postgres:
    ports: !reset []
  redis:
    ports: !reset []
  api-fixture:
    image: busybox:1.37.0
    command: [httpd, -f, -p, '8090']
YAML
"${compose[@]}" up --detach "$build" --wait --wait-timeout 180 worker-browser postgres redis api-fixture

ip_on() {
  docker inspect --format "{{(index .NetworkSettings.Networks \"${project}_$2\").IPAddress}}" \
    "$("${compose[@]}" ps -q "$1")"
}
[[ -z $(docker port "$("${compose[@]}" ps -q chrome)") ]]
[[ $(docker network inspect --format '{{.Internal}} {{len .Containers}}' "${project}_cdp") == 'true 2' ]]

postgres=$(ip_on postgres default)
redis=$(ip_on redis default)
kafka=$(ip_on kafka worker-kafka)
api=$(ip_on api-fixture default)
chrome_browser=$(ip_on chrome browser)
"${compose[@]}" exec -T chrome node --input-type=module - "$postgres" "$redis" "$kafka" "$api" "$chrome_browser" <<'JS'
import assert from 'node:assert/strict';
import { lookup } from 'node:dns/promises';
import { createConnection } from 'node:net';

function connect(host, port) {
  return new Promise((resolve, reject) => {
    const socket = createConnection({ host, port, timeout: 2000 });
    socket.once('error', reject);
    socket.once('timeout', () => socket.destroy(new Error('connect timed out')));
    socket.once('connect', () => { socket.destroy(); resolve(); });
  });
}
const [postgres, redis, kafka, api, browser] = process.argv.slice(2);
await connect('egress-proxy', 4750);
await Promise.all(['postgres', 'redis', 'kafka', 'api-fixture', 'example.com'].map((host) => assert.rejects(lookup(host))));
await Promise.all([[postgres, 5432], [redis, 6379], [kafka, 29092], [api, 8090], [browser, 9222],
  ['127.0.0.1', 9222], ['169.254.169.254', 80], ['1.1.1.1', 443]].map(([host, port]) =>
  assert.rejects(connect(host, port), `Chrome can reach ${host}:${port}`)));
JS

# A live loopback listener makes a mistaken Chromium proxy bypass observable.
"${compose[@]}" exec -d chrome timeout 90 node -e \
  'require("node:http").createServer((_, res) => res.end("loopback canary")).listen(80, "127.0.0.1")'
"${compose[@]}" exec -T chrome node -e \
  'fetch("http://127.0.0.1", { signal: AbortSignal.timeout(3000) }).then(async r => { if (await r.text() !== "loopback canary") process.exit(1); })'

"${compose[@]}" exec -T worker-browser node --input-type=module - "$postgres" "$kafka" <<'JS'
import assert from 'node:assert/strict';
import { lookup } from 'node:dns/promises';
import { createConnection } from 'node:net';
import { connectBrowser } from './src/cdp.ts';

await assert.rejects(lookup('example.com'));
await assert.rejects(lookup('egress-proxy'));
await assert.rejects(new Promise((resolve, reject) => {
  const socket = createConnection({ host: '1.1.1.1', port: 443, timeout: 2000 });
  socket.once('error', reject);
  socket.once('timeout', () => socket.destroy(new Error('connect timed out')));
  socket.once('connect', () => { socket.destroy(); resolve(); });
}), 'worker-browser can reach the internet');
const browser = await connectBrowser();
try {
  await assert.rejects(connectBrowser(), 'CDP accepted a second client');
  const page = await browser.newPage();
  const response = await page.goto('https://example.com/', { timeout: 10_000 });
  assert.equal(response?.status(), 200);
  assert.equal(await page.title(), 'Example Domain');
  const [postgres, kafka] = process.argv.slice(2);
  for (const host of ['127.0.0.1', '169.254.169.254', 'postgres', 'kafka', postgres, kafka]) {
    const response = await page.goto(`http://${host}/`, { timeout: 2500 }).catch(() => null);
    assert.ok(!response?.ok(), `Chrome reached ${host}`);
  }
} finally {
  await browser.disconnect();
}
console.log('Chrome loads example.com through Smokescreen and cannot reach private targets');
JS

# Publish from the worker network, then verify both results from the isolated broker.
"${compose[@]}" exec -T worker-browser node --input-type=module <<'JS'
import { KafkaJS } from '@confluentinc/kafka-javascript';

const scan_id = '9d096adb-1c87-43d6-a347-3ae1bb96beed';
const kafka = new KafkaJS.Kafka({ kafkaJS: { brokers: ['kafka:29092'], connectionTimeout: 5000 } });
const producer = kafka.producer({ 'message.timeout.ms': 5000 });
await producer.connect();
try {
  const task = { version: 1, scan_id, kind: 'browser', url: 'https://example.com/',
    deadline: new Date(Date.now() + 30_000).toISOString(), attempt: 1 };
  await producer.send({ topic: 'scan.tasks.browser', messages: [{ key: scan_id, value: JSON.stringify(task) }] });
} finally {
  await producer.disconnect();
}
JS

"${compose[@]}" exec -T -e KAFKA_HEAP_OPTS='-Xms32m -Xmx128m' kafka \
  /opt/kafka/bin/kafka-console-consumer.sh --bootstrap-server 127.0.0.1:9092 --topic scan.results \
    --from-beginning --max-messages 2 --timeout-ms 45000 |
  "${compose[@]}" exec -T worker-browser node --input-type=module -e '
    import assert from "node:assert/strict";
    import { readFileSync } from "node:fs";
    import { assertResult } from "./src/contracts.ts";
    import { mapScreenshot } from "./src/findings.ts";
    const results = readFileSync(0, "utf8").trim().split("\n").map(JSON.parse);
    assert.deepEqual(results.map(r => r.check), ["perf", "screenshot"]);
    for (const result of results) {
      assertResult(result);
      assert.equal(result.scan_id, "9d096adb-1c87-43d6-a347-3ae1bb96beed");
      assert.equal(result.status, "ok");
    }
    assert.equal(results[0].findings.length, 6);
    assert.equal(results[1].findings.length, 1);
    const screenshot = results[1].findings[0];
    assert.equal(screenshot.id, "screenshot.jpeg");
    assert.equal(mapScreenshot(screenshot.evidence).id, "screenshot.jpeg");
    console.log("Browser task produced valid perf and screenshot results");
  '

"${compose[@]}" exec -T worker-browser node --input-type=module <<'JS'
import assert from 'node:assert/strict';
import { once } from 'node:events';
import { connectBrowser } from './src/cdp.ts';

const started = performance.now();
const browser = await connectBrowser();
await once(browser, 'disconnected', { signal: AbortSignal.timeout(27_000) });
const lifetime = performance.now() - started;
assert.ok(lifetime >= 24_000 && lifetime < 27_000, `Unexpected Chrome lifetime: ${lifetime} ms`);
JS
"${compose[@]}" exec -T chrome node --input-type=module -e '
  import assert from "node:assert/strict";
  import { readdirSync } from "node:fs";
  assert.deepEqual(readdirSync("/tmp").filter(name => name.startsWith("chrome-")), []);
  console.log("Chrome watchdog closed the CDP session and removed the scan profile");
'
