#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
export MSYS_NO_PATHCONV=1
project="sitecard-egress-test-$$"
build=--build
if [[ ${1:-} == --prebuilt ]]; then
  # Compose uses the project and service names for images without an explicit tag.
  project=sitecard-ci
  docker image inspect "$project-egress-proxy" >/dev/null
  build=--no-build
fi
scratch=$(mktemp -d)
compose_scratch=$scratch
if command -v cygpath >/dev/null; then
  compose_scratch=$(cygpath -m "$scratch")
fi
export EGRESS_EXTRA_DENY_FILE="$compose_scratch/deny.txt"
compose=(docker compose -p "$project" -f compose.yaml -f "$compose_scratch/compose.yaml")
fixture="$project-fixture"
fixture_net="$project-fixtures"

cleanup() {
  docker rm -f "$fixture" >/dev/null 2>&1 || true
  docker network rm "$fixture_net" >/dev/null 2>&1 || true
  "${compose[@]}" down --rmi local >/dev/null 2>&1 || true
  rm -f -- "$scratch/compose.yaml" "$scratch/deny.txt"
  rmdir -- "$scratch"
}
trap cleanup EXIT

# Use a globally routable address to exercise the mounted policy independently of built-in rules.
printf '1.1.1.1/32\n' >"$scratch/deny.txt"
chmod 644 "$scratch/deny.txt"
cat >"$scratch/compose.yaml" <<'YAML'
services:
  egress-proxy:
    extra_hosts:
      - loopback.egress.test=127.0.0.1
      - mixed.egress.test=93.184.216.34
      - mixed.egress.test=127.0.0.1
YAML

"${compose[@]}" up -d "$build" egress-proxy
proxy_id=$("${compose[@]}" ps -q egress-proxy)
if [[ -z "$proxy_id" || $(docker port "$proxy_id") != "" ]]; then
  echo "The proxy must run without published ports" >&2
  exit 1
fi
proxy_hosts=$(docker cp "$proxy_id:/etc/hosts" - | tar -xO)
grep -Eq '^93\.184\.216\.34[[:space:]]+mixed\.egress\.test$' <<<"$proxy_hosts"
grep -Eq '^127\.0\.0\.1[[:space:]]+mixed\.egress\.test$' <<<"$proxy_hosts"

gateway() {
  docker network inspect --format '{{(index .IPAM.Config 0).Gateway}}' "$1"
}

browser_net="${project}_browser"
[[ $(docker network inspect --format '{{.Internal}}' "$browser_net") == true ]]
uplink_gateway=$(gateway "${project}_egress")
host_gateway=$(gateway bridge)
[[ -n "$uplink_gateway" && -n "$host_gateway" ]]

# Put live listeners with the app's service names and ports on a separate network.
docker network create --label project=sitecard "$fixture_net" >/dev/null
docker run -d --name "$fixture" --network "$fixture_net" \
  --network-alias postgres --network-alias redis --network-alias kafka --network-alias api \
  busybox:1.37.0 sh -ec '
    mkdir /www
    echo ready >/www/healthz
    for port in 5432 6379 9092; do httpd -p "$port" -h /www; done
    exec httpd -f -p 8090 -h /www
  ' >/dev/null
fixture_ip=$(docker inspect --format '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$fixture")
[[ -n "$fixture_ip" ]]
for service in postgres:5432 redis:6379 kafka:9092 api:8090; do
  docker exec "$fixture" wget -T 3 -q -O /dev/null "http://$service/healthz"
done

if ! docker run --rm -i --network "$browser_net" --entrypoint sh curlimages/curl:8.17.0 \
  -eu -s -- "$uplink_gateway" "$host_gateway" "$fixture_ip" <<'SH'
proxy=http://egress-proxy:4750

fail() {
  echo "$*" >&2
  exit 1
}

proxied() {
  curl --silent --show-error --output /dev/null --connect-timeout 5 --max-time 15 \
    --noproxy '' --proxy "$proxy" "$@"
}

denied() {
  url=$1
  shift
  case "$url" in
    https:*) code='%{http_connect}' ;;
    http:*) code='%{http_code}' ;;
  esac
  status=$(proxied --write-out "$code" "$@" "$url" 2>/dev/null) || true
  [ "$status" = 407 ] || fail "Expected proxy denial for $url, got ${status:-no HTTP response}"
  echo "Denied $url"
}

status=$(proxied --retry 3 --retry-connrefused --retry-max-time 20 \
  --write-out '%{http_connect} %{http_code}' https://example.com/)
[ "$status" = '200 200' ] || fail "HTTPS through the proxy returned $status"
echo 'Reached example.com through the proxy'
status=$(proxied --write-out '%{http_code}' http://example.com/)
case "$status" in
  2??|3??) echo 'Reached example.com over HTTP through the proxy' ;;
  *) fail "HTTP through the proxy returned $status" ;;
esac

for address in 1.1.1.1 "$1" "$2" "$3"; do
  if ip route get "$address" >/dev/null 2>&1; then
    fail "Browser network has a direct route to $address"
  fi
done
if curl --noproxy '*' --connect-timeout 2 --max-time 3 -fsS http://1.1.1.1/ >/dev/null 2>&1; then
  fail 'Browser network has direct internet access'
fi
for service in postgres:5432 redis:6379 kafka:9092 api:8090; do
  if busybox timeout 3 busybox nslookup "${service%:*}" 127.0.0.11 >/dev/null 2>&1; then
    fail "Resolved $service from the browser network"
  fi
  if curl --noproxy '*' --connect-timeout 2 --max-time 3 -fsS \
    "http://$3:${service#*:}/healthz" >/dev/null 2>&1; then
    fail "Reached the $service listener directly by IP"
  fi
done
echo 'Browser network is isolated from the internet and app services'

for address in 127.0.0.1 10.23.45.67 172.16.1.1 192.168.1.1 169.254.169.254 \
  0.1.2.3 100.64.0.1 192.0.2.1 198.18.0.1 198.51.100.1 203.0.113.1 224.0.0.1 240.0.0.1 \
  '[::1]' '[::ffff:127.0.0.1]' '[::192.0.2.1]' '[64:ff9b::7f00:1]' '[64:ff9b:1::1]' \
  '[2001::1]' '[2001:2::1]' '[2001:db8::1]' '[2002::1]' '[3fff::1]' \
  '[fc00::1]' '[fe80::1]' '[fec0::1]' '[ff02::1]' \
  loopback.egress.test mixed.egress.test "$1" "$2" 1.1.1.1; do
  denied "https://$address/"
done
denied http://127.0.0.1/ --header 'X-Smokescreen-Trace-ID: egress-test-private-client-marker'
denied http://example.com:8080/
denied http://example.com:443/
denied https://example.com:8443/
denied https://example.com:80/
denied https://example.com/ --proxy-header 'X-Upstream-Https-Proxy: https://example.org:443'
SH
then
  "${compose[@]}" logs --no-color egress-proxy >&2
  exit 1
fi

logs=$("${compose[@]}" logs --no-color egress-proxy)
if [[ "$logs" != *'"msg":"egress request denied"'* || "$logs" == *egress-test-private-client-marker* ||
  "$logs" == *inbound_remote_addr* ]]; then
  echo 'Expected redacted denial logs from the proxy' >&2
  exit 1
fi
