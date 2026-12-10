#!/usr/bin/env bash
set -euo pipefail

test_dir=$(mktemp -d)
trap 'rm -rf -- "$test_dir"' EXIT
cp -- "$(dirname -- "${BASH_SOURCE[0]}")/deploy.sh" "$test_dir/"
cd -- "$test_dir"
mkdir bin
export PATH="$test_dir/bin:$PATH"
unset SSH_ORIGINAL_COMMAND

cat >bin/flock <<'EOF'
#!/usr/bin/env bash
exit 0
EOF
cat >bin/sleep <<'EOF'
#!/usr/bin/env bash
exit 0
EOF
# Writes --output files the way curl does, so they get deploy.sh's umask 077 (mode 0600).
cat >bin/curl <<'EOF'
#!/usr/bin/env bash
if [[ -n ${FAIL_OTEL_DOWNLOAD:-} && $* == */deploy/otel/collector.yaml* ]]; then
  exit 22
fi
while (($#)); do
  case "$1" in
    --output) : >"$2"; exit ;;
    http://127.0.0.1:8090/healthz) printf 'ok'; exit ;;
  esac
  shift
done
exit 1
EOF
# Fake docker: records each step in "calls" as "<step> <sha> [services]".
cat >bin/docker <<'EOF'
#!/usr/bin/env bash
set -eu
case "$1 $2" in
  'container ls')
    if [[ $* == *com.docker.compose.service=ai-reporter* ]]; then
      [[ $* == *com.docker.compose.project=sitecard* && $* == *label=project=sitecard* ]]
      printf '%s' "${AI_CONTAINER:-}"
      exit
    fi
    printf '%s\n' "${PROJECT_LABEL:-sitecard}"
    exit ;;
  'stop --time') printf 'stop-ai %s\n' "$4" >>calls; exit ;;
esac
[[ $1 == compose && $2 == -p && $3 == sitecard ]]
shift 7
registry=ghcr.io/tarunkauxhik
case "$*" in
  'config --quiet') [[ -z ${CONFIG_FAIL:-} ]] ;;
  'config --services')
    if [[ $IMAGE_SHA == "${API_ONLY_SHA:-}" ]]; then
      printf 'api\n'
    elif [[ $IMAGE_SHA == "${NO_AGGREGATOR_SHA:-}" ]]; then
      printf '%s\n' postgres kafka redis api worker-fast
    elif [[ $IMAGE_SHA == "${NO_REDIS_SHA:-}" ]]; then
      printf '%s\n' postgres kafka api worker-fast aggregator
    elif [[ $IMAGE_SHA == "${NO_BROWSER_SHA:-}" ]]; then
      printf '%s\n' postgres kafka redis api worker-fast aggregator
    elif [[ $IMAGE_SHA == "${NO_AI_SHA:-}" ]]; then
      printf '%s\n' postgres kafka redis api worker-fast aggregator chrome egress-proxy worker-browser
    else
      printf '%s\n' postgres kafka redis api worker-fast aggregator chrome egress-proxy worker-browser ai-reporter otel-collector
    fi
    ;;
  'config --images')
    printf '%s\n' "$registry/sitecard-api:$IMAGE_SHA" "$registry/sitecard-worker-fast:${WORKER_TAG:-$IMAGE_SHA}" \
      "$registry/sitecard-aggregator:$IMAGE_SHA" "$registry/sitecard-chrome:$IMAGE_SHA" \
      "$registry/sitecard-egress-proxy:$IMAGE_SHA" "$registry/sitecard-worker-browser:$IMAGE_SHA" \
      "$registry/sitecard-ai-reporter:${AI_IMAGE_TAG:-$IMAGE_SHA}" \
      postgres:16-alpine apache/kafka:4.4.0 redis:7-alpine otel/opentelemetry-collector-contrib:0.166.0@sha256:0
    ;;
  'ps --all --format {{.State}} otel-collector')
    if [[ $IMAGE_SHA == "${COLLECTOR_FAIL_SHA:-}" ]]; then printf 'restarting\n'; else printf 'running\n'; fi
    ;;
  pull) printf 'pull %s\n' "$IMAGE_SHA" >>calls ;;
  'pull --policy missing') printf 'pull-missing %s\n' "$IMAGE_SHA" >>calls ;;
  'up -d --wait --wait-timeout 150 --pull never postgres kafka redis') printf 'infra %s\n' "$IMAGE_SHA" >>calls ;;
  'run --rm --no-deps --pull never --entrypoint /migrate api')
    printf 'migrate %s\n' "$IMAGE_SHA" >>calls
    [[ $IMAGE_SHA != "${FAIL_MIGRATE_SHA:-}" ]]
    ;;
  'up -d --wait --wait-timeout 150 --pull never '*)
    printf 'up %s %s\n' "$IMAGE_SHA" "${*:8}" >>calls
    [[ $IMAGE_SHA != "${FAIL_SHA:-}" ]]
    ;;
  *) printf 'unexpected docker compose %s\n' "$*" >&2; exit 1 ;;
