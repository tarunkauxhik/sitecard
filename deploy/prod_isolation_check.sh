#!/usr/bin/env bash
# Production check for the browser stack. Run on the VM as ubuntu; it only reads state and
# runs short probes inside the running containers, so it changes nothing.
# Usage: bash prod_isolation_check.sh [vm-public-ip]
# The VM public IP comes from the argument, then $VM_PUBLIC_IP, then the mounted deny file.
# It never reads the service env files.
set -uo pipefail
export LC_ALL=C

failures=0
report() {
  if [[ $1 == 1 ]]; then
    printf 'PASS %s\n' "$2"
  else
    printf 'FAIL %s\n' "$2"
    failures=$((failures + 1))
  fi
}

if docker info >/dev/null 2>&1; then
  docker() { command docker "$@"; }
elif sudo -n docker info >/dev/null 2>&1; then
  docker() { sudo -n docker "$@"; }
else
  printf 'FAIL docker is usable as this user\n'
  exit 1
fi

service_container() {
  docker ps --filter 'label=com.docker.compose.project=sitecard' \
    --filter "label=com.docker.compose.service=$1" --format '{{.ID}}' | head -n 1
}

container_ips() {
  docker inspect --format '{{range $name, $network := .NetworkSettings.Networks}}{{$network.IPAddress}} {{end}}' "$1"
}

container_networks() {
  docker inspect --format '{{range $name, $network := .NetworkSettings.Networks}}{{$name}} {{end}}' "$1"
}

# Prints one PASS/FAIL line per probe result. The probe ends with a "done" record so an
# aborted script is reported instead of silently skipping checks.
print_probe() {
  local group=$1 output=$2 seen_done=0 state label
  while IFS=$'\t' read -r state label; do
    if [[ $state == done ]]; then
      seen_done=1
      continue
    fi
    [[ -n $state ]] || continue
    report "$state" "$label"
  done <<<"$output"
  if ((seen_done == 0)); then
    report 0 "$group probe completed"
  fi
}

vm_ip=${1:-${VM_PUBLIC_IP:-}}
if [[ -z $vm_ip ]]; then
  deny_file=/opt/sitecard/env/egress-deny.txt
  deny_text=
  if [[ -r $deny_file ]]; then
    deny_text=$(cat -- "$deny_file")
  elif sudo -n true >/dev/null 2>&1; then
    deny_text=$(sudo -n cat -- "$deny_file" 2>/dev/null || true)
  fi
  vm_ip=$(printf '%s\n' "$deny_text" | sed -e 's/#.*//' -e 's/[[:space:]]//g' -e 's#/32$##' -e 's#/128$##' |
    grep -m1 -E '^[0-9]+(\.[0-9]+){3}$|^[0-9a-fA-F:]+$' || true)
fi

chrome=$(service_container chrome)
worker=$(service_container worker-browser)
proxy=$(service_container egress-proxy)

