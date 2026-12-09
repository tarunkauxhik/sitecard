# Shared by pg_backup.sh and restore_test.sh. Sourced, not run.
# shellcheck shell=bash

script_name=${script_name:?set script_name before sourcing lib.sh}

export LC_ALL=C
umask 077

backup_dir=${BACKUP_DIR:-/opt/sitecard/backups}
daily_dir=$backup_dir/daily
weekly_dir=$backup_dir/weekly

log() {
  printf '%s %s: %s\n' "$(date -u +%FT%TZ)" "$script_name" "$*" >&2
}

# A failed ping only warns: monitoring being down must not fail a backup.
# The URL is never logged because healthchecks-style URLs act as credentials.
ping_url() {
  [[ -n $1 ]] || return 0
  curl -fsS -m 10 --retry 3 -o /dev/null -- "$1" || log 'warning: monitoring ping failed'
}

# Backup and restore test share one lock so a restore never reads a half-written set.
take_lock() {
  mkdir -p -- "$daily_dir" "$weekly_dir"
  exec 9>"$backup_dir/.lock"
  if ! flock -n 9; then
    log 'another backup or restore test holds the lock'
    return 1
  fi
}

# Runs a command in the live Postgres container. By default that is the release
# deploy.sh last recorded as ok; BACKUP_COMPOSE_FILE points elsewhere (CI, local tests).
pg_live() {
  local file=${BACKUP_COMPOSE_FILE-} sha=${IMAGE_SHA-}
  if [[ -z $file ]]; then
    sha=$(awk '$3 == "ok" && $2 ~ /^[0-9a-f]+$/ && length($2) == 40 { s = $2 } END { print s }' \
      /opt/sitecard/deploys.log)
    if [[ -z $sha ]]; then
      log 'no successful release in /opt/sitecard/deploys.log'
      return 1
    fi
    file=/opt/sitecard/releases/$sha.yaml
  fi
  IMAGE_SHA=$sha timeout "${PG_TIMEOUT:-30m}" docker compose -p "${BACKUP_COMPOSE_PROJECT:-sitecard}" \
    --env-file /dev/null -f "$file" exec -T postgres "$@"
}

# Prints the timestamps of complete backup sets in a directory, oldest first.
local_stamps() {
  find "$1" -maxdepth 1 -name 'sitecard-*.sha256' -printf '%f\n' |
    sed -n 's/^sitecard-\([0-9]\{8\}T[0-9]\{6\}Z\)\.sha256$/\1/p' | sort
}
