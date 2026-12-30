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
# refuses <what> <words of the expected message> <helm arguments>: a refusal
# for another reason (a renamed value, a typo here) does not count.
refuses() {
	what="$1"
	why="$2"
	shift 2
	if err="$(helm template check "$chart" "$@" 2>&1 >/dev/null)"; then
		echo "chart: renders although $what" >&2
		status=1
	elif ! printf '%s\n' "$err" | grep -qF "$why"; then
		echo "chart: refused when $what, but not for that reason: $err" >&2
		status=1
	fi
}
pub="--set ingress.enabled=true --set ingress.host=a.example.org"
min="$chart/ci/minimal-values.yaml"
refuses "no database secret is named" "database.existingSecret is required"
refuses "a value is unknown" "additional properties 'nonsense' not allowed" -f "$min" --set nonsense=1
for name in DATABASE_URL ADDR DATA_DIR; do
	refuses "env sets $name" "the chart sets this itself" -f "$min" --set-string "env.$name=x"
done
for name in SMTP_PASSWORD METRICS_TOKEN SECRETS_KEY SECRETS_KEY_PREVIOUS BLOB_S3_SECRET_KEY ARCHIVIST_OIDC_X_CLIENT_SECRET; do
	refuses "env carries $name" "a secret does not belong in the values" -f "$min" --set-string "env.$name=x"
done
refuses "the ingress has no host" "ingress.host is required" -f "$min" --set ingress.enabled=true --set metrics.allowOpen=true
for host in "https://a b/" "*" "*a.example.org" "A.example.org"; do
	refuses "the ingress host is '$host'" "/ingress/host" -f "$min" --set ingress.enabled=true --set metrics.allowOpen=true --set-string "ingress.host=$host"
done
# shellcheck disable=SC2086 # $pub is flags, split on purpose
refuses "an Ingress publishes /metrics without a token" "metrics.existingSecret is required" -f "$min" $pub
for type in LoadBalancer NodePort; do
	refuses "a $type publishes /metrics without a token" "metrics.existingSecret is required" -f "$min" --set service.type=$type
done
refuses "a pod label of the selector is overridden" "is the chart's own" -f "$min" --set-string 'podLabels.app\.kubernetes\.io/name=x'
# A setting that only looks like a secret's name passes.
helm template check "$chart" -f "$min" --set-string env.ARCHIVIST_OIDC_TOKENS_ISSUER=https://x >/dev/null || status=1
helm template check "$chart" -f "$min" --set metrics.allowOpen=true --set ingress.enabled=true --set-string 'ingress.host=*.example.org' >/dev/null || status=1

# The number of trusted proxies follows the Ingress unless the values say it.
proxies() {
	helm template check "$chart" -f "$min" "$@" | sed -n '/name: "TRUSTED_PROXIES"/{n;s/^ *value: "\(.*\)"$/[\1]/p;}'
}
expect() {
	if [ "$2" != "$3" ]; then
		echo "chart: TRUSTED_PROXIES is '$2' $1, want '$3'" >&2
		status=1
	fi
}
open="--set metrics.allowOpen=true"
# shellcheck disable=SC2086 # $pub and $open are flags, split on purpose
{
	expect "without an Ingress" "$(proxies)" "[0]"
	expect "with a LoadBalancer" "$(proxies --set service.type=LoadBalancer $open)" "[0]"
	expect "with an Ingress" "$(proxies $pub $open)" "[1]"
	expect "with an Ingress when the values say 0" "$(proxies $pub $open --set trustedProxies=0)" "[0]"
	expect "when the values say 3" "$(proxies --set trustedProxies=3)" "[3]"
	expect "when env says 5" "$(proxies --set-string env.TRUSTED_PROXIES=5)" "[5]"
	# An empty value in env is a value: it must not fall back to the chart's 1.
	expect "with an Ingress when env blanks it" "$(proxies $pub $open --set-string env.TRUSTED_PROXIES=)" "[]"
}

# One pod that holds nothing it does not need, with the chart's defaults
# (podSecurityContext and securityContext are the operator's to change).
out="$(helm template check "$chart" -f "$chart/ci/full-values.yaml" --show-only templates/deployment.yaml)"
for want in "  replicas: 1" "    type: Recreate" "      automountServiceAccountToken: false" "            readOnlyRootFilesystem: true" "        runAsNonRoot: true" "            allowPrivilegeEscalation: false" "              - ALL" "          type: RuntimeDefault"; do
	if ! printf '%s\n' "$out" | grep -qxF "$want"; then
		echo "chart: the rendered Deployment lacks '$want'" >&2
		status=1
	fi
done
# The token reaches the pod, and the claim outlives the release.
if ! printf '%s\n' "$out" | grep -qxF '            - name: METRICS_TOKEN'; then
	echo "chart: metrics.existingSecret does not become METRICS_TOKEN" >&2
	status=1
fi
if ! helm template check "$chart" -f "$min" --show-only templates/pvc.yaml | grep -qxF '    helm.sh/resource-policy: keep'; then
	echo "chart: the data claim is not kept on uninstall" >&2
	status=1
fi
for name in securityContext podSecurityContext; do
	printf '%s:\n' "$name" >"${TMPDIR:-/tmp}/archivist-chart-null.yaml"
	refuses "$name is an empty key" "must be a map" -f "$min" -f "${TMPDIR:-/tmp}/archivist-chart-null.yaml"
done
rm -f "${TMPDIR:-/tmp}/archivist-chart-null.yaml"
exit "$status"
