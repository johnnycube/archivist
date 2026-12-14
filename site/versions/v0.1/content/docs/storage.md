---
title: Storage on disk or in S3
linkTitle: Storage
description: Where Archivist keeps exports, media and events, how to use an S3-compatible object store, and how to move existing files into it.
weight: 80
---

Archivist keeps events, accounts and imports in PostgreSQL, and files in a store of their own: on the local disk by
default, or in an S3-compatible object store. The files are the uploaded ZIPs, which are never changed, and the pictures,
audio, video and attachments that were in them.

| Volume of the Compose file | Content |
|---|---|
| `pgdata` | the PostgreSQL database |
| `appdata`, mounted at `/data` | `blobs/` with the stored files, `uploads/` with uploads that are arriving |

A file that occurs in several exports of one service is stored once per user, recognised by the SHA-256 of its content.

## Use a directory instead of the volume

To keep `/data` in a directory of the host, create it for user and group 10001, as which the server runs, and close it to
everybody else:

```sh
sudo mkdir -p /srv/archivist
sudo chown 10001:10001 /srv/archivist
sudo chmod 700 /srv/archivist
```

Then mount it in `compose.local.yml` and name that file in
[`COMPOSE_FILE`](/docs/configuration/#a-compose-file-of-your-own):

```yaml
services:
  app:
    volumes:
      - /srv/archivist:/data
```

Do this before the first import. Files that are in the volume already do not move by themselves.

The server closes `blobs/` to everybody but itself at every start, so a backup job or another program on the host can
read the files only as root or as user 10001. If the server may not change the mode, because `blobs/` belongs to somebody
else, it starts with a [warning in the log](/docs/troubleshooting/#blob-store-cannot-restrict-the-directory-to-this-user).

## Disk or object store

The disk is the simpler choice, and the one to back up with fewer steps. An object store makes sense if you have one
anyway, or if the files do not fit on the machine.

## Use your own S3 store

Set the endpoint and credentials in `.env` and run `docker compose up -d`. If the server has stored files on the disk
already, [move them](#move-existing-files-to-s3) first, because it reads only the store that is configured.

```ini
BLOB_S3_ENDPOINT=https://s3.example.org
BLOB_S3_BUCKET=archivist
BLOB_S3_REGION=eu-central-1
BLOB_S3_ACCESS_KEY=…
BLOB_S3_SECRET_KEY='…'
```

The server tries the credentials at the start and creates the bucket if it is missing.

## Start an object store with Compose

The release contains a Compose file for SILO, a maintained fork of MinIO. Add it in `.env`:

```ini
COMPOSE_FILE=docker-compose.yml:deploy/compose.registry.yml:deploy/compose.s3.yml
MINIO_ROOT_USER=archivist
MINIO_ROOT_PASSWORD=<a long random password>
```

After `docker compose up -d` the log says where the files go:

```console
$ docker compose logs app | grep 'blob store'
{"level":"INFO","msg":"blob store: s3","endpoint":"http://s3:9000","bucket":"archivist","sse":false}
```

The store is reachable only inside the Compose network. `/data` is still needed, for uploads that are arriving.

## Move existing files to S3

The image contains a tool that copies `/data/blobs` into the bucket. It deletes nothing and skips what is already there,
so you can repeat it. Configure the store in `.env` first, then start only the store and copy, while the server still runs
with the disk:

```sh
docker compose up -d s3
docker compose run --rm --no-deps --entrypoint /app/archivist-blobs app migrate-to-s3 -from /data/blobs
```

{{< callout type="warning" >}}
  The option `--entrypoint` is needed. Without it the container starts a second Archivist server, which already uses the
  empty bucket, instead of the copy.
{{< /callout >}}

Leave out the first command if the store is not part of your Compose files. Repeat the second one until nothing is left:

```console
copying /data/blobs -> http://s3:9000 bucket "archivist"
done in 3ms: copied 0 objects (0 B), skipped 4 already present, ignored 0 non-blob files
nothing left to copy: the bucket holds every blob — switch the server to BLOB_S3_* now
```

Then switch over:

```sh
docker compose up -d
```

Open an event with a picture to see that it worked, and make a [backup](/docs/backup/#with-an-object-store) of the bucket.

## Remove the old copy

From now on the server reads and deletes only in the bucket. The old files stay in `/data/blobs`, with every original ZIP
in them. If somebody deletes an import or an account later, the copy there survives, and it goes into each backup of
`/data`. Once the bucket is verified, remove it:

```sh
docker compose exec app rm -rf /data/blobs
```

Run this only while the log of the running server says `blob store: s3`. With the disk as the store, the same command
deletes the archive.

There is no tool for the way back from S3 to the disk.
