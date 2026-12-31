---
title: Configuration reference
linkTitle: Configuration
description: Every environment variable of the Archivist server with its default and effect, and how to pass it through Docker Compose.
weight: 70
---

Archivist is configured with environment variables, read once at the start. With Docker Compose you write them into
`.env` next to `docker-compose.yml`. A value the server cannot use stops it, and the log lists every wrong value at once.

## Which settings reach the container

The Compose file passes all of `.env` to the server. It sets `DATABASE_URL`, `MIGRATE`, `ADDR`, `DATA_DIR` and
`GOMEMLIMIT` itself, and these win over `.env`. With `deploy/compose.s3.yml` the same holds for the endpoint, the bucket
and the credentials of the object store.

After a change run `docker compose up -d`; a `restart` keeps the old values. This shows what arrived:

```console
$ docker compose exec app env | grep MAX_UPLOAD
MAX_UPLOAD_MB=20000
```

Put values with a space, `<`, `$`, `#` or `"` in single quotes, values with a `'` in double quotes, and comments on a line of
their own. Compose replaces `$name` in a value without single quotes, which silently changes a password, and
`deploy/deploy.sh` and `deploy/backup.sh` run `.env` as a shell script, which fails at a value with spaces. The backup
is not made then.

Switches take `1` or `true` and `0` or `false`. Durations are written like `90m`, `12h` or `720h`; there is no unit for
days.

## A Compose file of your own

Changes to the containers themselves, such as another port or a directory for the files, go into `compose.local.yml`
next to `docker-compose.yml`, so that the files of the release stay as they are. Name it in `.env`:

```ini
COMPOSE_FILE=docker-compose.yml:deploy/compose.registry.yml:compose.local.yml
```

## Server

| Variable | Default | Effect |
|---|---|---|
| `DATABASE_URL` | none, required | PostgreSQL connection string. `memory` keeps accounts and events in memory and loses them at the end, for trying things out. Uploaded files still go to `DATA_DIR` and stay there. Compose sets it. |
| `MIGRATE` | `0` | `1` brings the database schema up to date at the start. Compose sets `1`. |
| `MIGRATIONS_DIR` | `migrations` | Directory with the schema files; the image contains them. |
| `ADDR` | `:8080` | Address and port the server listens on. |
| `DATA_DIR` | `./data`, in the image `/data` | Uploads that are arriving, and the stored files unless they are in S3. Has to persist. |
| `LOG_FORMAT` | `json` | `text` writes plain lines instead of JSON. |
| `SEED_DEMO` | `0` | `1` creates the account `demo` with the password `demo` and an invented archive, only with `DATABASE_URL=memory`. `force` does it in PostgreSQL too. Never use that on a server others reach. |

## Reverse proxy and web

