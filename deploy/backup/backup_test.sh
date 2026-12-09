#!/usr/bin/env bash
# Checks pg_backup.sh retention, encryption-before-upload and failure handling with fake
# docker, age, rclone, curl and date. The real dump and restore run in CI's backup job.
set -euo pipefail
export LC_ALL=C

script=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)/pg_backup.sh
test_dir=$(mktemp -d)
trap 'rm -rf -- "$test_dir"' EXIT
cd -- "$test_dir"
mkdir bin remote
real_date=$(command -v date)
export PATH="$test_dir/bin:$PATH" REAL_DATE="$real_date" TEST_DIR="$test_dir"
export BACKUP_DIR="$test_dir/backups" BACKUP_COMPOSE_FILE=compose.yaml
export AGE_RECIPIENT=age1test BACKUP_REMOTE=offsite:bucket BACKUP_PING_URL=https://ping.test/abc

# Pins "now" to FAKE_NOW unless the caller passes its own date.
cat >bin/date <<'EOF'
#!/usr/bin/env bash
for arg; do [[ $arg != -d ]] || exec "$REAL_DATE" "$@"; done
exec "$REAL_DATE" -d "$FAKE_NOW" "$@"
EOF
cat >bin/docker <<'EOF'
#!/usr/bin/env bash
[[ $1 == compose ]] || exit 1
case " $* " in
  *' pg_dump '*) [[ -z ${DUMP_FAIL:-} ]] && printf 'PGDMP fake archive' ;;
  *' pg_dumpall '*) printf 'CREATE ROLE sitecard;\n' ;;
  *' pg_restore '*) [[ $(cat) == PGDMP* ]] ;;
  *) exit 1 ;;
esac
EOF
# "Encrypts" by prefixing a marker so the test can tell ciphertext from plaintext.
cat >bin/age <<'EOF'
#!/usr/bin/env bash
[[ $1 == -r && $3 == -o ]] || exit 1
{ printf 'AGE:'; cat -- "$5"; } >"$4"
EOF
# Maps "offsite:bucket/<tier>" to remote/<tier>.
cat >bin/rclone <<'EOF'
#!/usr/bin/env bash
set -eu
args=()
while (($#)); do
  case $1 in
    --contimeout|--timeout|--retries) shift 2 ;;
    --include) include=$2; shift 2 ;;
    *) args+=("$1"); shift ;;
  esac
done
set -- "${args[@]}"
dir() { printf '%s/remote/%s' "$TEST_DIR" "${1#offsite:bucket/}"; }
case $1 in
  copy) mkdir -p "$(dir "$3")"; cp -- "$2"/$include "$(dir "$3")/" ;;
  lsf) mkdir -p "$(dir "$3")"; ls -- "$(dir "$3")" ;;
  delete) rm -f -- "$(dir "$2")"/$include ;;
  *) exit 1 ;;
esac
EOF
cat >bin/curl <<'EOF'
#!/usr/bin/env bash
printf '%s\n' "${!#}" >>"$TEST_DIR/pings"
EOF
chmod +x bin/*

fail() {
  printf 'FAIL: %s\n' "$*" >&2
  exit 1
}

count() {
  find "$1" -maxdepth 1 -type f -name "$2" | wc -l
}

# 30 nightly runs at 21:10 UTC (02:40 IST) from Thursday 2026-01-01.
for day in $(seq 0 29); do
  FAKE_NOW="2026-01-01 21:10:00 UTC + $day days" bash "$script" 2>>log ||
    fail "backup run $day failed: $(tail -n 3 log)"
done

[[ $(count backups/daily 'sitecard-*.sha256') == 7 ]] || fail 'expected 7 local daily sets'
[[ $(count backups/daily '*') == 21 ]] || fail 'expected 3 files per local daily set'
[[ -e backups/daily/sitecard-20260130T211000Z.dump ]] || fail 'newest daily set missing'
[[ ! -e backups/daily/sitecard-20260123T211000Z.dump ]] || fail 'eighth daily set kept'
weekly=$(cd backups/weekly && printf '%s ' sitecard-*.sha256)
# First run in each ISO week: Mondays Jan 5, 12, 19 and 26 (Jan 1 and older weeks pruned).
[[ $weekly == 'sitecard-20260105T211000Z.sha256 sitecard-20260112T211000Z.sha256 sitecard-20260119T211000Z.sha256 sitecard-20260126T211000Z.sha256 ' ]] ||
  fail "unexpected weekly sets: $weekly"
(cd backups/daily && sha256sum --quiet -c sitecard-20260130T211000Z.sha256) ||
  fail 'checksum file does not verify'

[[ $(count remote/daily '*') == 21 && $(count remote/weekly '*') == 12 ]] ||
  fail 'remote retention differs from 7 daily + 4 weekly'
for file in remote/*/*; do
  [[ $file == *.age && $(head -c 4 "$file") == AGE: ]] || fail "unencrypted upload: $file"
done
[[ $(sort -u pings) == https://ping.test/abc ]] || fail 'success runs must ping the plain URL'

# A failed dump exits non-zero, pings /fail and leaves no partial set behind.
: >pings
if DUMP_FAIL=1 FAKE_NOW='2026-02-01 21:10:00 UTC' bash "$script" 2>>log; then
  fail 'backup succeeded although pg_dump failed'
fi
[[ $(cat pings) == https://ping.test/abc/fail ]] || fail 'failed run must ping URL/fail'
[[ ! -e backups/daily/sitecard-20260201T211000Z.dump ]] || fail 'partial dump left behind'
[[ -z $(find backups -name '.work.*') ]] || fail 'work directory left behind'

# Missing upload settings fail before anything is dumped, unless --local-only.
if AGE_RECIPIENT='' FAKE_NOW='2026-02-02 21:10:00 UTC' bash "$script" 2>>log; then
  fail 'backup ran without AGE_RECIPIENT'
fi
rm -rf remote/*
AGE_RECIPIENT='' BACKUP_REMOTE='' FAKE_NOW='2026-02-02 21:10:00 UTC' \
  bash "$script" --local-only 2>>log || fail '--local-only run failed'
[[ -z $(ls remote) ]] || fail '--local-only uploaded files'

printf 'backup_test: all checks passed\n'
