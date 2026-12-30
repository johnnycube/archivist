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
refuses "the ingress has no host" -f "$min" --set ingress.enabled=true

# One pod that holds nothing it does not need, whatever the values say.
out="$(helm template check "$chart" -f "$chart/ci/full-values.yaml")"
for want in "replicas: 1" "type: Recreate" "automountServiceAccountToken: false" "readOnlyRootFilesystem: true" "runAsNonRoot: true" "allowPrivilegeEscalation: false"; do
	if ! printf '%s\n' "$out" | grep -qF "$want"; then
		echo "chart: the rendered Deployment lacks '$want'" >&2
		status=1
	fi
done
exit "$status"
