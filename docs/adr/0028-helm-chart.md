# A Helm chart: one pod, your database

- Status: accepted
- Date: 2026-12-30

## Context

Archivist shipped as an image with a Compose file. People who run a
Kubernetes cluster had to write the manifests themselves, and the details
that matter are easy to miss: the server must not be scaled (uploads are
staged on its volume, rate limits and the upload gate live in its memory),
its drain on shutdown takes up to 50 s, and it needs nothing from the
Kubernetes API.

## Decision

`deploy/helm/archivist` is a Helm chart for the published image.

- **One replica, `Recreate`.** Not a value. A second pod next to the first
  would stage uploads the other cannot see and halve every limit; the
  volume is `ReadWriteOnce` anyway. An update is a short downtime.
- **No database in the chart.** `database.existingSecret` names a Secret
  with `DATABASE_URL`, and rendering fails without it. A PostgreSQL
  subchart would be a second product to keep current, and running a
  database well (backups, upgrades between major versions) is what an
  operator or a managed service is for.
- **Secrets by reference only.** The chart takes names of Secrets
  (`database.existingSecret`, `metrics.existingSecret`, `envFromSecrets`),
  and `env` refuses the names of the server's secrets: those ending in
  `_SECRET`, `_SECRET_KEY`, `_PASSWORD` or `_TOKEN` and those starting
  with `SECRETS_KEY`. It is a guard against the obvious mistake, not a
  detector (a secret under another name passes), so none end up in a values file or in the
  release's stored manifest by accident.
- **`TRUSTED_PROXIES` follows the Ingress.** Unset, it is 1 with the
  chart's Ingress and 0 without: a pod reached directly must not believe
  `X-Forwarded-For`, or a client picks its own address and with it its own
  rate limits. Compose defaults to 0 for the same reason.
- **No open `/metrics` by accident.** The Ingress routes every path and
  the server answers `/metrics` without a token unless one is set. With an
  Ingress or a Service that is not `ClusterIP`, rendering fails without
  `metrics.existingSecret`, unless `metrics.allowOpen` says the operator
  blocks the path elsewhere.
- **Plain settings pass through** `env`; the chart sets only what it has an
  opinion on (`COOKIE_SECURE=1`, `TRUSTED_PROXIES`, `MIGRATE=1`,
  `GOMEMLIMIT`, and `PUBLIC_URL` from `publicURL`) and refuses the three it relies on (`ADDR`, `DATA_DIR`,
  `DATABASE_URL`).
- **Confined as in Compose**: uid 10001, read-only root, no capabilities,
  and (explicit here, Docker's default there) seccomp `RuntimeDefault`, and a ServiceAccount of its own without a
  mounted token.
- **The data volume outlives the release** (`helm.sh/resource-policy: keep`).
- **Strict values** (`values.schema.json`, no unknown keys): a misspelt
  setting fails the install instead of being ignored.
- `scripts/check-chart.sh` (in `make lint`, Helm pinned in `mise.toml`)
  lints and renders the chart with the value files under `ci/`, checks what
  must be refused, and holds `appVersion` to the release in
  `frontend/package.json`.

## Consequences

- The chart is installed from a checkout; it is not published to a chart
  repository or as an OCI artifact yet. That needs a step in the release
  workflow.
- Inside the cluster every pod reaches the Service directly; with
  `trustedProxies` above 0 such a pod chooses its own client address. A
  NetworkPolicy that admits only the ingress controller closes that.
- No NetworkPolicy, ServiceMonitor or PodDisruptionBudget: each depends on
  the cluster (CNI, the Prometheus operator), and a disruption budget for
  one replica only blocks node drains.
- Every release bumps `appVersion` (the check fails otherwise) and, when
  the chart changed, `version`.
- CI renders the chart but installs it nowhere; it was installed by hand
  on a k3d cluster (login, import, upgrade, uninstall and reinstall on the
  kept volume) when it was written.
