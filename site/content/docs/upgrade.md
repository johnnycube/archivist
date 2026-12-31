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
steps below is on this page: for the way [from 0.1.1](#from-011), and before that [from 0.1.0](#from-010).

## Steps

1. Read the list of changes, and the notes for the new release on this page.
2. [Back up](/docs/backup/) the database and the files.
3. Get the Compose files of the release: `git fetch --tags && git checkout v{{< version >}}`. Git refuses if you changed
   one of its files. Put changes into [`compose.local.yml`](/docs/configuration/#a-compose-file-of-your-own) instead.
4. Set the image in `.env`: `ARCHIVIST_IMAGE=ghcr.io/johnnycube/archivist:{{< version >}}`.
5. Run `docker compose up -d` and check `curl http://localhost:8080/readyz`.

The footer shows the version that runs when you are logged in, and **About** next to it shows the build. On the server,
`docker compose exec app /app/archivist -version` prints the version too.

If the release improved an importer, open **Import** and press **Reprocess** on the imports it concerns. The stored ZIPs
are read again; you need no new export.

A new index over the events makes writing wait while it is built. With 600,000 short events this took the project half a
second for a timeline index and 1.5 seconds for the search index; long texts take longer.

PostgreSQL has its own versions. This release uses PostgreSQL 16, and a database of one major version cannot be opened
by the next one: if a release changes it, dump the database before and restore it after, as for a backup.

## From 0.2.0

Nothing beyond the steps above. 0.2.1 changes neither the database nor the settings.

## From 0.1.1

Version 0.2.0 changes the database schema. Once its server has started, the way back is the [backup](/docs/backup/).

**Look for `POSTGRES_PASSWORD` in your `.env`.** 0.1.1 ignored it, and the database was created with the password
`archivist`. Now the server logs in with the value in that line. If your database has the old password, remove the
line, or give the database the new one before you start the server:

```sh
docker compose exec db psql -U archivist -c "ALTER USER archivist PASSWORD '...'"
```

Only letters and digits work in it. With another character, such as the `/` in many generated passwords, the server may
not start; choose a new one then.

**Make the backup [by hand](/docs/backup/#back-up-by-hand).** The script `deploy/backup.sh` comes with 0.2.0, so you do
not have it before step 3.

**Check the space your users take.** Pictures and other files from an export now count against `MAX_USER_ARCHIVE_GB`
while an import runs, and an import that would go over it stops. If somebody is close to the 50 GiB of the default,
raise it before you reprocess.

**Check the proxy.** One address may now make 1200 requests to the API in a minute. If
[`TRUSTED_PROXIES`](/docs/configuration/) is not set behind a proxy, all users share that number. `API_RATE_LIMIT` changes it.

**If people log in through a provider and have no password,** they confirm a first password, changes to their
logins and the deletion of the account by logging in again. If the provider never says when somebody logged in, they cannot; there is a
[setting](/docs/oidc/) for such a provider.

**Reprocess what is read better now.** These imports get new events from the ZIP that is already stored:

- Google Takeout: Gmail, Calendar, Contacts and the Play Store, and My Activity and the YouTube history if you
  exported them as HTML. A mailbox can add a very large number of events.
- Instagram: the collections of saved posts.

Events of other imports stay as they are. Only what has an extremely long name or id, of more than 512 bytes, can get
another id and be replaced when it is reprocessed.

**Look at your `compose.local.yml`.** The server's file system is now read-only except for `/data` and `/tmp`, and the
container has no capabilities. A program of yours in it cannot write elsewhere, and with `user: root` the server may not
be able to write to `/data`, which belongs to user 10001.

**If a program of yours uses the API:** `POST /api/auth/oidc/{id}/link` now needs a JSON body with the password, and an
address under `/api/` that does not exist answers 404 instead of the web page. See [the API](/docs/api/).

## From 0.1.0

Do what is said here first, then what is said [from 0.1.1](#from-011). Go through these points
before you start with the steps.

**Read your `.env`.** The Compose file of 0.1.0 passed five settings to the server and ignored the rest. Now every line
counts, also one you tried out and forgot. Remove what you do not want. Look for these:

- `SEED_DEMO=force` creates the account `demo` with the password `demo` in your database.
- `BLOB_S3_ENDPOINT` switches to the object store. Files on the disk are missing on the timeline until you
  [move them](/docs/storage/#move-existing-files-to-s3).
- `ARCHIVIST_OIDC_PROVIDERS` switches on logins through a provider, which may also create accounts, see
  [Who gets which account](/docs/oidc/#who-gets-which-account).
- A value the server cannot use now stops it, with the message
  [invalid configuration](/docs/troubleshooting/#invalid-configuration).

If you passed all of `.env` with `env_file` in `compose.local.yml`, nothing changes for you. You can remove that line.

**Check Docker Compose.** It has to be 2.24 or newer, see `docker compose version`.

**Check who reads the stored files.** If `/data` is a directory of the host, the server closes `blobs/` in it to other
users when it starts. A backup job has to run as root or as user 10001 from then on. Copies made earlier keep their
mode, so look at who can read those.

**If you ran the Compose file of `main`** with PostgreSQL 18 or 19 and a changed volume path, dump the database before
you get the new files. PostgreSQL 16 cannot read the compressed format of newer versions, so write plain SQL:

```sh
umask 077
mkdir -p ~/archivist-backup
docker compose stop app
docker compose exec -T db pg_dump -U archivist archivist > ~/archivist-backup/db.sql
```

After steps 3 and 4, remove the containers with `docker compose down` and the volume of the database with
`docker volume rm`; `docker volume ls` shows it with a name that ends in `_pgdata`. Then load the dump into the new, empty
database and go on with step 5:

```sh
docker compose up -d --wait db
docker compose exec -T db psql -U archivist -d archivist < ~/archivist-backup/db.sql
```

`unrecognized configuration parameter "transaction_timeout"` is the only error you should see. It names a setting that
16 does not have, and does no harm.

## With the deploy script

`deploy/deploy.sh` does steps 4 and 5 and waits until the server is ready:

```console
$ deploy/deploy.sh {{< version >}}
…
00:41:13 waiting up to 120s for http://127.0.0.1:8080/readyz
00:41:15 ready: ok
00:41:15 done; roll back with: deploy/deploy.sh <previous tag>
```

If [cosign](https://docs.sigstore.dev/cosign/) is installed, the script verifies the image's signature first and then
starts exactly the image that was verified, by its digest. A signature that does not verify stops it before anything
changes. Without cosign, or for an image whose signer it does not know, it says that the image was not verified and
goes on; `VERIFY_SIGNATURE=1` in `.env` makes that an error. Only the script verifies: a `docker compose up` of your own
pulls the tag as it is.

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

The images are signed without a key of their own, with the identity of the release workflow. The deploy script checks
that for you (above); by hand, with [cosign](https://docs.sigstore.dev/cosign/):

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

If you set [`SECRETS_KEY`](/docs/configuration/), a server from before that setting cannot read the two-factor secrets
that were encrypted since. On such a server, the accounts concerned cannot log in with their password until you run
`disable-2fa` for them.
