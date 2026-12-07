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
cat >bin/curl <<'EOF'
#!/usr/bin/env bash
while (($#)); do
  case "$1" in
    --output) : >"$2"; exit ;;
    http://127.0.0.1:8090/healthz) printf 'ok'; exit ;;
  esac
  shift
done
exit 1
EOF
cat >bin/docker <<'EOF'
#!/usr/bin/env bash
set -eu
case "$1 $2" in
  'container ls') printf '%s\n' "${PROJECT_LABEL:-sitecard}"; exit ;;
  'image inspect') exit 0 ;;
esac
[[ $1 == compose && $2 == -p && $3 == sitecard ]]
shift 7
case "$*" in
  'config --services') printf 'api' ;;
  'config --images') printf 'ghcr.io/tarunkauxhik/sitecard-api:%s' "$IMAGE_SHA" ;;
  'pull api') : ;;
  'up '*)
    printf '%s\n' "$IMAGE_SHA" >> attempts
    [[ $IMAGE_SHA != "${FAIL_SHA:-}" ]]
    ;;
  *) exit 1 ;;
esac
EOF
chmod +x bin/*

good=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
bad=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb

expect_failure() {
  local exit_code=$1 message=$2
  shift 2
  local actual=0
  "$@" > output 2>&1 || actual=$?
  [[ $actual == "$exit_code" ]] || { cat output >&2; exit 1; }
  grep -Fq -- "$message" output || { cat output >&2; exit 1; }
}

expect_failure 2 'Expected a 40-character hexadecimal commit SHA.' bash deploy.sh invalid
expect_failure 2 'Expected a 40-character hexadecimal commit SHA.' env SSH_ORIGINAL_COMMAND='' bash deploy.sh "$good"
[[ ! -e deploy.lock ]]

expect_failure 1 'No successful deployment is recorded for rollback.' env FAIL_SHA="$bad" bash deploy.sh "$bad"
[[ $(cat attempts) == "$bad" && ! -e deploys.log ]]

bash deploy.sh "$good"
: > attempts
expect_failure 1 "Sitecard API restored to $good." env SSH_ORIGINAL_COMMAND="$bad" FAIL_SHA="$bad" bash deploy.sh "$good"
[[ $(cat attempts) == "$bad"$'\n'"$good" ]]
[[ $(awk '{ print $2, $3 }' deploys.log) == "$good ok" ]]

: > attempts
expect_failure 1 'Cannot verify that all containers in Compose project sitecard carry project=sitecard.' \
  env PROJECT_LABEL=another-project bash deploy.sh "$bad"
[[ ! -s attempts ]]

printf 'Deploy checks passed.\n'
