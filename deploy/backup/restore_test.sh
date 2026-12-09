#!/usr/bin/env bash
# Restores the newest local backup into a throwaway Postgres container and checks it.
# EXPECTED_MIGRATION sets the goose version the restore must reach; unset, the live
# database's version is used.
set -euo pipefail
script_name=restore_test
# shellcheck source=deploy/backup/lib.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/lib.sh"

image=${RESTORE_IMAGE:-postgres:16-alpine}
expected_tables='sites scans outbox findings reports goose_db_version'

container=
finish() {
  local status=$?
  [[ -z $container ]] || docker rm -f -- "$container" >/dev/null 2>&1 || true
  if ((status == 0)); then
    log 'restore test passed'
    ping_url "${RESTORE_PING_URL-}"
  else
    log "restore test failed with exit code $status"
    ping_url "${RESTORE_PING_URL:+$RESTORE_PING_URL/fail}"
  fi
  exit "$status"
}
trap finish EXIT

fail() {
  log "$*"
  exit 1
}

random_hex() {
  od -An -N"$1" -tx1 /dev/urandom | tr -d ' \n'
}

# restore_admin is not a role in the dump, so restoring the globals cannot clash with it.
psql_in() {
  timeout 10m docker exec -i "$container" psql -X -q -v ON_ERROR_STOP=1 -U restore_admin "$@"
}

query() {
  psql_in -d sitecard -At -c "$1"
}

take_lock
stamp=$(local_stamps "$daily_dir" | tail -n 1)
[[ -n $stamp ]] || fail "no complete backup in $daily_dir"
(cd -- "$daily_dir" && sha256sum --quiet -c -- "sitecard-$stamp.sha256") ||
  fail "checksum mismatch in backup $stamp"
log "testing backup $stamp"

expected=${EXPECTED_MIGRATION-}
if [[ -z $expected ]]; then
  expected=$(pg_live psql -X -At -U sitecard -d sitecard \
    -c 'SELECT max(version_id) FROM goose_db_version WHERE is_applied')
fi
[[ $expected =~ ^[0-9]+$ ]] || fail 'could not determine the expected migration version'

container=sitecard-restore-test-$(random_hex 6)
timeout 5m docker run -d --rm --name "$container" --network none --label project=sitecard \
  --memory 512m --cpus 1 --pids-limit 256 --security-opt no-new-privileges \
  -e POSTGRES_USER=restore_admin -e POSTGRES_PASSWORD="$(random_hex 16)" \
  "$image" >/dev/null

# The image's init phase listens only on the Unix socket, so TCP readiness means the
# final server is up.
for ((i = 0; i < 60; i++)); do
  if docker exec "$container" pg_isready -q -h 127.0.0.1 -U restore_admin; then
    break
  fi
  sleep 1
done
docker exec "$container" pg_isready -q -h 127.0.0.1 -U restore_admin ||
  fail 'throwaway Postgres did not start within 60 s'

started=$SECONDS
psql_in -d postgres <"$daily_dir/globals-$stamp.sql" >/dev/null
timeout 30m docker exec -i "$container" pg_restore -U restore_admin --exit-on-error --create \
  -d postgres <"$daily_dir/sitecard-$stamp.dump"
duration=$((SECONDS - started))

for table in $expected_tables; do
  [[ $(query "SELECT to_regclass('public.$table') IS NOT NULL") == t ]] ||
    fail "table $table is missing after restore"
done
scans=$(query 'SELECT count(*) FROM scans')
((scans > 0)) || fail 'scans table is empty after restore'
restored=$(query 'SELECT max(version_id) FROM goose_db_version WHERE is_applied')
[[ $restored == "$expected" ]] ||
  fail "restored migration version $restored, expected $expected"

log "restored $stamp in ${duration} s: $scans scans, migration version $restored"
printf 'restore_seconds=%s\n' "$duration"
