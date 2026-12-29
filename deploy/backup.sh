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
#   COMPOSE            default "docker compose"; "podman compose" works too.
#                      Its first word is also the engine that inspects and
#                      runs containers, so a stand-alone docker-compose does not
set -euo pipefail
umask 077

# The target is the caller's path: make it absolute before leaving their
# directory, or a relative one would land inside the checkout.
target="${1:-$HOME/archivist-backup}"
case "$target" in /*) ;; *) target="$PWD/$target" ;; esac

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(dirname "$here")"
cd "$root"

[ -f docker-compose.yml ] || { echo "backup: run from the checkout that holds docker-compose.yml" >&2; exit 1; }

# .env next to docker-compose.yml: compose reads it, so does this script.
if [ -f .env ]; then
  set -a
  # shellcheck disable=SC1091 # operator-provided, not part of the repository
  . ./.env
  set +a
fi

keep="${BACKUP_KEEP:-}"
if [ -n "$keep" ]; then
  case "$keep" in *[!0-9]*) echo "backup: BACKUP_KEEP=$keep: want a whole number" >&2; exit 1 ;; esac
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
# The object store of deploy/compose.s3.yml is part of the installation when
# the compose files know a service s3 (checked against what the app really
# uses further down).
s3=0
if "${compose[@]}" config --services 2>/dev/null | grep -qx s3; then s3=1; fi

log() { printf '%s %s\n' "$(date +%H:%M:%S)" "$*"; }

running() { [ -n "$("${compose[@]}" ps -q --status running "$1" 2>/dev/null)" ]; }

# active SERVICE: its container is doing or may do something (running,
# restarting, paused) — anything but created, exited or dead.
active() {
  local id state
  id="$("${compose[@]}" ps -aq "$1" 2>/dev/null | head -1)"
  [ -n "$id" ] || return 1
  state="$("$engine" inspect --format '{{.State.Status}}' "$id")"
  case "$state" in created | exited | dead) return 1 ;; esac
}

# archive_volume SERVICE FILE: tar the /data of SERVICE's container (stopped,
# or it would change underneath) into FILE, with the app's image — the object
# store's own image has no tar — and check that the archive reads to its end.
archive_volume() {
  local id
  id="$("${compose[@]}" ps -aq "$1" | head -1)"
  [ -n "$id" ] || { echo "backup: the $1 service has no container; start the installation once first" >&2; exit 1; }
  "$engine" run --rm --user 0 --volumes-from "$id" --entrypoint tar "$app_image" czf - -C /data . >"$2"
  tar tzf "$2" >/dev/null
}

app_id="$("${compose[@]}" ps -aq app | head -1)"
[ -n "$app_id" ] || { echo "backup: the app service has no container; start the installation first (docker compose up -d)" >&2; exit 1; }
app_image="$("$engine" inspect --format '{{.Image}}' "$app_id")"

# Where the app keeps its files. In the compose project's own store: that
# volume must be in the backup, so the compose files have to know the service.
# In a bucket elsewhere: this script cannot reach it.
s3_endpoint="$("$engine" inspect --format '{{range .Config.Env}}{{println .}}{{end}}' "$app_id" | sed -n 's/^BLOB_S3_ENDPOINT=//p' | head -1)"
external_bucket=0
if [ -n "$s3_endpoint" ] && [ "$s3" = 0 ]; then
  case "$s3_endpoint" in
    http://s3:* | http://s3 | http://s3/*)
      echo "backup: the server stores its files in the compose project's object store (BLOB_S3_ENDPOINT=$s3_endpoint)," >&2
      echo "        but the compose files this script was given have no service s3. Set COMPOSE_FILE or" >&2
      echo "        ARCHIVIST_COMPOSE_OVERLAYS=deploy/compose.s3.yml in .env, as the installation was started." >&2
      exit 1
      ;;
    *) external_bucket=1 ;;
  esac
fi

running db || { echo "backup: the db service is not running; start the installation first (docker compose up -d)" >&2; exit 1; }

stamp="$(date -u +%Y%m%dT%H%M%SZ)"
mkdir -p "$target"
target="$(cd "$target" && pwd -P)" # the directory itself, should the path be a link to it
dir="$target/$stamp"
mkdir "$dir" # fails if it exists: never write into an earlier backup

# What was running is started again, also when a step fails; a backup that
# did not complete is removed, so that every directory in the target is whole.
app_was_running=0
s3_was_running=0
done_ok=0
finish() {
  status=$?
  if [ "$s3_was_running" = 1 ]; then "${compose[@]}" start s3 >/dev/null || echo "backup: could not start s3 again" >&2; fi
  if [ "$app_was_running" = 1 ]; then "${compose[@]}" start app >/dev/null || echo "backup: could not start app again" >&2; fi
  if [ "$done_ok" != 1 ]; then
    rm -rf -- "$dir"
    echo "backup: failed; nothing was kept in $dir" >&2
  fi
  exit "$status"
}
trap finish EXIT

if active app; then
  app_was_running=1
  log "stopping the server"
  "${compose[@]}" stop app >/dev/null
fi

log "dumping the database"
"${compose[@]}" exec -T db pg_dump -U archivist -Fc archivist >"$dir/db.dump"
# The dump is whole if pg_restore can read all of it (as SQL, to nowhere; in
# the db container: the host needs no PostgreSQL tools).
"${compose[@]}" exec -T db pg_restore -f /dev/null <"$dir/db.dump"

log "archiving the data volume"
archive_volume app "$dir/data.tgz"

if [ "$s3" = 1 ]; then
  log "archiving the object store's volume"
  if active s3; then
    s3_was_running=1
    "${compose[@]}" stop s3 >/dev/null
  fi
  archive_volume s3 "$dir/s3.tgz"
fi

if [ -f .env ]; then cp .env "$dir/env"; fi

(cd "$dir" && sha256sum -- * >SHA256SUMS)
done_ok=1
log "backup written to $dir ($(du -sh "$dir" | cut -f1))"
if [ "$external_bucket" = 1 ]; then
  log "NOT in this backup: the files in the bucket at $s3_endpoint; back it up with that store's tools"
fi

if [ -n "$keep" ]; then
  # Only directories this script names (a UTC timestamp), oldest first.
  mapfile -t old < <(find "$target" -mindepth 1 -maxdepth 1 -type d -name '[0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9]T[0-9][0-9][0-9][0-9][0-9][0-9]Z' | sort | head -n -"$keep")
  for d in "${old[@]}"; do
    log "removing old backup $d"
    rm -rf -- "$d"
  done
fi