| Variable | Default | Effect |
|---|---|---|
| `COOKIE_SECURE` | `1`, in the Compose file `0` | `1` allows logins over HTTPS only and sends HSTS. `0` is for plain HTTP on your own machine. |
| `PUBLIC_URL` | empty | Address people use, as `https://host` without a path. Base of the OpenID Connect callback. Passkeys are bound to its host: they are offered only if it is set and uses `https`, and a later change of the host makes the existing ones useless. |
| `TRUSTED_PROXIES` | `0` | Number of proxies in front, see [Reverse proxy](/docs/production/). `TRUST_PROXY`, an old name, stops the server. |
| `API_RATE_LIMIT` | `1200` | Requests to the API that one client address may make per minute, after a burst of as many; `0` switches the limit off. Login, signup and upload have stricter limits of their own. |
| `TRUSTED_ORIGINS` | empty | Other origins, separated by commas, whose pages may call the API. Needed only if a proxy changes the host name. |
| `METRICS_TOKEN` | empty | Token for `/metrics`, at least 16 characters without spaces. Empty leaves `/metrics` open. |
| `SMTP_HOST` | empty | Your mail server. With it, `SMTP_FROM` and `PUBLIC_URL`, the server mails a link to users who forgot their password. Empty: the server sends no mail. See [Forgotten passwords](/docs/accounts/#forgotten-passwords). |
| `SMTP_FROM` | — | The sender of these mails: `archivist@example.com` or `Archivist <archivist@example.com>`. Required with `SMTP_HOST`. |
| `SMTP_USERNAME`, `SMTP_PASSWORD` | empty | The login at the mail server. Set both or neither. |
| `SMTP_TLS` | `starttls` | `starttls` encrypts with STARTTLS and refuses a server that does not offer it. `tls` is TLS from the start (port 465). `none` sends unencrypted, for a relay on the same host; it is refused together with a login. |
| `SMTP_PORT` | 587, 465 or 25 | The port, if it is not the usual one for `SMTP_TLS`. |
| `SECRETS_KEY` | empty | Key that encrypts the secrets of two-factor logins in the database: 32 random bytes in base64 (`openssl rand -base64 32`). Empty stores them as they are. See [Two-factor login](/docs/accounts/#two-factor-login). |
| `SECRETS_KEY_PREVIOUS` | empty | The key you used before, while you replace `SECRETS_KEY`. Secrets it encrypted are still read and are encrypted with the new key at the next password login of their account. When to remove it: [Two-factor login](/docs/accounts/#two-factor-login). |

## Logins

| Variable | Default | Effect |
|---|---|---|
| `ALLOW_SIGNUP` | `0` | `1` lets anyone create an account with a password. |
| `SESSION_TTL` | `720h` | A login ends after this time. At least `1m`. |
| `SESSION_IDLE_TTL` | `336h` | A login ends after this time without use. At least `15m`; `0`, or a value not below `SESSION_TTL`, switches it off. |

## Limits

| Variable | Default | Effect |
|---|---|---|
| `MAX_UPLOAD_MB` | `8192` | Size of one upload, all parts together. The proxy needs at least the same. |
| `MAX_ACTIVE_IMPORTS` | `3` | Imports per user that are uploading, waiting or running. |
| `MAX_USER_ARCHIVE_GB` | `50` | Space per user, in GiB: stored ZIPs, media from them, and uploads that are arriving. An import whose media would go over it stops. |
| `IMPORT_TIMEOUT` | `12h` | An import that runs longer is stopped. At least `1m`; `0` means no limit. |
| `MAX_IMPORT_EVENTS` | `25000000` | An import with more events is stopped there. |
| `STAGING_MAX_AGE` | `24h` | Age at which the rest of a broken upload is deleted, checked at the start and every 6 hours. At least `1h`. |

An archive may have at most 20 GiB after unpacking, whatever `MAX_UPLOAD_MB` says. These and
the other fixed limits are under [Import an export](/docs/import/#what-an-import-cannot-exceed).

## OpenID Connect

`<ID>` is the id from `ARCHIVIST_OIDC_PROVIDERS` in capitals, with `_` for `-`. Setup and behaviour are under
[OpenID Connect](/docs/oidc/).

| Variable | Default | Effect |
|---|---|---|
| `ARCHIVIST_OIDC_PROVIDERS` | empty | Ids of the providers, separated by commas. Lower-case letters, digits and hyphens, at most 32 characters. |
| `ARCHIVIST_OIDC_<ID>_ISSUER` | required | Issuer address. Read at every start, the server stops if it does not answer. |
| `ARCHIVIST_OIDC_<ID>_CLIENT_ID` | required | Client id. |
| `ARCHIVIST_OIDC_<ID>_CLIENT_SECRET` | empty | Client secret. Empty means a public client with PKCE only. |
| `ARCHIVIST_OIDC_<ID>_NAME` | the id with a capital letter | Name on the button "Continue with …". |
| `ARCHIVIST_OIDC_<ID>_SCOPES` | `openid email profile` | Scopes to ask for. `openid` is always added. |
| `ARCHIVIST_OIDC_<ID>_REDIRECT_URL` | from `PUBLIC_URL` | Callback address, if it differs from `<PUBLIC_URL>/api/auth/oidc/<id>/callback`. One of the two has to be set. |
| `ARCHIVIST_OIDC_<ID>_AUTO_SIGNUP` | `1` | `0` admits only people who have an account already. |
| `ARCHIVIST_OIDC_<ID>_LINK_BY_EMAIL` | `1` | `0` never links a login to an account because of its email address. |
| `ARCHIVIST_OIDC_<ID>_REAUTH_WITHOUT_AUTH_TIME` | `0` | `1` lets a provider that reports no `auth_time` confirm changes by a new login, see [Confirming changes without a password](/docs/oidc/#confirming-changes-without-a-password). |

## Object store

Without `BLOB_S3_ENDPOINT` the files are in `DATA_DIR/blobs`. See [Storage](/docs/storage/).

| Variable | Default | Effect |
|---|---|---|
| `BLOB_S3_ENDPOINT` | empty | Address of the S3-compatible store, such as `https://s3.example.org`. |
| `BLOB_S3_BUCKET` | `archivist` | Bucket, created at the start if it is missing. |
| `BLOB_S3_ACCESS_KEY`, `BLOB_S3_SECRET_KEY` | empty | Credentials, tried at the start. |
| `BLOB_S3_REGION` | `us-east-1` | Region. |
| `BLOB_S3_SSE` | `0` | `1` asks the store to encrypt each object (SSE-S3). MinIO and SILO need a key service for it. |

## Only for Compose

These are read by the Compose files or by `deploy/deploy.sh`, not by the server:

| Variable | Default | Effect |
|---|---|---|
| `COMPOSE_FILE` | `docker-compose.yml` | Compose files to combine, separated by colons. |
| `ARCHIVIST_IMAGE` | `ghcr.io/johnnycube/archivist:latest` | Image that `deploy/compose.registry.yml` starts. It is pulled at every `up`. |
| `POSTGRES_PASSWORD` | `archivist` | Password of the database in `docker-compose.yml`. PostgreSQL takes it when the volume is first created; for an existing database change it there as well (`ALTER USER archivist PASSWORD '…'`). Letters and digits only. |
| `VERIFY_SIGNATURE` | `auto` | `deploy/deploy.sh`: `auto` verifies the image's signature if cosign is installed and the signer is known, `1` refuses to deploy what cannot be verified, `0` does not verify. |
| `COSIGN_IDENTITY_REGEXP`, `COSIGN_OIDC_ISSUER` | the release workflow | Who must have signed the image. Needed only for an image you built and signed yourself, without a key; write the pattern in single quotes. |
| `MINIO_ROOT_USER`, `MINIO_ROOT_PASSWORD` | none | Credentials of the object store in `deploy/compose.s3.yml`, at least 8 characters for the password. |
