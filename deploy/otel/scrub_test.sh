#!/usr/bin/env bash
# Proves deploy/otel/collector.yaml with the pinned collector image: the config must validate,
# and the scrub processor must remove IP addresses and query strings from spans, span events,
# resources and metric data points before anything is exported. The config is mounted as a single
# file like Compose does in production, with the modes deploy.sh leaves it under umask 077.
set -euo pipefail

image=otel/opentelemetry-collector-contrib:0.166.0@sha256:3e18fe04181de50bdd72e23ad4a4d6214b54351e63d496f1c58127cc4541ad7f
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
out=$(mktemp -d)
chmod 0777 "$out"
cfg=$(mktemp -d)
(umask 077 && cp -- "$here/collector.yaml" "$here/scrub-test.yaml" "$cfg/")
name=sitecard-otel-scrub-test-$$
# Git Bash on Windows needs native paths for bind mounts; Linux uses the paths as they are.
if pwd -W >/dev/null 2>&1; then
  export MSYS_NO_PATHCONV=1
  out_mount=$(cd -- "$out" && pwd -W)
  cfg_mount=$(cd -- "$cfg" && pwd -W)
  linux=
else
  out_mount=$out
  cfg_mount=$cfg
  linux=1
fi
trap 'docker rm -f "$name" >/dev/null 2>&1 || true; rm -rf -- "$out" "$cfg"' EXIT

env=(-e OTLP_BACKEND_ENDPOINT=https://otlp.example.com -e 'OTLP_BACKEND_AUTHORIZATION=Basic placeholder')
config=(-v "$cfg_mount/collector.yaml:/etc/otelcol-contrib/config.yaml:ro")

# The collector runs as a non-root user, so it cannot read the 0600 file umask 077 produces.
# Docker Desktop ignores file modes on Windows bind mounts, so this runs on Linux only.
if [[ -n $linux ]]; then
  if docker run --rm "${env[@]}" "${config[@]}" "$image" validate --config=/etc/otelcol-contrib/config.yaml \
      >"$out/denied.log" 2>&1; then
    printf 'FAIL the collector read a 0600 config, so this test no longer checks file modes\n'
    exit 1
  fi
  grep -q 'permission denied' "$out/denied.log" || { cat "$out/denied.log"; exit 1; }
  printf 'PASS the collector cannot read a 0600 config\n'
fi
# What deploy.sh does before starting the collector.
chmod 0644 "$cfg/collector.yaml" "$cfg/scrub-test.yaml"

docker run --rm "${env[@]}" "${config[@]}" "$image" validate --config=/etc/otelcol-contrib/config.yaml
printf 'PASS collector.yaml validates\n'

docker run -d --name "$name" "${env[@]}" "${config[@]}" -v "$cfg_mount/scrub-test.yaml:/etc/sitecard-otel/scrub-test.yaml:ro" \
  -v "$out_mount:/out" -p 127.0.0.1::4318 "$image" \
  --config=/etc/otelcol-contrib/config.yaml --config=/etc/sitecard-otel/scrub-test.yaml >/dev/null
port=$(docker port "$name" 4318/tcp | head -n 1 | sed 's/.*://')

traces='{"resourceSpans":[{"resource":{"attributes":[
  {"key":"service.name","value":{"stringValue":"scrub-test"}},
  {"key":"host.ip","value":{"stringValue":"198.51.100.4"}}]},
 "scopeSpans":[{"spans":[{"traceId":"4bf92f3577b34da6a3ce929d0e0e4736","spanId":"00f067aa0ba902b7",
  "name":"GET /v1/scans?token=span-name-secret","kind":2,"startTimeUnixNano":"1","endTimeUnixNano":"2",
  "attributes":[
   {"key":"client.address","value":{"stringValue":"203.0.113.7"}},
   {"key":"url.full","value":{"stringValue":"https://example.com/a?token=query-secret"}},
   {"key":"url.query","value":{"stringValue":"token=other-secret"}},
   {"key":"note","value":{"stringValue":"from 192.0.2.55, 2001:db8::1 and 2001:0db8:0000:0000:0000:0000:0000:0002"}},
   {"key":"sitecard.scan_id","value":{"stringValue":"kept-scan-id"}}],
  "events":[{"name":"retry","timeUnixNano":"1","attributes":[{"key":"detail","value":{"stringValue":"peer 192.0.2.66"}}]}]}]}]}]}'
metrics='{"resourceMetrics":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"scrub-test"}}]},
 "scopeMetrics":[{"metrics":[{"name":"sitecard.scrub_test","gauge":{"dataPoints":[{"asInt":"1","timeUnixNano":"1","attributes":[
  {"key":"check","value":{"stringValue":"kept-check"}},
  {"key":"server.address","value":{"stringValue":"10.0.0.9"}},
  {"key":"detail","value":{"stringValue":"https://example.com/?q=metric-secret from 198.51.100.77"}}]}]}}]}]}]}'

post() {
  curl --silent --fail --noproxy '*' --max-time 5 -H 'Content-Type: application/json' \
    --data "$2" "http://127.0.0.1:$port/v1/$1" >/dev/null
}
for _ in $(seq 1 30); do
  post traces "$traces" && break
  sleep 1
done
post traces "$traces"
post metrics "$metrics"

# The batch processor flushes every 5 s.
for _ in $(seq 1 30); do
  if grep -q kept-scan-id "$out/telemetry.json" 2>/dev/null && grep -q kept-check "$out/telemetry.json"; then
    break
  fi
  sleep 1
done

fail=0
for want in kept-scan-id kept-check '\[ip\]' 'GET /v1/scans'; do
  if grep -q -- "$want" "$out/telemetry.json" 2>/dev/null; then
    printf 'PASS output keeps %s\n' "$want"
  else
    printf 'FAIL output is missing %s\n' "$want"
    fail=1
  fi
done
for leak in 198.51.100.4 203.0.113.7 192.0.2.55 192.0.2.66 10.0.0.9 198.51.100.77 2001:db8::1 2001:0db8 \
    span-name-secret query-secret other-secret metric-secret client.address server.address host.ip url.query; do
  if grep -q -- "$leak" "$out/telemetry.json"; then
    printf 'FAIL output contains %s\n' "$leak"
    fail=1
  else
    printf 'PASS output drops %s\n' "$leak"
  fi
done
if [[ $fail != 0 ]]; then
  docker logs "$name" 2>&1 | tail -n 20
fi
exit "$fail"