for pair in "chrome:$chrome" "worker-browser:$worker" "egress-proxy:$proxy"; do
  name=${pair%%:*}
  id=${pair#*:}
  if [[ -z $id ]]; then
    report 0 "$name container is running"
  elif [[ $(docker inspect --format '{{.State.Running}}' "$id") != true ]]; then
    report 0 "$name container is running"
  else
    report 1 "$name container is running"
  fi
done

if [[ -z $chrome || -z $worker || -z $proxy ]]; then
  printf 'Cannot run the network probes without the three browser containers.\n' >&2
  exit 1
fi

# The CDP relay must stay unpublished: no host port mapping and no host listener.
if [[ -z $(docker port "$chrome") ]]; then
  report 1 'chrome publishes no host port'
else
  report 0 'chrome publishes no host port'
fi
if docker inspect --format '{{json .NetworkSettings.Ports}}' "$chrome" | grep -q '9222'; then
  report 0 'the CDP port 9222 is not mapped on the host'
else
  report 1 'the CDP port 9222 is not mapped on the host'
fi
if command -v ss >/dev/null 2>&1; then
  if ss -ltnH 2>/dev/null | awk '{ print $4 }' | grep -qE '[:.]9222$'; then
    report 0 'the host has no listener on port 9222'
  else
    report 1 'the host has no listener on port 9222'
  fi
fi

for pair in "chrome:$chrome" "worker-browser:$worker"; do
  name=${pair%%:*}
  networks=$(container_networks "${pair#*:}")
  if printf '%s' "$networks" | grep -qE 'sitecard_(internal|egress)'; then
    report 0 "$name is not attached to the internal or egress network"
  else
    report 1 "$name is not attached to the internal or egress network"
  fi
done

records=
for spec in postgres:5432 redis:6379 api:8090 kafka:9092 kafka:29092; do
  name=${spec%%:*}
  port=${spec#*:}
  id=$(service_container "$name")
  [[ -n $id ]] || continue
  ips=$(container_ips "$id" | tr -s ' ' | sed -e 's/^ //' -e 's/ $//' | tr ' ' ',')
  [[ -n $ips ]] || continue
  records+="${name}|${port}|${ips};"
done

chrome_output=$(timeout 180 docker exec -i "$chrome" node --input-type=module - "$vm_ip" "$records" <<'JS' 2>/dev/null
import http from 'node:http';
import { createConnection } from 'node:net';
import { lookup } from 'node:dns/promises';

const [vmIp = '', records = ''] = process.argv.slice(2);
const results = [];
function record(ok, label) {
  results.push(`${ok ? 1 : 0}\t${label}`);
}

function connect(host, port, timeout = 2000) {
  return new Promise((resolve) => {
    const socket = createConnection({ host, port, timeout });
    const finish = (ok) => { socket.destroy(); resolve(ok); };
    socket.once('connect', () => finish(true));
    socket.once('timeout', () => finish(false));
    socket.once('error', () => finish(false));
  });
}

// Plain HTTP through the proxy, in absolute form. Any status other than 200 counts as denied.
function viaProxy(url, timeout = 8000) {
  return new Promise((resolve) => {
    const target = new URL(url);
    const request = http.request({
      host: 'egress-proxy', port: 4750, method: 'GET', path: url, timeout,
      headers: { host: target.host },
    }, (response) => { response.resume(); resolve(response.statusCode ?? 0); });
    request.once('timeout', () => { request.destroy(); resolve(0); });
    request.once('error', () => resolve(0));
    request.end();
  });
}

record(await viaProxy('http://example.com/') === 200, 'chrome reaches example.com through the egress proxy');
record(!(await connect('example.com', 80)), 'chrome cannot reach example.com without the proxy');

for (const port of [80, 443, 8090]) {
  record(!(await connect('127.0.0.1', port)), `chrome cannot reach 127.0.0.1:${port}`);
}
record(await viaProxy('http://127.0.0.1/') !== 200, 'chrome cannot reach 127.0.0.1 through the proxy');

record(!(await connect('169.254.169.254', 80)), 'chrome cannot reach 169.254.169.254:80');
record(await viaProxy('http://169.254.169.254/') !== 200,
  'chrome cannot reach 169.254.169.254 through the proxy');

if (vmIp) {
  for (const port of [80, 443]) {
    record(!(await connect(vmIp, port)), `chrome cannot reach the VM public IP on port ${port}`);
  }
  record(await viaProxy(`http://${vmIp}/`) !== 200, 'chrome cannot reach the VM public IP through the proxy');
} else {
  record(false, 'the VM public IP is known for this check');
}

const resolved = new Set();
for (const entry of records.split(';').filter(Boolean)) {
  const [name, port, ips] = entry.split('|');
  if (!resolved.has(name)) {
    resolved.add(name);
    let resolvable = true;
    try { await lookup(name); } catch { resolvable = false; }
    record(!resolvable, `chrome cannot resolve ${name}`);
  }
  for (const ip of (ips ?? '').split(',').filter(Boolean)) {
    record(!(await connect(ip, Number(port))), `chrome cannot reach ${name} at ${ip}:${port}`);
  }
}

for (const line of results) console.log(line);
console.log('done\t');
JS
)
print_probe chrome "$chrome_output"

worker_output=$(timeout 120 docker exec -i "$worker" node --input-type=module - <<'JS' 2>/dev/null
import { createConnection } from 'node:net';
import { lookup } from 'node:dns/promises';

const results = [];
function record(ok, label) {
  results.push(`${ok ? 1 : 0}\t${label}`);
}

function connect(host, port, timeout = 2000) {
  return new Promise((resolve) => {
    const socket = createConnection({ host, port, timeout });
    const finish = (ok) => { socket.destroy(); resolve(ok); };
    socket.once('connect', () => finish(true));
    socket.once('timeout', () => finish(false));
    socket.once('error', () => finish(false));
  });
}

record(await connect('kafka', 29092), 'worker-browser reaches Kafka on kafka:29092');

let resolvable = true;
try { await lookup('example.com'); } catch { resolvable = false; }
record(!resolvable, 'worker-browser cannot resolve example.com');
record(!(await connect('1.1.1.1', 443)), 'worker-browser cannot reach the internet');
record(!(await connect('169.254.169.254', 80)), 'worker-browser cannot reach 169.254.169.254:80');

for (const line of results) console.log(line);
console.log('done\t');
JS
)
print_probe worker-browser "$worker_output"

if ((failures > 0)); then
  printf '%d check(s) failed.\n' "$failures" >&2
  exit 1
fi
printf 'All production browser isolation checks passed.\n' >&2
