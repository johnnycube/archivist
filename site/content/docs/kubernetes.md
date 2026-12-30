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

1. Put the database's connection string into a Secret:

   ```bash
   kubectl create namespace archivist
   kubectl -n archivist create secret generic archivist-db \
     --from-literal=DATABASE_URL='postgres://archivist:PASSWORD@HOST:5432/archivist?sslmode=require'
   ```

2. Write your settings into a file, `values.yaml`:

   ```yaml
   database:
     existingSecret: archivist-db
   publicURL: https://archive.example.org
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

3. Install the chart and create the first account (signup is closed by default):

   ```bash
   helm -n archivist install archivist deploy/helm/archivist -f values.yaml
   kubectl -n archivist exec deploy/archivist -- /app/archivist admin create-user -email you@example.org
   ```

   The command prints a password once.

## Settings

The file `deploy/helm/archivist/values.yaml` describes every value. The important ones:

| Value | Meaning |
|---|---|
| `database.existingSecret` | Required. The Secret with `DATABASE_URL`. |
| `publicURL` | The address people open. Passkeys, logins through a provider and password reset mails need it. |
| `trustedProxies` | How many proxies stand in front of the pod. `1` fits one ingress controller. See [Reverse proxy](/docs/production/#tell-the-server-about-the-proxy). |
| `env` | Any other setting of [Configuration](/docs/configuration/) as a plain variable, for example `ALLOW_SIGNUP: "1"`. |
| `envFromSecrets` | Names of Secrets whose keys become variables. Use them for `SECRETS_KEY`, `METRICS_TOKEN`, `SMTP_PASSWORD`, `BLOB_S3_SECRET_KEY` and the client secrets of login providers. |
| `persistence.size` | The size of the data volume. It holds every uploaded export and its media, unless you configure an [S3 store](/docs/storage/) through `env`. |
| `image.tag`, `image.digest` | Another release than the chart's own, or an image pinned by digest. |

Uploads are large (8 GiB per request by default). Your ingress controller must allow that size; the example above shows
the annotations for ingress-nginx.

## What the chart sets up

- **One pod.** The Deployment has one replica and replaces the pod on an update instead of starting a second one. Do not
  scale it: uploads are staged on the pod's volume, and the limits on logins and requests are counted in its memory.
  An update therefore means a short downtime; a running import continues afterwards.
- **A confined container.** It runs as an unprivileged user with a read-only file system and no capabilities, and it
  gets no token for the Kubernetes API.
- **Probes.** `/healthz` says the process runs, `/readyz` that the database and the file store answer.
- **A volume that stays.** `helm uninstall` keeps the data volume (`persistence.keepOnUninstall`). Delete the claim
  yourself if you want the data gone.

The chart creates no NetworkPolicy and no ServiceMonitor. For metrics, set `METRICS_TOKEN` through a Secret and scrape
`/metrics` on the Service's port, see [Reverse proxy](/docs/production/#watch-it).

## Update

Check [Upgrade](/docs/upgrade/) first, then check out the new release and run:

```bash
helm -n archivist upgrade archivist deploy/helm/archivist -f values.yaml
```

The server applies database migrations when it starts.

## Back up

Back up the database (`pg_dump`) and the data volume together, as [Backup](/docs/backup/) describes; the script there is
for the Compose setup, the two parts are the same.