esac
EOF
chmod +x bin/*

good=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
bad=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
old=cccccccccccccccccccccccccccccccccccccccc
old_apps='aggregator api chrome egress-proxy worker-browser worker-fast'
apps='aggregator ai-reporter api chrome egress-proxy otel-collector worker-browser worker-fast'

expect_failure() {
  local exit_code=$1 message=$2
  shift 2
  local actual=0
  "$@" > output 2>&1 || actual=$?
  [[ $actual == "$exit_code" ]] || { cat output >&2; exit 1; }
  grep -Fq -- "$message" output || { cat output >&2; exit 1; }
}

expect_calls() {
  local expected
  expected=$(printf '%s\n' "$@")
  [[ $(cat calls) == "$expected" ]] || {
    printf 'calls were:\n%s\nexpected:\n%s\n' "$(cat calls)" "$expected" >&2
    exit 1
  }
  : >calls
}

: >calls
expect_failure 2 'Expected a 40-character hexadecimal commit SHA.' bash deploy.sh invalid
expect_failure 2 'Expected a 40-character hexadecimal commit SHA.' env SSH_ORIGINAL_COMMAND='' bash deploy.sh "$good"
[[ ! -e deploy.lock ]]

# First deploy fails: nothing to roll back to.
expect_failure 1 'No successful deployment is recorded for rollback.' env FAIL_SHA="$bad" bash deploy.sh "$bad"
expect_calls "pull $bad" "infra $bad" "migrate $bad" "up $bad $apps"
[[ ! -e deploys.log ]]

# A good deploy runs pull, infra, migrate, apps in that order.
bash deploy.sh "$good" >/dev/null
expect_calls "pull $good" "infra $good" "migrate $good" "up $good $apps"
[[ $(awk '{ print $2, $3 }' deploys.log) == "$good ok" ]]
# The non-root collector must be able to read its config despite umask 077.
[[ $(stat -c %a "releases/$good.otel.yaml") == 644 ]]

# A crash-looping collector fails the deploy. The rollback also repairs a config that an older
# deploy.sh saved as 0600.
chmod 0600 "releases/$good.otel.yaml"
expect_failure 1 "Sitecard restored to $good." env COLLECTOR_FAIL_SHA="$bad" bash deploy.sh "$bad"
grep -Fq 'otel-collector is not running steadily (state: restarting).' output || { cat output >&2; exit 1; }
expect_calls "pull $bad" "infra $bad" "migrate $bad" "up $bad $apps" "pull-missing $good" "up $good $apps"
[[ $(stat -c %a "releases/$good.otel.yaml") == 644 ]]

# A failed app start rolls back without migrating again. The SSH command wins over $1.
expect_failure 1 "Sitecard restored to $good." env SSH_ORIGINAL_COMMAND="$bad" FAIL_SHA="$bad" bash deploy.sh "$good"
expect_calls "pull $bad" "infra $bad" "migrate $bad" "up $bad $apps" "pull-missing $good" "up $good $apps"

# A failed migration never starts the new apps.
expect_failure 1 "Sitecard restored to $good." env FAIL_MIGRATE_SHA="$bad" bash deploy.sh "$bad"
expect_calls "pull $bad" "infra $bad" "migrate $bad" "pull-missing $good" "up $good $apps"

# Manifest checks fail before anything of the new release is pulled.
expect_failure 1 "Sitecard restored to $good." env WORKER_TAG="$good" bash deploy.sh "$bad"
expect_calls "pull-missing $good" "up $good $apps"
expect_failure 1 "Sitecard restored to $good." env NO_AGGREGATOR_SHA="$bad" bash deploy.sh "$bad"
expect_calls "pull-missing $good" "up $good $apps"
expect_failure 1 "Sitecard restored to $good." env NO_REDIS_SHA="$bad" bash deploy.sh "$bad"
expect_calls "pull-missing $good" "up $good $apps"
expect_failure 1 "Sitecard restored to $good." env NO_BROWSER_SHA="$bad" bash deploy.sh "$bad"
expect_calls "pull-missing $good" "up $good $apps"
expect_failure 1 "Sitecard restored to $good." env NO_AI_SHA="$bad" bash deploy.sh "$bad"
expect_calls "pull-missing $good" "up $good $apps"
expect_failure 1 "Sitecard restored to $good." env AI_IMAGE_TAG="$good" bash deploy.sh "$bad"
expect_calls "pull-missing $good" "up $good $apps"
expect_failure 1 "Sitecard restored to $good." env CONFIG_FAIL=1 bash deploy.sh "$bad"
expect_calls "pull-missing $good" "up $good $apps"
# The collector config is fetched at the same SHA; without it the release is rejected.
expect_failure 1 "Sitecard restored to $good." env FAIL_OTEL_DOWNLOAD=1 bash deploy.sh "$bad"
expect_calls "pull-missing $good" "up $good $apps"
[[ $(awk '{ print $2, $3 }' deploys.log) == "$good ok" ]]

# Rolling back to a Step 0 release starts only its api.
printf '2026-01-01T00:00:00Z %s ok\n' "$old" >>deploys.log
: >"releases/$old.yaml"
expect_failure 1 "Sitecard restored to $old." env NO_AI_SHA="$old" AI_CONTAINER=123abcdef FAIL_SHA="$bad" bash deploy.sh "$bad"
expect_calls "pull $bad" "infra $bad" "migrate $bad" "up $bad $apps" "pull-missing $old" "stop-ai 123abcdef" "up $old $old_apps"
expect_failure 1 "Sitecard restored to $old." env API_ONLY_SHA="$old" FAIL_SHA="$bad" bash deploy.sh "$bad"
expect_calls "pull $bad" "infra $bad" "migrate $bad" "up $bad $apps" "pull-missing $old" "up $old api"

expect_failure 1 'Cannot verify that all containers in Compose project sitecard carry project=sitecard.' \
  env PROJECT_LABEL=another-project bash deploy.sh "$bad"
if grep -Eq '^(infra|migrate|up) ' calls; then cat calls >&2; exit 1; fi

printf 'Deploy checks passed.\n'
