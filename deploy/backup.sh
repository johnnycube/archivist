#!/usr/bin/env bash
# Back up an Archivist installation that runs from docker-compose.yml: the
# PostgreSQL dump, the app's data volume (stored exports and media, staged
# uploads) and .env, taken together while the server is stopped — the dump
# and the files refer to each other.
#
#   deploy/backup.sh [target directory]     # default: ~/archivist-backup
#
# Each run writes a directory of its own, <target>/<UTC timestamp>/, with
#   db.dump      pg_dump custom format (pg_restore reads it)
#   data.tgz     the app's /data
#   s3.tgz       the object store's volume, with deploy/compose.s3.yml only
#   env          a copy of .env, when there is one
#   SHA256SUMS   checksums of the files above
# and verifies what it wrote (the dump lists, the archives read to the end)
# before it reports success. The server is started again whatever happens.
#
# Nothing is encrypted: the files hold everything every user imported, and
# env holds the installation's secrets. They are readable by you alone
# (umask 077); encrypt them before they leave the machine.
#
# Restoring is site/content/docs/backup.md ("Back up and restore" in the
# documentation): the files are the ones its commands read.
#
# The volumes are read through the containers that exist, with the image the
# app runs: nothing is built or pulled, whichever way the installation was
# started (plain compose, COMPOSE_FILE, deploy/deploy.sh).
#
# Settings (environment or the .env file next to docker-compose.yml):
#   COMPOSE_FILE       the compose files of the installation, as compose reads
#                      it; when set, it alone decides
#   ARCHIVIST_COMPOSE_OVERLAYS  otherwise: extra compose files, space-separated,
#                      as for deploy/deploy.sh (deploy/compose.s3.yml adds s3.tgz)
#   BACKUP_KEEP        keep only the newest N backups in the target directory
#                      (default: keep all)
#   COMPOSE            default "docker compose"; "podman compose" is meant to work
#                      too (tested with docker only).
#                      Its first word is also the engine that inspects and
#                      runs containers, so a stand-alone docker-compose does not
set -euo pipefail
shopt -s inherit_errexit
umask 077

