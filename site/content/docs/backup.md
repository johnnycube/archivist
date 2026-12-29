---
title: Back up and restore Archivist
linkTitle: Backup and restore
description: Commands that back up the Archivist database and the stored exports together, and restore both on an empty server.
weight: 85
---

A backup of Archivist consists of the PostgreSQL dump, the stored exports with their media, and your `.env`. Dump and
files refer to each other, so make both at the same time, with the server stopped.

## Back up with the script

`deploy/backup.sh` does the steps of the next two sections and checks the result:

```console
$ deploy/backup.sh ~/archivist-backup
21:09:32 stopping the server
21:09:33 dumping the database
21:09:33 archiving the data volume
21:09:35 backup written to /home/you/archivist-backup/20261229T200932Z (48K)
```

Each run writes a directory of its own, named after the time in UTC, with `db.dump`, `data.tgz`, `env` (your `.env`),
`s3.tgz` if the [store of the Compose file](/docs/storage/#start-an-object-store-with-compose) is in use, and
`SHA256SUMS`. The script reads the dump and the archives back before it reports success, starts the server again
whatever happens, and removes a backup that did not complete. The server is stopped for as long as the copying takes.
If something starts the server during that time, for example a deployment, the script fails, because the files and
the database may then not fit together. It also fails if it cannot start the server again.

`BACKUP_KEEP=7` in `.env` or in the environment keeps the newest seven backups in the directory and removes older ones.
The script does not encrypt, does not copy anything off the machine and does not back up a bucket that is elsewhere.
To run it every night, call it from cron or a systemd timer as the user who runs Compose.

## Back up by hand

Run this in the directory with `docker-compose.yml`. The files go to a directory outside of it, and `umask 077` makes
them readable for you alone:

```sh
umask 077
mkdir -p ~/archivist-backup
docker compose stop app
docker compose exec -T db pg_dump -U archivist -Fc archivist > ~/archivist-backup/db.dump
docker compose run --rm -T --no-deps --entrypoint tar app czf - -C /data . > ~/archivist-backup/data.tgz
cp .env ~/archivist-backup/env
docker compose start app
```

Copy `compose.local.yml` as well if you have one. The exports are ZIP files already, so `data.tgz` is about as large as
`/data` itself.

The dump and `data.tgz` contain everything your users imported, unencrypted. `.env` contains the secrets of your identity
providers and of the object store, the token for `/metrics`, and `SECRETS_KEY`, the key to the two-factor secrets in the
dump. Encrypt all of it before it leaves the machine.

## With an object store

If the files are in the [store of the Compose file](/docs/storage/#start-an-object-store-with-compose), `data.tgz` does
not contain them. Copy the volume of the store too, while both are stopped:

```sh
umask 077
docker compose stop app s3
docker run --rm --user 0 --volumes-from "$(docker compose ps -aq s3)" --entrypoint tar \
  ghcr.io/johnnycube/archivist:{{< version >}} czf - -C /data . > ~/archivist-backup/s3.tgz
docker compose start s3 app
```

The Archivist image only lends its `tar`, because the one of the store has none. If the bucket is elsewhere, back it up
with the tools of that store, also while the app is stopped.

## Restore

On an empty installation, after `git clone` and with your `.env`, but before the first start of the server. With a
backup of the script, use the files of one of its directories (`env` is the `.env`):

```sh
docker compose up -d --wait db
docker compose exec -T db pg_restore -U archivist -d archivist --clean --if-exists < ~/archivist-backup/db.dump
docker compose run --rm -T --no-deps --entrypoint tar app xzf - -C /data < ~/archivist-backup/data.tgz
docker compose up -d
```

With the store of the Compose file, fill its volume before the last command:

```sh
docker compose create s3
docker run --rm -i --user 0 --volumes-from "$(docker compose ps -aq s3)" --entrypoint tar \
  ghcr.io/johnnycube/archivist:{{< version >}} xzf - -C /data < ~/archivist-backup/s3.tgz
```

Use the release the backup was made with, or a newer one, which then updates the schema. Logins that were valid at the
time of the backup are valid again. Check the result:

```sh
docker compose exec app /app/archivist admin list-users
```

Then open an event with a picture. If the text is there and the picture is missing, the files were not restored.

## Without a backup

The exports are the source of everything on the timeline. If you still have the ZIP files, you can create the accounts
again and import them. Many services let you download an export only for a few days, so a copy outside of Archivist is
worth its space.
