#!/usr/bin/env bash
# Deploy Archivist on this host from the image the release workflow published
# (ghcr.io/johnnycube/archivist by default; any registry it pushed to).
#
#   deploy/deploy.sh [tag]            # default: latest
#   ARCHIVIST_IMAGE=registry/owner/archivist:1.2.3 deploy/deploy.sh
#
# What it does: docker login (when REGISTRY_USER/_TOKEN are set), verifies
# the image's signature with cosign and pins the deployment to the digest that
# was verified, compose pull + up with deploy/compose.registry.yml layered
# over docker-compose.yml, then waits for /readyz and says when it is
# ready.
# Settings (environment or the .env file next to docker-compose.yml):
#   ARCHIVIST_IMAGE    full image reference; overrides REGISTRY/IMAGE_NAME/tag
#   REGISTRY           default ghcr.io
#   IMAGE_NAME         default johnnycube/archivist
#   REGISTRY_USER / REGISTRY_TOKEN   login before pulling, for a private registry
#                      (package:read is enough; DOCKER_REGISTRY_GITEA_USER /
#                      _TOKEN, the older names, are read too)
#   ARCHIVIST_COMPOSE_OVERLAYS  extra compose files, space-separated, e.g.
#                      deploy/compose.s3.yml for the S3 blob store
#   VERIFY_SIGNATURE   auto (default): verify when cosign is installed and the
#                      signer is known, say so when not; 1: refuse to deploy
#                      what cannot be verified; 0: do not verify
#   COSIGN_IDENTITY_REGEXP / COSIGN_OIDC_ISSUER   who must have signed the
#                      image. Known for ghcr.io/johnnycube/archivist (its
#                      release workflow on GitHub); set both for a build of
#                      your own
#   APP_URL            default http://127.0.0.1:8080 (where /readyz answers)
#   COMPOSE            default "docker compose" (set "podman compose" or "docker-compose")
#   WAIT_SECONDS       default 120
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(dirname "$here")"
cd "$root"

# .env next to docker-compose.yml: compose reads it, so does this script.
if [ -f .env ]; then
  set -a
  # shellcheck disable=SC1091 # operator-provided, not part of the repository
  . ./.env
  set +a
fi

tag="${1:-latest}"
registry="${REGISTRY:-ghcr.io}"
image_name="${IMAGE_NAME:-johnnycube/archivist}"
registry_user="${REGISTRY_USER:-${DOCKER_REGISTRY_GITEA_USER:-}}"
registry_token="${REGISTRY_TOKEN:-${DOCKER_REGISTRY_GITEA_TOKEN:-}}"
export ARCHIVIST_IMAGE="${ARCHIVIST_IMAGE:-${registry}/${image_name}:${tag}}"
app_url="${APP_URL:-http://127.0.0.1:8080}"
wait_seconds="${WAIT_SECONDS:-120}"
read -r -a compose <<<"${COMPOSE:-docker compose}"
# The engine behind it, for what compose has no command for (login, volume ls):
# "docker compose" and "docker-compose" -> docker, "sudo podman compose" ->
# sudo podman. A stand-alone compose need not have the engine beside it: then
# the one in PATH. Options of the engine go before the word compose.
engine=()
for word in "${compose[@]}"; do
  case "$word" in
    compose) break ;;
    *-compose)
      word="${word%-compose}"
      command -v "$word" >/dev/null || word="${word##*/}"
      engine+=("$word")
      break
      ;;
    *) engine+=("$word") ;;
  esac
done
[ -n "${engine[*]}" ] || { echo "deploy: COMPOSE=${COMPOSE:-}: want for example \"docker compose\" or \"docker-compose\"" >&2; exit 1; }
compose+=(-f docker-compose.yml -f deploy/compose.registry.yml)
read -r -a overlays <<<"${ARCHIVIST_COMPOSE_OVERLAYS:-}"
s3_overlay=0
for f in "${overlays[@]}"; do
  compose+=(-f "$f")
  [ "$(basename "$f")" = compose.s3.yml ] && s3_overlay=1
done

log() { printf '%s %s\n' "$(date +%H:%M:%S)" "$*"; }

[ -f docker-compose.yml ] || { echo "deploy: run from the checkout that holds docker-compose.yml" >&2; exit 1; }

if [ -n "$registry_token" ]; then
  log "logging in to ${ARCHIVIST_IMAGE%%/*} as ${registry_user:?REGISTRY_USER is required with REGISTRY_TOKEN}"
  printf '%s' "$registry_token" | "${engine[@]}" login "${ARCHIVIST_IMAGE%%/*}" -u "$registry_user" --password-stdin
fi

