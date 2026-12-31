---
title: Security and privacy
linkTitle: Security and privacy
description: What Archivist stores and who can read it, what is not encrypted, how logins and untrusted exports are handled, and where data leaves the server.
weight: 95
---

An Archivist server holds the most private data you have: years of messages, searches and places, in one searchable
database. The application keeps users apart and treats every upload as hostile. It does not encrypt what it stores, so
the machine and its backups decide how private the archive is.

## Who can read the archive

- You, after logging in. Each query on the server is limited to the account of the login. This is enforced in the
  application and tested there, not by PostgreSQL itself (there is no row-level security).
- The operator of the server. Events are readable in the database, and the original ZIPs and media lie in the file
  store unencrypted. Do not import into a server whose operator you would not let read your messages.
- Whoever is root on the machine or may use Docker there. Other people with a login on it cannot open the files: the
  server closes the stored files and arriving uploads to them, also if you keep `/data` in a
  [directory of the host](/docs/storage/#use-a-directory-instead-of-the-volume).
- Whoever gets a disk or a [backup](/docs/backup/). Use an encrypted disk, and encrypt backups.

An archive contains other people too: the messages your friends sent you, their names and photos. Think about that before
you share a server or a backup.

## What leaves the server

Nothing goes to the services your exports come from, and nothing to the project: no telemetry, no update check. The web
interface loads no script, font or picture from elsewhere, and its content security policy forbids it. Links inside
events open the original service only when you click them, without telling it where you came from.

The server opens connections to its database, and to the object store, the identity providers and the mail server you
configure.

## Logins

Passwords are stored as Argon2id hashes. A session is a random value of 256 bits in a cookie that scripts cannot read;
the database has only its SHA-256. A login ends after 30 days, or 14 days without use, and on logout, password change or
deletion.

After 10 failed logins from one address for one account within 15 minutes, further attempts are refused without looking
at the password, also when it is right. After 100 failed logins for one account from anywhere, that account is refused
for everyone. So strangers cannot guess a password quickly, but they can lock its owner out for a while.

Not available: a check against leaked passwords. A [password reset by email](/docs/accounts/#forgotten-passwords) is
off until you set a mail server; with it, a user's mailbox is a way into their account unless it has a
[two-factor login](/docs/accounts/#two-factor-login).
[OpenID Connect](/docs/oidc/) lets your identity provider take care of passwords, for the logins that go through
it. Blocking somebody there is not enough to lock them out here, see
[What the provider does not control](/docs/oidc/#what-the-provider-does-not-control).

Changing the password, deleting the account, and linking or removing a login of an identity provider ask for the
password. An account that has none, because it was made through a provider, must have authenticated at the provider
during the last 10 minutes instead. A stolen session alone then does none of these, unless it is stolen within those 10
minutes ([what else that depends on](/docs/oidc/#confirming-changes-without-a-password)).

## Uploaded exports

A ZIP file is read as a stream, never unpacked to the disk. Its directory is checked before it is opened, and the number
of files, their unpacked size, the depth of JSON and the length of records are
[limited](/docs/import/#what-an-import-cannot-exceed). If an importer crashes, that import fails and the server goes on.

Pictures, audio and video are shown in the browser only for a fixed list of types; every other attachment is a download.
Media answers carry a policy that keeps them from running scripts.

## Before you put it on the internet

Archivist is better off in a private network or a VPN than on a public address. If it has to be public:

1. Use HTTPS and set `COOKIE_SECURE=1`, `TRUSTED_PROXIES` and `PUBLIC_URL`, as under
   [Reverse proxy](/docs/production/).
2. Leave `ALLOW_SIGNUP` at `0`.
3. Set `METRICS_TOKEN`, or block `/metrics` at the proxy. The route names and counts in it are nobody's business.
4. Leave the application's port on `127.0.0.1`. The database has no port outside the Compose network. Its password in
   `docker-compose.yml` is the word `archivist` unless you set `POSTGRES_PASSWORD`, so do not publish one.
5. Keep up with [releases](/docs/upgrade/).

## Delete data

Deleting an import or an account removes the events, your stars, notes and tags on them, the stored exports and the media from
the database and the file store. Two kinds of copies remain until you delete them yourself:

- backups
- the files in `/data/blobs`, if you [moved to an object store](/docs/storage/#remove-the-old-copy). Deletions reach only
  the store in use, so the original ZIPs of a deleted account are still there. After you have checked the bucket,
  `docker compose exec app rm -rf /data/blobs` removes them.

Deleting one import also takes events that an earlier import had brought too, see
[Delete an import](/docs/import/#delete-an-import).

## Report a vulnerability

Use [private vulnerability reporting](https://github.com/johnnycube/archivist/security/advisories/new) on GitHub, not a
public issue. The project confirms a report within 7 days and aims at a fix or a decision within 30. The newest minor
version gets fixes.
