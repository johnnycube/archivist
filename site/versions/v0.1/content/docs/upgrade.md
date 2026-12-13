---
title: Upgrade Archivist
linkTitle: Upgrade
description: Upgrade an Archivist installation to a new release with Docker Compose, verify the signed image, and go back if it fails.
weight: 88
---

To upgrade Archivist, make a backup, check out the tag of the new release and start its image. The server updates the
database schema when it starts, and there is no way to undo that, so the [backup](/docs/backup/) is your way back.

Archivist {{< version >}} is the newest release these pages know, and 0.1.0 was the first one. The list of changes of each
release is on [GitHub](https://github.com/johnnycube/archivist/releases). What you have to do for a release beyond the
steps below is on this page; so far there is nothing.

## Steps

1. Read the list of changes, and the notes for the new release on this page.
2. [Back up](/docs/backup/) the database and the files.
3. Get the Compose files of the release, here with 0.2.0 as an example: `git fetch --tags && git checkout v0.2.0`. Git
   refuses if you changed one of its files. Put changes into `compose.local.yml` instead.
4. Set the image in `.env`: `ARCHIVIST_IMAGE=ghcr.io/johnnycube/archivist:0.2.0`.
5. Run `docker compose up -d` and check `curl http://localhost:8080/readyz`.

`docker compose exec app /app/archivist -version` prints the version that runs.

If the release improved an importer, open **Import** and press **Reprocess** on the imports it concerns. The stored ZIPs
are read again; you need no new export.

A new index over the events makes writing wait while it is built. With 600,000 short events this took the project half a
second for a timeline index and 1.5 seconds for the search index; long texts take longer.

PostgreSQL has its own versions. This release uses PostgreSQL 16, and a database of one major version cannot be opened
by the next one: if a release changes it, dump the database before and restore it after, as for a backup.

## With the deploy script

`deploy/deploy.sh` does steps 4 and 5 and waits until the server is ready:

```console
$ deploy/deploy.sh 0.1.0
…
00:41:13 waiting up to 120s for http://127.0.0.1:8080/readyz
00:41:15 ready: ok
00:41:15 done; roll back with: deploy/deploy.sh <previous tag>
```

It ignores `COMPOSE_FILE`; name additional files in `ARCHIVIST_COMPOSE_OVERLAYS`, separated by spaces. It also takes
`ARCHIVIST_IMAGE` from `.env` over the version you give it, so remove that line if you use the script.

The script refuses to start if Docker has a volume whose name ends in `miniodata` while the object store is not switched
on:

```text
deploy: an S3 data volume (miniodata) exists but the S3 overlay is not enabled.
```

It looks at all volumes of the machine, so the one it found can belong to another project that runs MinIO.
`docker volume ls` shows whose it is. In that case use the steps above, not the script.

## Verify the image

The images are signed without a key of their own, with the identity of the release workflow. With
[cosign](https://docs.sigstore.dev/cosign/):

```sh
cosign verify ghcr.io/johnnycube/archivist:{{< version >}} \
  --certificate-identity-regexp '^https://github.com/johnnycube/archivist/\.github/workflows/release\.yml@' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

## Go back

If the release did not change the database schema, check out the old tag, set `ARCHIVIST_IMAGE` in `.env` back to the old
version and run `docker compose up -d`.

If it did, the old server cannot use the new database. Go back to the [backup](/docs/backup/) you made before:

1. Remove the stack with its volumes: `docker compose down -v`. This deletes the database, `/data` and, if you use the
   store of the Compose file, the volume `miniodata` with the bucket. Be sure that the backup contains all you need.
2. Check out the old tag, and set `ARCHIVIST_IMAGE` in `.env` back to the old version.
3. [Restore](/docs/backup/#restore) the database, `/data` and the bucket.