# An S3 data volume from an earlier deployment, but the S3 overlay is off: the
# app would start on an empty filesystem store and every archive and photo
# would seem gone. (Earlier builds ran MinIO in docker-compose.yml.)
# Not a pipe: grep -q leaves at the first match, and with pipefail a list cut
# off that way counted as "no such volume".
volumes=""
if [ "$s3_overlay" = 0 ] && ! volumes="$("${engine[@]}" volume ls -q)"; then
  echo "deploy: \"${engine[*]} volume ls\" failed: not checked whether an S3 data volume (miniodata) of an earlier deployment exists." >&2
fi
if grep -Eq '(^|_)miniodata$' <<<"$volumes"; then
  echo "deploy: an S3 data volume (miniodata) exists but the S3 overlay is not enabled." >&2
  echo "        Set ARCHIVIST_COMPOSE_OVERLAYS=deploy/compose.s3.yml in .env to keep using it," >&2
  echo "        or remove the volume if it is no longer needed." >&2
  exit 1
fi

# The image is what runs with the archive's data: deploy only what the release
# workflow signed, and exactly that — the tag is resolved to the digest the
# signature is for, so a tag moved after the check changes nothing.
verify_signature() {
  local mode="${VERIFY_SIGNATURE:-auto}" ref="$ARCHIVIST_IMAGE" repo identity issuer out digest
  case "$mode" in
    0) return 0 ;;
    auto | 1) ;;
    *) echo "deploy: VERIFY_SIGNATURE=$mode: want auto, 1 or 0" >&2; exit 1 ;;
  esac
  repo="${ref%@*}"
  case "${repo##*/}" in *:*) repo="${repo%:*}" ;; esac
  identity="${COSIGN_IDENTITY_REGEXP:-}"
  issuer="${COSIGN_OIDC_ISSUER:-}"
  if [ "$repo" = ghcr.io/johnnycube/archivist ]; then
    identity="${identity:-^https://github\.com/johnnycube/archivist/\.github/workflows/release\.yml@}"
    issuer="${issuer:-https://token.actions.githubusercontent.com}"
  fi
  if { [ -n "$identity" ] && [ -z "$issuer" ]; } || { [ -z "$identity" ] && [ -n "$issuer" ]; }; then
    echo "deploy: set both COSIGN_IDENTITY_REGEXP and COSIGN_OIDC_ISSUER, or neither" >&2
    exit 1
  fi
  if [ -z "$identity" ] || [ -z "$issuer" ]; then
    [ "$mode" = 1 ] && { echo "deploy: VERIFY_SIGNATURE=1, but who signs $repo is not known: set COSIGN_IDENTITY_REGEXP and COSIGN_OIDC_ISSUER" >&2; exit 1; }
    log "signature not verified: $repo is not the published image and COSIGN_IDENTITY_REGEXP / COSIGN_OIDC_ISSUER are not set"
    return 0
  fi
  if ! command -v cosign >/dev/null 2>&1; then
    [ "$mode" = 1 ] && { echo "deploy: VERIFY_SIGNATURE=1, but cosign is not installed" >&2; exit 1; }
    log "signature not verified: cosign is not installed (VERIFY_SIGNATURE=1 makes this an error, 0 silences it)"
    return 0
  fi
  if ! out="$(cosign verify "$ref" --certificate-identity-regexp "$identity" --certificate-oidc-issuer "$issuer" 2>&1)"; then
    echo "deploy: the signature of $ref could not be verified; nothing was deployed. cosign said:" >&2
    printf '%s\n' "$out" | tail -5 >&2
    exit 1
  fi
  digest="$(printf '%s' "$out" | grep -o '"docker-manifest-digest":"sha256:[0-9a-f]\{64\}"' | head -1 | cut -d'"' -f4 || true)"
  [ -n "$digest" ] || { echo "deploy: cosign verified $ref but named no digest; nothing was deployed" >&2; exit 1; }
  log "signature verified: $ref is $digest"
  export ARCHIVIST_IMAGE="${repo}@${digest}"
}
verify_signature

log "deploying $ARCHIVIST_IMAGE"
"${compose[@]}" pull app
"${compose[@]}" up -d --remove-orphans

log "waiting up to ${wait_seconds}s for ${app_url}/readyz"
deadline=$((SECONDS + wait_seconds))
until curl -fsS -o /dev/null "${app_url}/readyz"; do
  if [ "$SECONDS" -ge "$deadline" ]; then
    echo "deploy: ${app_url}/readyz did not answer 200 in time; last log lines:" >&2
    "${compose[@]}" logs --tail=40 app >&2 || true
    exit 1
  fi
  sleep 2
done

log "ready: $(curl -fsS "${app_url}/healthz")"
log "done; roll back with: deploy/deploy.sh <previous tag>"
