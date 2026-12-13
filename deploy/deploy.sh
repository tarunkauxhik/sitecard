#!/usr/bin/env bash
set -euo pipefail
export LC_ALL=C

# An empty SSH command is invalid even if a positional argument is present.
sha=${SSH_ORIGINAL_COMMAND-${1-}}
if [[ ! $sha =~ ^[0-9a-fA-F]{40}$ ]]; then
  printf 'Expected a 40-character hexadecimal commit SHA.\n' >&2
  exit 2
fi
sha=${sha,,}

cd -- "$(dirname -- "${BASH_SOURCE[0]}")"
umask 077
exec 9>deploy.lock
if ! flock -w 120 9; then
  printf 'Could not acquire the Sitecard deploy lock.\n' >&2
  exit 1
fi

registry=ghcr.io/tarunkauxhik
expected_services='aggregator ai-reporter api chrome egress-proxy kafka otel-collector postgres redis worker-browser worker-fast'
expected_images="$registry/sitecard-aggregator:$sha $registry/sitecard-ai-reporter:$sha $registry/sitecard-api:$sha $registry/sitecard-chrome:$sha $registry/sitecard-egress-proxy:$sha $registry/sitecard-worker-browser:$sha $registry/sitecard-worker-fast:$sha"
last_ok=
if [[ -f deploys.log ]]; then
  last_ok=$(awk '$3 == "ok" && length($2) == 40 && $2 ~ /^[0-9a-f]+$/ { sha = $2 } END { print sha }' deploys.log)
fi

compose() {
  local release=$1 config=$2 otel_sha=
  shift 2
  # The otel-collector label carries this hash, so Compose recreates it only when the config changes.
  if [[ -f releases/$release.otel.yaml ]]; then
    otel_sha=$(sha256sum <"releases/$release.otel.yaml") || return 1
  fi
  # timeout moves Compose to a background process group. In a terminal, "compose run" would read
  # stdin there (even with -T) and the kernel would stop it, so give it an empty stdin.
  IMAGE_SHA="$release" OTEL_CONFIG_SHA256="${otel_sha%% *}" COMPOSE_REMOVE_ORPHANS=false timeout 180 \
    docker compose -p sitecard --env-file /dev/null -f "$config" "$@" </dev/null
}

# The collector has no healthcheck (distroless image), so "up --wait" accepts a container that
# crash-loops. Docker's restart backoff keeps a crashing container in "restarting" most of the
# time, so ten one-second samples catch it.
collector_stays_up() {
  local release=$1 config=$2 state
  for _ in 1 2 3 4 5 6 7 8 9 10; do
    sleep 1
    state=$(compose "$release" "$config" ps --all --format '{{.State}}' otel-collector) || return 1
    if [[ $state != running ]]; then
      printf 'otel-collector is not running steadily (state: %s).\n' "${state:-missing}" >&2
      return 1
    fi
  done
}

# Joins sorted input lines into one space-separated line.
words() {
  sort | paste -sd ' ' -
}

# Starts the app services of a release manifest. With "migrate" it first starts Postgres,
# Kafka and Redis and applies migrations. Rollbacks skip that: migrations must work with
# the previous release, and an older manifest may have no Postgres at all.
start_release() {
  local release=$1 migrate=${2-} config="releases/$1.yaml" apps body reporters
  local -a reporter_ids
  # Compose selects containers by its project label. Check Sitecard's label as well.
  if ! docker container ls --all --filter 'label=com.docker.compose.project=sitecard' \
      --format '{{.Label "project"}}' | awk '$0 != "sitecard" { bad = 1 } END { exit bad }'; then
    printf 'Cannot verify that all containers in Compose project sitecard carry project=sitecard.\n' >&2
    return 1
  fi

  apps=$(compose "$release" "$config" config --services | grep -Fvx -e postgres -e kafka -e redis | words) || return 1
  # umask 077 saves the collector config 0600, which the non-root collector cannot read. It holds
  # no secrets (the auth header is in the env file). Fixing it here also repairs configs saved by
  # older versions of this script, so rolling back to them works.
  if [[ -f releases/$release.otel.yaml ]]; then
    chmod 0644 "releases/$release.otel.yaml" || return 1
  fi
  if [[ $migrate == migrate ]]; then
    compose "$release" "$config" up -d --wait --wait-timeout 150 --pull never postgres kafka redis &&
      compose "$release" "$config" run --rm -T --no-deps --pull never --entrypoint /migrate api || return 1
  elif [[ " $apps " != *" ai-reporter "* ]]; then
    # Compose keeps orphans on rollback. Stop only the reporter if the old release predates it.
    reporters=$(docker container ls --quiet --filter 'label=com.docker.compose.project=sitecard' \
      --filter 'label=com.docker.compose.service=ai-reporter' --filter 'label=project=sitecard') || return 1
    if [[ -n $reporters ]]; then
      mapfile -t reporter_ids <<<"$reporters"
      timeout 35 docker stop --time 30 "${reporter_ids[@]}" >/dev/null || return 1
    fi
  fi
  # shellcheck disable=SC2086 # one service name per word
  compose "$release" "$config" up -d --wait --wait-timeout 150 --pull never $apps &&
    { [[ " $apps " != *" otel-collector "* ]] || collector_stays_up "$release" "$config"; } &&
    body=$(curl --fail --silent --show-error --noproxy '*' --max-time 5 http://127.0.0.1:8090/healthz) &&
    [[ $body == ok ]]
}

mkdir -p releases
manifest=$(mktemp releases/.compose.XXXXXX)
trap 'rm -f -- "$manifest"' EXIT

if curl --fail --silent --show-error --connect-timeout 5 --max-time 30 \
    --output "$manifest" "https://raw.githubusercontent.com/tarunkauxhik/sitecard/$sha/deploy/compose.prod.yaml" &&
    # The manifest references the collector config as ./<sha>.otel.yaml, next to itself.
    curl --fail --silent --show-error --connect-timeout 5 --max-time 30 \
      --output "releases/$sha.otel.yaml" "https://raw.githubusercontent.com/tarunkauxhik/sitecard/$sha/deploy/otel/collector.yaml" &&
    compose "$sha" "$manifest" config --quiet &&
    services=$(compose "$sha" "$manifest" config --services | words) &&
    [[ $services == "$expected_services" ]] &&
    images=$(compose "$sha" "$manifest" config --images | grep -F "$registry/" | words) &&
    [[ $images == "$expected_images" ]] &&
    mv -- "$manifest" "releases/$sha.yaml" &&
    compose "$sha" "releases/$sha.yaml" pull &&
    start_release "$sha" migrate &&
    printf '%s %s ok\n' "$(date -u +%FT%TZ)" "$sha" >>deploys.log; then
  printf 'Deployed Sitecard at %s.\n' "$sha"
  exit 0
fi

if [[ -z $last_ok ]]; then
  printf 'Deployment of %s failed. No successful deployment is recorded for rollback.\n' "$sha" >&2
  exit 1
fi

printf 'Deployment of %s failed. Restoring %s.\n' "$sha" "$last_ok" >&2
if [[ -f releases/$last_ok.yaml ]] &&
    compose "$last_ok" "releases/$last_ok.yaml" pull --policy missing &&
    start_release "$last_ok"; then
  printf 'Sitecard restored to %s.\n' "$last_ok" >&2
else
  printf 'Rollback to %s failed. Check Sitecard on the VM.\n' "$last_ok" >&2
fi
exit 1
