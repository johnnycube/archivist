---
title: Troubleshooting
description: Error messages of Archivist during start, login, upload and import, what causes each one, and what to do about it.
weight: 99
---

Archivist writes the reason for most problems into its log and, for an import, into the table on the **Import** page.
Read the log with `docker compose logs app`. The headings below are the messages as they appear.

## The server does not start

### invalid configuration

The line names every setting the server cannot use, for example:

```text
level=ERROR msg="invalid configuration" err="METRICS_TOKEN: want at least 16 characters without whitespace
SESSION_TTL=\"5\": want a duration of at least 1m, e.g. 720h"
```

Correct them and run `docker compose up -d`. Two that are less obvious:

- `TRUST_PROXY was removed`: use `TRUSTED_PROXIES` with the number of your proxies.
- `OIDC provider "…" needs its callback URL`: set `PUBLIC_URL`.

### oidc provider … discover … no such host

The container cannot reach the identity provider under the address in `…_ISSUER`. The name has to resolve inside the
container as well. `docker compose exec app wget -qO- <issuer>/.well-known/openid-configuration` shows what it gets, while
the server runs without the provider.

### Error: in 18+, these Docker images are configured to store database data in a format which is compatible with "pg_ctlcluster"

The database container runs PostgreSQL 18 or newer, but the Compose file and the volume are made for PostgreSQL 16. Check
out the tag of the release and leave the `postgres` image as it is there. Your volume is unchanged.

### initdb: error: directory "/var/lib/postgresql/data" exists but is not empty

The volume was written by PostgreSQL 18 or 19 with another mount path, and PostgreSQL 16 finds no database of its own in
it. Go back to the Compose file you used before and move the database with a dump, as described under
[Upgrade](/docs/upgrade/#from-010).

### blob store: cannot restrict the directory to this user

A warning, the server runs. `/data/blobs` belongs to another user, so the server cannot close it, and others on the host
may be able to read the exports. Give the directory you mounted to the server: `sudo chown -R 10001:10001 /srv/archivist`,
then `docker compose restart app`.

### docker compose rejects docker-compose.yml

The file needs Docker Compose 2.24 or newer for its `env_file` entry. `docker compose version` prints yours.

### address already in use

Another program uses port 8080. Change the port for the host in a file of your own, `compose.local.yml`, and add it to
`COMPOSE_FILE`:

```yaml
services:
  app:
    ports: !override
      - "127.0.0.1:8090:8080"
```

## A setting in .env has no effect

Run `docker compose up -d` after a change; `docker compose restart` keeps the old values. A few settings are fixed in the
Compose file, and a value with `$` needs single quotes. Both are under
[Configuration](/docs/configuration/#which-settings-reach-the-container), with the command that shows what arrived.

## Login

### invalid email or password

Reset the password on the server:
`docker compose exec app /app/archivist admin reset-password -email you@example.org`.

### too many failed login attempts; try again later

Ten wrong passwords for this account from your address within 15 minutes. Wait, at most 15 minutes. A new password does
not lift it, nor does a restart.

### too many requests — slow down

More than 10 logins a minute or 30 imports an hour from your address. If it hits several people at once behind a proxy,
`TRUSTED_PROXIES` is 0 and the server takes them for one client.

### The login succeeds, but the login form comes back

The browser did not keep the cookie. `COOKIE_SECURE=1` needs HTTPS. Over plain HTTP on your own machine, set
`COOKIE_SECURE=0`.

### signup is disabled on this server

Accounts are created by the operator, see [Accounts](/docs/accounts/).

### cross-origin request rejected

The host name the server sees differs from the one in the browser. Let the proxy pass the `Host` header on, or name the
public address in `TRUSTED_ORIGINS`.

## Upload

### 413 Request Entity Too Large

If the page is from nginx, raise `client_max_body_size`. If the message is from Archivist, one of these two applies.

### upload exceeds the … MB limit

Raise `MAX_UPLOAD_MB` in `.env` and run `docker compose up -d`. The proxy needs the same limit.

### archive storage limit reached; delete an import to free space

Your stored exports and media fill the quota. Delete an import you do not need, or raise `MAX_USER_ARCHIVE_GB`.

### Stopped: the files in this archive would take what you store over this server's limit

The ZIP itself fitted, the pictures, audio and video in it did not. What the import saved until then is kept. Delete an
import you do not need (or this one), or raise `MAX_USER_ARCHIVE_GB`, then use Reprocess: files that are stored already
are not stored again. (An import made with a build from before version 0.1 stores its files once more when it is reprocessed and needs
the room for that until the run is through.)

### the server does not have enough free disk space for this upload

The disk under `/data` needs room for the upload and 1 GiB more.

An import that fails with a server error although the upload went through can have the same cause: the filesystem blob
store refuses to write when less than 1 GiB would stay free. The log names it ("not enough free disk space").

### upload could not be read (interrupted or malformed)

The connection broke, or stood still for two minutes. Look for a time limit in the proxy.

### too many imports in progress; wait for one to finish

You have three imports uploading, waiting or running. The number is `MAX_ACTIVE_IMPORTS`.

## Import

### open zip: zip: not a valid zip file

The file is not a ZIP: an incomplete download, a `.tgz` from Google Takeout, or a web page saved under the name of the
export. Open it on your computer to check, and download it again.

### Everything is .unknown

The importer found none of its files. Either the **Source** was wrong, or the export is in HTML. The page of the
[service](/docs/sources/) names the format to choose. Delete the import before you upload the right file.

### archive exceeds MaxMemberBytes=4294967296

A single file in the ZIP has more than 4 GiB, usually a video. This limit is fixed. Request the export without videos, or
remove the file from the ZIP. `MaxTotalBytes` means the same for 20 GiB in total; request the export in smaller pieces,
for example one Google product at a time.

### Stopped after … the import took longer than this server allows (IMPORT_TIMEOUT)

Raise `IMPORT_TIMEOUT` and press **Reprocess**. The same holds for `MAX_IMPORT_EVENTS`. A Google export with
`Records.json` can contain millions of raw positions; without it the import is much smaller.

### The import failed because of a problem on the server, not with your archive.

The log has the reason, mostly a full disk, or a database or object store that did not answer. Press **Reprocess** when it
is solved.

### import crashed repeatedly; giving up

The server ended three times during this import, mostly for want of memory. Look for `OOMKilled` in
`docker inspect`, give the container more memory, and reprocess.

## Timeline

### the query took too long; narrow it down

A search over a very large archive needed more than 30 seconds. Add a date range or a source.

### Search does not find a word that is there

Search knows whole words only. `wheels` does not find `wheel`, and the metadata of an event is not searched. See
[Search](/docs/timeline/#search-for-words).

### Events are shifted by some hours

The export names times without a zone, as WhatsApp does, and Archivist takes them as UTC. There is no setting to change
it.

## Report a problem

Open an [issue](https://github.com/johnnycube/archivist/issues/new/choose) with the version, the message, and for an
import the text from **Copy report**. Check the file names in it, and never attach an export.
