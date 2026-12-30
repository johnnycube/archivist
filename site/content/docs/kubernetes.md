---
title: Run Archivist on Kubernetes
linkTitle: Kubernetes
description: Install Archivist with its Helm chart - one pod, one data volume, your PostgreSQL database - and create the first account.
weight: 65
---

The repository has a Helm chart in `deploy/helm/archivist`. It runs the published image as one pod with one data
volume. It installs no database: you give it a PostgreSQL 16 (or newer) that you run or rent.

You need Helm (the chart is checked with Helm 4.3) and a checkout of the repository at the release you want to run.

## Install

1. Put the database's connection string into a Secret, and a token for the metrics into another:

   ```bash
   kubectl create namespace archivist
   kubectl -n archivist create secret generic archivist-db \
     --from-literal=DATABASE_URL='postgres://archivist:PASSWORD@HOST:5432/archivist?sslmode=require'
   kubectl -n archivist create secret generic archivist-metrics \
     --from-literal=METRICS_TOKEN="$(openssl rand -hex 24)"
   ```

2. Write your settings into a file, `values.yaml`:

   ```yaml
   database:
     existingSecret: archivist-db
   publicURL: https://archive.example.org
   metrics:
     existingSecret: archivist-metrics
   ingress:
     enabled: true
     className: nginx
     host: archive.example.org
     tlsSecret: archive-example-org-tls
     annotations:
       nginx.ingress.kubernetes.io/proxy-body-size: "0"
       nginx.ingress.kubernetes.io/proxy-request-buffering: "off"
   persistence:
     size: 100Gi
   ```

   `tlsSecret` names a TLS Secret that you or cert-manager create; without the value the controller answers with its
   default certificate.

3. Install the chart and create the first account (signup is closed by default):

   ```bash
   helm -n archivist install archivist deploy/helm/archivist -f values.yaml --wait
   kubectl -n archivist exec deploy/archivist -- /app/archivist admin create-user -email you@example.org
   ```

   The command prints a password once.

## Settings

The file `deploy/helm/archivist/values.yaml` describes every value. The important ones:

| Value | Meaning |
|---|---|
| `database.existingSecret` | Required. The Secret with `DATABASE_URL`. |
| `publicURL` | The address people open. Passkeys, logins through a provider and password reset mails need it. |
| `metrics.existingSecret` | The Secret with `METRICS_TOKEN`. Required with an Ingress or a Service of another type than `ClusterIP`: `/metrics` answers everybody without a token, and the Ingress routes every path. `metrics.allowOpen: true` says you block the path yourself. |
| `trustedProxies` | How many proxies stand in front of the pod. Unset, it is `1` with the chart's Ingress and `0` without. Set it when more stands in front, or when another proxy than the chart's Ingress forwards to the Service. Too high a number lets a client choose its own address and so its own rate limits. See [Reverse proxy](/docs/production/#tell-the-server-about-the-proxy). |
| `env` | Any other setting of [Configuration](/docs/configuration/) as a plain variable, for example `ALLOW_SIGNUP: "1"`. |
| `envFromSecrets` | Names of Secrets whose keys become variables. Use them for `SECRETS_KEY`, `SMTP_PASSWORD`, `BLOB_S3_SECRET_KEY` and the client secrets of login providers; `env` refuses such names. A name that the chart or `env` sets wins over the same name in such a Secret. |
| `persistence.size` | The size of the data volume. It holds every uploaded export and its media, unless you configure an [S3 store](/docs/storage/) through `env` (its two keys through `envFromSecrets`). |
| `image.tag`, `image.digest` | Another release than the chart's own, or an image pinned by digest. |

Uploads are large (8 GiB per request by default). Your ingress controller must allow that size; the example above shows
the annotations for ingress-nginx.

## What the chart sets up

- **One pod.** The Deployment has one replica and replaces the pod on an update instead of starting a second one. Do not
  scale it: uploads are staged on the pod's volume, and the limits on logins and requests are counted in its memory.
  An update therefore means a short downtime; a running import continues afterwards.
- **A confined container.** It runs as an unprivileged user with a read-only file system and no capabilities, and it
  gets no token for the Kubernetes API.
- **Probes.** `/healthz` says the process runs, `/readyz` that the database answers (and the S3 store, if you use one).
- **A volume that stays.** `helm uninstall` keeps the data volume (`persistence.keepOnUninstall`). Delete the claim
  yourself if you want the data gone. A later install finds the volume again only under the same release name in the
  same namespace; under another name (also after a change of `nameOverride` or `fullnameOverride`) it starts with an empty volume while the database still lists the old files. Name
  the old claim in `persistence.existingClaim` then.

The chart creates no NetworkPolicy and no ServiceMonitor. Every pod in the cluster can reach the Service directly; if
others share your cluster, admit only the ingress controller with a NetworkPolicy. Scrape `/metrics` on the Service's
port with the token, see [Reverse proxy](/docs/production/#watch-it).

## Update

Check [Upgrade](/docs/upgrade/) first, then check out the new release and run:

```bash
helm -n archivist upgrade archivist deploy/helm/archivist -f values.yaml
```

The server applies database migrations when it starts.

## Back up

Back up the database (`pg_dump`) and the data volume together, as [Backup](/docs/backup/) describes; the script there is
for the Compose setup, the two parts are the same.
