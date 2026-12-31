# Changelog

All notable changes to this project are documented here.
Format: Keep a Changelog. Versioning: Semantic Versioning.

## [Unreleased]

### Fixed
- `deploy/deploy.sh` could miss the S3 data volume of an earlier deployment and start Archivist on an empty store. With `COMPOSE=docker-compose` it never found one, and its registry login failed

## [0.2.1] - 2026-12-31

Nothing to do when you come from 0.2.0: no change to the database or the settings.

### Added
- The version in the footer, and an About page with the version, the commit and the build, for users who are logged in. The API has it at `GET /api/about`
- The interface is prepared for more languages. It is still in English only

### Changed
- Counts read as they should ("1 event"), and large numbers have separators

### Fixed
- The bug report forms asked for a version that `/healthz` does not show

## [0.2.0] - 2026-12-31

Read the [upgrade page](https://archivist.johanneskueber.com/docs/upgrade/#from-011) first: the database schema changes, and a `POSTGRES_PASSWORD` in `.env` now counts.

### Added
- Two new sources: Mastodon and Bluesky
- Google Takeout: Gmail, Calendar, Contacts and the Play Store are read, and so are My Activity and the YouTube history as HTML, Takeout's default
- Instagram: the collections of saved posts
- Favourites, notes and tags on events, with filters for them
- The conversation an event is part of, and a filter for connections. A connection can be renamed
- Download all events, or the filtered ones, as NDJSON
- Log in with a passkey, or with a second factor from an authenticator app. `SECRETS_KEY` encrypts its secrets in the database
- Reset a forgotten password by email, when the server has an `SMTP_HOST`
- See and end your sessions, and read an activity log of your account
- A Helm chart for Kubernetes, and `deploy/backup.sh`, which backs up the database, the files and the settings and verifies them
- The HTTP API is described as an OpenAPI document at `/api/openapi.yaml`

### Changed
- `deploy/deploy.sh` verifies the signature of the image when cosign is installed, and starts exactly what it verified
- In `docker-compose.yml` the server runs without capabilities and with a read-only file system, and neither container can gain privileges
- `POST /api/auth/oidc/{id}/link` needs a JSON body with the password, and unknown addresses under `/api/` answer 404
- `POSTGRES_PASSWORD` in `.env` sets the password of the database. It was ignored before

### Fixed
- The timeline and the event dialog work with the keyboard and with screen readers

### Security
- A small, crafted archive can no longer make an import take gigabytes of memory or block it for minutes
- Every stored file counts against the storage quota, also while an import extracts it
- Deleting an import or an account leaves no file behind when an import runs at the same time
- Linking or removing a login has to be confirmed. Linked logins are listed on the account page
- A new password ends all sessions in the same step
- The API has an overall rate limit (`API_RATE_LIMIT`), and its answers are not stored by browsers or proxies

## [0.1.1] - 2026-12-14

### Fixed
- `docker-compose.yml` starts again: PostgreSQL is back on 16, as in v0.1.0. Version 19 was only on `main`, refused the volume of an existing installation and ended on a new one as well. If you changed the volume path to run 18 or 19, dump the database with that version first and restore it into 16
- Every setting of `.env.example` works with `docker compose`. OIDC, session, import and quota settings were ignored there. Look through an existing `.env` before you upgrade: lines without effect so far now count. Needs Docker Compose 2.24 or newer
- The README's command for moving blobs to S3 started a second server instead

### Security
- Stored exports and media are readable by the server's user only. Until now every user of the host could read them when the data directory is mounted from it. An existing store is closed when the server starts

## [0.1.0] - 2026-11-08

First public release.

### Added
- Import the official data-export ZIPs of 14 services (Reddit, ChatGPT, Claude, X/Twitter, Instagram, Facebook, Google Takeout, WhatsApp, TikTok, Telegram, Snapchat, Spotify, LinkedIn, Discord) into one searchable, filterable timeline
- Keep every original archive write-once: reprocessing brings provider improvements to data imported earlier, and whatever a provider does not recognise is captured instead of dropped
- Store media under the hash of its content, so two exports with a file of the same name each keep their own
- Bound every import: file, record and event limits, a time budget, cancelling, and a storage quota that counts media
- Multi-user with closed signup by default, `archivist admin` commands for the operator, Argon2id passwords and optional OpenID Connect login
- Filesystem blob storage by default, S3-compatible storage through a compose overlay
- Container image for linux/amd64 and linux/arm64, with an SBOM and build provenance, signed keyless with cosign

Only the Facebook provider was developed against a real export. The other 13 are tested against synthetic fixtures and are marked experimental in the UI.
