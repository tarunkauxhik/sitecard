#!/usr/bin/env bash
# Nightly Postgres backup: custom-format dump plus roles, checksums, age encryption,
# offsite upload with rclone, and 7 daily + 4 weekly retention locally and remotely.
# Usage: pg_backup.sh [--local-only]   (--local-only skips encryption and upload)
set -euo pipefail
script_name=pg_backup
# shellcheck source=deploy/backup/lib.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/lib.sh"

keep_daily=7
keep_weekly=4

local_only=false
if (($# > 1)) || { (($# == 1)) && [[ $1 != --local-only ]]; }; then
  printf 'Usage: %s [--local-only]\n' "$0" >&2
  exit 2
fi
[[ ${1-} != --local-only ]] || local_only=true

work=
finish() {
  local status=$?
  [[ -z $work ]] || rm -rf -- "$work"
  if ((status == 0)); then
    log 'backup finished'
    ping_url "${BACKUP_PING_URL-}"
  else
    log "backup failed with exit code $status"
    ping_url "${BACKUP_PING_URL:+$BACKUP_PING_URL/fail}"
  fi
  exit "$status"
}
trap finish EXIT

rclone_run() {
  timeout 1h rclone --contimeout 30s --timeout 5m --retries 3 "$@"
}

iso_week() {
  date -u -d "${1:0:8}" +%G-W%V
}

prune_local() {
  local dir=$1 keep=$2 s
  local_stamps "$dir" | head -n -"$keep" | while read -r s; do
    rm -f -- "$dir/sitecard-$s.dump" "$dir/globals-$s.sql" "$dir/sitecard-$s.sha256"
    log "removed local ${dir##*/} backup $s"
  done
}

# Counts a remote set once any of its files exists, so a half-uploaded set still ages out.
prune_remote() {
  local tier=$1 keep=$2 s
  rclone_run lsf --files-only "$BACKUP_REMOTE/$tier" >"$work/listing"
  sed -n 's/^[a-z]*-\([0-9]\{8\}T[0-9]\{6\}Z\)\..*\.age$/\1/p' "$work/listing" | sort -u |
    head -n -"$keep" | while read -r s; do
      rclone_run delete "$BACKUP_REMOTE/$tier" --include "*-$s.*"
      log "removed remote $tier backup $s"
    done
}

if ! $local_only; then
  for var in AGE_RECIPIENT BACKUP_REMOTE; do
    if [[ -z ${!var-} ]]; then
      log "$var is not set"
      exit 1
    fi
  done
fi

take_lock
rm -rf -- "$backup_dir"/.work.* # left by a killed run
work=$(mktemp -d "$backup_dir/.work.XXXXXX")

stamp=$(date -u +%Y%m%dT%H%M%SZ)
dump=sitecard-$stamp.dump
globals=globals-$stamp.sql
sums=sitecard-$stamp.sha256

log "dumping database sitecard as $stamp"
pg_live pg_dump -U sitecard -d sitecard -Fc >"$work/$dump"
pg_live pg_dumpall -U sitecard --globals-only >"$work/$globals"
# pg_restore reads the archive's table of contents, so a truncated dump fails here.
pg_live pg_restore --list <"$work/$dump" >/dev/null
if [[ ! -s $work/$globals ]]; then
  log 'globals dump is empty'
  exit 1
fi
(cd -- "$work" && sha256sum -- "$dump" "$globals" >"$sums")
log "dump is $(stat -c %s "$work/$dump") bytes, globals $(stat -c %s "$work/$globals") bytes"

# The checksum file moves last: its presence marks a complete set.
mv -- "$work/$dump" "$work/$globals" "$daily_dir/"
mv -- "$work/$sums" "$daily_dir/"

# Promoting by ISO week, not weekday, still yields a weekly copy when one night fails.
weekly=false
newest_weekly=$(local_stamps "$weekly_dir" | tail -n 1)
if [[ -z $newest_weekly || $(iso_week "$newest_weekly") != "$(iso_week "$stamp")" ]]; then
  ln -- "$daily_dir/$dump" "$daily_dir/$globals" "$weekly_dir/"
  ln -- "$daily_dir/$sums" "$weekly_dir/"
  weekly=true
  log "kept $stamp as the weekly backup"
fi

if ! $local_only; then
  for file in "$dump" "$globals" "$sums"; do
    age -r "$AGE_RECIPIENT" -o "$work/$file.age" "$daily_dir/$file"
  done
  rclone_run copy "$work" "$BACKUP_REMOTE/daily" --include '*.age'
  if $weekly; then
    rclone_run copy "$work" "$BACKUP_REMOTE/weekly" --include '*.age'
  fi
  log 'uploaded encrypted backup'
fi

prune_local "$daily_dir" "$keep_daily"
prune_local "$weekly_dir" "$keep_weekly"
if ! $local_only; then
  prune_remote daily "$keep_daily"
  prune_remote weekly "$keep_weekly"
fi