# The target is the caller's path: make it absolute before leaving their
# directory, or a relative one would land inside the checkout.
target="${1:-$HOME/archivist-backup}"
case "$target" in /*) ;; *) target="$PWD/$target" ;; esac

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(dirname "$here")"
cd "$root"

[ -f docker-compose.yml ] || { echo "backup: run from the checkout that holds docker-compose.yml" >&2; exit 1; }

# .env next to docker-compose.yml: compose reads it, so does this script. What
# the caller set in the environment wins over the file, as it does for compose.
settings=(BACKUP_KEEP COMPOSE COMPOSE_FILE ARCHIVIST_COMPOSE_OVERLAYS)
declare -A given=()
for name in "${settings[@]}"; do
  if [ -n "${!name+set}" ]; then given[$name]="${!name}"; fi
done
if [ -f .env ]; then
  set -a
  # shellcheck disable=SC1091 # operator-provided, not part of the repository
  . ./.env
  set +a
fi
for name in "${!given[@]}"; do
  export "$name=${given[$name]}"
done

keep="${BACKUP_KEEP:-}"
if [ -n "$keep" ]; then
  case "$keep" in *[!0-9]*) echo "backup: BACKUP_KEEP=$keep: want a whole number" >&2; exit 1 ;; esac
  [ "${#keep}" -le 6 ] || { echo "backup: BACKUP_KEEP=$keep: too large" >&2; exit 1; }
  keep=$((10#$keep))
  [ "$keep" -ge 1 ] || { echo "backup: BACKUP_KEEP=0 would delete the backup just made; leave it unset to keep all" >&2; exit 1; }
fi

read -r -a compose <<<"${COMPOSE:-docker compose}"
engine="${compose[0]}"
if [ -z "${COMPOSE_FILE:-}" ]; then
  compose+=(-f docker-compose.yml)
  read -r -a overlays <<<"${ARCHIVIST_COMPOSE_OVERLAYS:-}"
  for f in "${overlays[@]}"; do compose+=(-f "$f"); done
fi
# dc and eng run compose and the engine WITHOUT the lock's descriptor (9, see
# below): podman's container monitor would inherit it from a `start` and hold
# the lock for as long as the server runs.
dc() { "${compose[@]}" "$@" 9>&-; }
eng() { "$engine" "$@" 9>&-; }

# The object store of deploy/compose.s3.yml is part of the installation when
# the compose files know a service s3 (checked against what the app really
# uses further down).
s3=0
services="$(dc config --services 2>/dev/null)" || services=""
if grep -qx s3 <<<"$services"; then s3=1; fi

log() { printf '%s %s\n' "$(date +%H:%M:%S)" "$*"; }

# service_id SERVICE: the id of the service's own container, running or not
# — not of a one-off `compose run` container, which `ps` lists as well.
# Empty when there is none (or it cannot be told: the callers refuse then).
service_id() {
  local id
  for id in $(dc ps -aq "$1"); do
    if [ "$(eng inspect --format '{{index .Config.Labels "com.docker.compose.oneoff"}}' "$id")" = False ]; then
      printf '%s\n' "$id"
      return 0
    fi
  done
}

# active ID: the container is doing or may do something (running, restarting,
# paused) — anything but created, exited or dead. A state that cannot be read
# ends the run: guessing "stopped" would archive a volume in use.
active() {
  local state
  state="$(eng inspect --format '{{.State.Status}}' "$1")" || state=""
  case "$state" in
    created | exited | dead) return 1 ;;
    '') echo "backup: cannot read the state of container $1" >&2; exit 1 ;;
  esac
}

# archive_volume ID FILE: tar the /data of the (stopped) container ID into
# FILE with the app's image — the object store's own image has no tar — and
# check that the archive reads to its end. The helper reads the volume as
# root, so it gets it read-only and no network.
archive_volume() {
  eng run --rm --user 0 --network none --volumes-from "$1:ro" --entrypoint tar "$app_image" czf - -C /data . >"$2"
  tar tzf "$2" >/dev/null
}

app_id="$(service_id app)"
[ -n "$app_id" ] || { echo "backup: the app service has no container; start the installation first (docker compose up -d)" >&2; exit 1; }
app_image="$(eng inspect --format '{{.Image}}' "$app_id")"
db_id="$(service_id db)"
s3_id=""
if [ "$s3" = 1 ]; then
  s3_id="$(service_id s3)"
  [ -n "$s3_id" ] || { echo "backup: the s3 service has no container; start the installation once with the overlay" >&2; exit 1; }
fi

# Where the app keeps its files. In the compose project's own store: that
# volume must be in the backup, so the compose files have to know the service.
# In a bucket elsewhere: this script cannot reach it.
s3_endpoint="$(eng inspect --format '{{range .Config.Env}}{{println .}}{{end}}' "$app_id" | sed -n 's/^BLOB_S3_ENDPOINT=//p' | head -1)"
external_bucket=0
case "$s3_endpoint" in
  '') ;;
  http://s3:* | http://s3 | http://s3/*)
    if [ "$s3" = 0 ]; then
      echo "backup: the server stores its files in the compose project's object store (BLOB_S3_ENDPOINT=$s3_endpoint)," >&2
      echo "        but the compose files this script was given have no service s3. Set COMPOSE_FILE or" >&2
      echo "        ARCHIVIST_COMPOSE_OVERLAYS=deploy/compose.s3.yml in .env, as the installation was started." >&2
      exit 1
    fi
    ;;
  *) external_bucket=1 ;;
esac

if [ -z "$db_id" ] || [ "$(eng inspect --format '{{.State.Status}}' "$db_id")" != running ]; then
  echo "backup: the db service is not running; start the installation first (docker compose up -d)" >&2
  exit 1
fi

stamp="$(date -u +%Y%m%dT%H%M%SZ)"
mkdir -p "$target"
target="$(cd "$target" && pwd -P)" # the directory itself, should the path be a link to it
# One backup at a time per target: a second run would find the server stopped,
# leave it so, and have it started under its archive by the first one's end.
command -v flock >/dev/null || { echo "backup: flock (util-linux) is needed" >&2; exit 1; }
exec 9>"$target/.lock"
flock -n 9 || { echo "backup: another backup into $target is running" >&2; exit 1; }
dir="$target/$stamp"
mkdir "$dir" # fails if it exists: never write into an earlier backup

# What was running is started again, also when a step fails; a backup that
# did not complete is removed, so that every directory in the target is whole.
app_was_running=0
s3_was_running=0
done_ok=0
finish() {
  status=$?
  # A server that stays down is a failure of the run, whatever the backup became.
  if [ "$s3_was_running" = 1 ] && ! dc start s3 >/dev/null; then
    echo "backup: could NOT start s3 again" >&2
    [ "$status" != 0 ] || status=1
  fi
  if [ "$app_was_running" = 1 ] && ! dc start app >/dev/null; then
    echo "backup: could NOT start the server (app) again" >&2
    [ "$status" != 0 ] || status=1
  fi
  if [ "$done_ok" != 1 ]; then
    rm -rf -- "$dir"
    echo "backup: failed; nothing was kept in $dir" >&2
  fi
  exit "$status"
}
trap finish EXIT

if active "$app_id"; then
  app_was_running=1
  log "stopping the server"
  dc stop app >/dev/null
fi

log "dumping the database"
dc exec -T db pg_dump -U archivist -Fc archivist >"$dir/db.dump"
# The dump is whole if pg_restore can read all of it (as SQL, to nowhere; in
# the db container: the host needs no PostgreSQL tools).
dc exec -T db pg_restore -f /dev/null <"$dir/db.dump"

log "archiving the data volume"
archive_volume "$app_id" "$dir/data.tgz"

if [ "$s3" = 1 ]; then
  log "archiving the object store's volume"
  if active "$s3_id"; then
    s3_was_running=1
    dc stop s3 >/dev/null
  fi
  archive_volume "$s3_id" "$dir/s3.tgz"
fi

if [ -f .env ]; then cp .env "$dir/env"; fi

# Whatever started the server meanwhile (a deploy, a restart policy, a person)
# wrote after the dump: the files and the database may no longer fit.
if active "$app_id" || { [ -n "$s3_id" ] && active "$s3_id"; }; then
  echo "backup: the server or the object store was started while the backup ran; the backup is not consistent" >&2
  exit 1
fi

# Under another name first: SHA256SUMS marks a backup as complete, so it must
# not exist before it is whole (the glob does not match a dotfile).
(cd "$dir" && sha256sum -- * >.SHA256SUMS.tmp && mv .SHA256SUMS.tmp SHA256SUMS)
done_ok=1
log "backup written to $dir ($(du -sh "$dir" | cut -f1))"
if [ "$external_bucket" = 1 ]; then
  log "NOT in this backup: the files in the bucket at $s3_endpoint; back it up with that store's tools"
fi

if [ -n "$keep" ]; then
  # Only directories this script names (a UTC timestamp) and completed (they
  # hold SHA256SUMS), oldest first: a leftover of a killed run neither counts
  # as a backup nor is it removed here.
  whole=()
  while IFS= read -r d; do
    if [ -f "$d/SHA256SUMS" ]; then whole+=("$d"); fi
  done < <(find "$target" -mindepth 1 -maxdepth 1 -type d -name '[0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9]T[0-9][0-9][0-9][0-9][0-9][0-9]Z' | sort)
  old=()
  if [ "${#whole[@]}" -gt "$keep" ]; then old=("${whole[@]:0:${#whole[@]}-keep}"); fi
  for d in "${old[@]}"; do
    log "removing old backup $d"
    rm -rf -- "$d"
  done
fi
