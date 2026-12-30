#!/usr/bin/env sh
# The Helm chart (deploy/helm/archivist) lints, renders with every value file
# under its ci/ directory, refuses what it must refuse, and names the release
# this tree is (frontend/package.json): a release that forgot the chart would
# install the previous image.
set -eu
root="$(cd "$(dirname "$0")/.." && pwd)"
chart="$root/deploy/helm/archivist"
status=0

app="$(sed -nE 's/^appVersion: "([^"]+)"$/\1/p' "$chart/Chart.yaml")"
release="$(sed -nE 's/^  "version": "([^"]+)",$/\1/p' "$root/frontend/package.json")"
if [ -z "$app" ] || [ "$app" != "$release" ]; then
	echo "chart: Chart.yaml appVersion is ${app:-?}, frontend/package.json says ${release:-?}" >&2
	status=1
fi

for values in "$chart"/ci/*-values.yaml; do
	helm lint --strict --quiet "$chart" -f "$values" || status=1
	helm template check "$chart" -f "$values" >/dev/null || status=1
done

# What must not render: no database, a setting the chart owns, an unknown value.
refuses() {
	what="$1"
	shift
	if helm template check "$chart" "$@" >/dev/null 2>&1; then
		echo "chart: renders although $what" >&2
		status=1
	fi
}
min="$chart/ci/minimal-values.yaml"
refuses "no database secret is named"
refuses "env sets DATABASE_URL" -f "$min" --set env.DATABASE_URL=x
refuses "env sets ADDR" -f "$min" --set env.ADDR=:1
refuses "a value is unknown" -f "$min" --set nonsense=1
refuses "env sets DATA_DIR" -f "$min" --set env.DATA_DIR=/x
refuses "env carries a secret" -f "$min" --set-string env.SMTP_PASSWORD=x
refuses "the ingress has no host" -f "$min" --set ingress.enabled=true --set metrics.allowOpen=true
refuses "the ingress host is no host name" -f "$min" --set ingress.enabled=true --set metrics.allowOpen=true --set-string "ingress.host=https://a b/"
refuses "an Ingress publishes /metrics without a token" -f "$min" --set ingress.enabled=true --set ingress.host=a.example.org
refuses "a LoadBalancer publishes /metrics without a token" -f "$min" --set service.type=LoadBalancer
refuses "a pod label of the selector is overridden" -f "$min" --set-string 'podLabels.app\.kubernetes\.io/name=x'

# The number of trusted proxies follows the Ingress unless the values say it.
proxies() {
	helm template check "$chart" -f "$min" "$@" | grep -A1 'name: TRUSTED_PROXIES' | sed -nE 's/^ *value: "([0-9]+)"$/\1/p'
}
expect() {
	if [ "$2" != "$3" ]; then
		echo "chart: TRUSTED_PROXIES is '$2' $1, want '$3'" >&2
		status=1
	fi
}
expect "without an Ingress" "$(proxies)" 0
expect "with a LoadBalancer" "$(proxies --set service.type=LoadBalancer --set metrics.allowOpen=true)" 0
expect "with an Ingress" "$(proxies --set ingress.enabled=true --set ingress.host=a.example.org --set metrics.allowOpen=true)" 1
expect "when the values say 3" "$(proxies --set trustedProxies=3)" 3
expect "when env says 5" "$(proxies --set-string env.TRUSTED_PROXIES=5)" 5

# One pod that holds nothing it does not need, with the chart's defaults
# (podSecurityContext and securityContext are the operator's to change).
out="$(helm template check "$chart" -f "$chart/ci/full-values.yaml" --show-only templates/deployment.yaml)"
for want in "  replicas: 1" "    type: Recreate" "      automountServiceAccountToken: false" "            readOnlyRootFilesystem: true" "        runAsNonRoot: true" "            allowPrivilegeEscalation: false"; do
	if ! printf '%s\n' "$out" | grep -qxF "$want"; then
		echo "chart: the rendered Deployment lacks '$want'" >&2
		status=1
	fi
done
exit "$status"
