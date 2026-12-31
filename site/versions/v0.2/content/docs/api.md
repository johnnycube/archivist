---
title: HTTP API
description: The endpoints of the Archivist HTTP API with parameters, limits and status codes, and curl examples for login, import and queries.
weight: 90
---

The HTTP API of Archivist is the one its web interface uses. It speaks JSON, and a login cookie identifies you; there
are no API tokens. You can use it to import exports from a script or to read events into another program. The API has no
version of its own and may change between minor releases.

Every server describes its API in the OpenAPI 3.1 format at `/api/openapi.yaml`: all requests, their parameters and the
shapes of the answers, for a client generator or an API browser. The tables below are the short form for people.

## Log in, import, query

```sh
curl -c cookies.txt -X POST -H 'Content-Type: application/json' \
  -d '{"email":"you@example.org","password":"<password>"}' http://localhost:8080/api/auth/login

curl -b cookies.txt -F archive=@export.zip \
  'http://localhost:8080/api/import?source=reddit&account=my_name'

curl -b cookies.txt 'http://localhost:8080/api/events?q=cassette&source=telegram&limit=1'
```

For an export in parts, repeat `-F archive=@…` for each part. The import answers at once with status `202` and an id; ask
`/api/imports/<id>` until `status` is `done` or `error`. The last command returns:

```json
{
  "events": [
    {
      "id": "142dca98-0cf2-4868-9f03-fa2747ec9912",
      "import_job_id": "c6e96a82-2c54-40ec-904f-0b2d8c5d7658",
      "ingested_at": "2026-12-12T23:34:14.516075Z",
      "source_id": "telegram",
      "external_id": "msg:2002:1441",
      "type": "telegram.message",
      "category": "message",
      "occurred_at": "2023-09-16T19:47:05Z",
      "actor": "Tom",
      "title": "Message in Tom",
      "body": "I have the cassette tool. Come by tomorrow at ten, bring the wheel.",
      "thread_external_id": "2002",
      "metadata": { "chat": "Tom", "chat_type": "personal_chat", "from_id": "user2002" }
    }
  ],
  "facets": { "sources": [], "categories": [], "types": [] },
  "total": 1
}
```

The lists in `facets` are shortened here. With `COOKIE_SECURE=1` use the HTTPS address of the server, because curl does
not send the cookie over HTTP.

## Accounts

| Request | Purpose |
|---|---|
| `POST /api/auth/login` | `{"email", "password"}`, sets the cookie. An account with two-factor login answers `401` with `code: second_factor_required`; send the same request again with `"code"` (from the authenticator app, or a recovery code). A wrong code is `401` with `code: second_factor_invalid`, too many of them `429` with `Retry-After`. |
| `POST /api/auth/logout` | ends the login |
| `POST /api/auth/signup` | `{"email", "password"}`, creates an account; `403` unless `ALLOW_SIGNUP=1` |
| `GET /api/auth/me` | who is logged in |
| `POST /api/auth/password` | `{"current", "new"}`, changes the password and ends the other logins |
| `POST /api/auth/delete` | `{"password"}`, deletes the account and everything in it |
| `GET /api/export/events` | every event of your archive as NDJSON (`application/x-ndjson`), newest first, one event per line in the shape of `GET /api/events`; takes its filters (`source`, `connection`, `category`, `type`, `q`, `favourite`, `tag`, `thread`, `from`, `to`, `tz`). The last line is `{"export": {"complete": true, "events": n}}`; a download without it was cut off. It is not a snapshot: an import or reprocess that runs at the same time can change what the file holds. One export per account at a time (429 otherwise) |
| `GET /api/auth/activity` | the newest 100 entries of your account's activity: `at`, `action` (`signed_up`, `logged_in`, `logged_in_provider`, `password_changed`, `password_reset`, `login_linked`, `login_unlinked`, `logins_unlinked`, `session_revoked`, `other_sessions_revoked`, `two_factor_enabled`, `two_factor_disabled`, `two_factor_reset`, `recovery_code_used`, `recovery_codes_replaced`, `logged_in_passkey`, `passkey_added`, `passkey_removed`, `passkeys_removed`, `passkey_cloned`), `detail` (a provider's id, or the name of a passkey), `ip`, `client` |
| `POST /api/auth/password-reset/request` | `{"email"}`, mails a link that sets a new password, if an account with a password has that address. `202` in every case; `404` if the server sends no mail, `429` for too many requests |
| `POST /api/auth/password-reset` | `{"token", "password"}` with the token of the link (`/reset-password#token=…`): sets the password and ends all logins of the account, without logging in. `409` with `code: reset_expired` for a link that does not work any more |
| `POST /api/auth/passkey/login/options` | starts a login with a passkey: `ceremony` and `options` (`{"publicKey": …}` for `navigator.credentials.get`); `404` if the server has no passkeys |
| `POST /api/auth/passkey/login` | `{"ceremony", "response"}` with the browser's answer as JSON; sets the cookie. `401` for a passkey that is not known, `409` if it took longer than five minutes or was answered before |
| `GET /api/auth/passkeys` | `available` and your `passkeys`: `id`, `name`, `created_at`, `last_used_at` |
| `POST /api/auth/passkeys/options` | `{"password"}`, starts adding a passkey: `ceremony` and `options` for `navigator.credentials.create` |
| `POST /api/auth/passkeys` | `{"ceremony", "name", "response"}`, stores the passkey; `409` if it is registered already or the account holds 20 |
| `POST /api/auth/passkeys/remove` | `{"id", "password"}` |
| `GET /api/auth/two-factor` | the two-factor login of your account: `available`, `enabled`, `enabled_at`, `recovery_codes` (how many are unused) |
| `POST /api/auth/two-factor/setup` | `{"password"}`, starts the setup and answers `secret` and `uri` (`otpauth://`) for the authenticator app, once; `409` if it is already on |
| `POST /api/auth/two-factor/enable` | `{"code"}`, switches it on with a first code of the app and answers `recovery_codes`, once; `403` with `code: second_factor_invalid` for a wrong code, `409` without a setup or after its 15 minutes, `429` with `Retry-After` after too many wrong codes |
| `POST /api/auth/two-factor/cancel` | drops a setup that was started and not completed (it also ends by itself after 15 minutes) |
| `POST /api/auth/two-factor/disable` | `{"password"}`, switches it off |
| `POST /api/auth/two-factor/recovery-codes` | `{"password"}`, answers new `recovery_codes`; the old ones stop working |
| `GET /api/auth/sessions` | where your account is signed in: `id`, `client` (the browser's User-Agent at login), `created_at`, `last_seen_at`, `current` |
| `POST /api/auth/sessions/revoke` | `{"id"}`, ends one of these sessions; 404 if it is already gone |
| `POST /api/auth/sessions/revoke-others` | ends all of them except the one that asks; answers `{"revoked": n}` |
| `GET /api/auth/logins` | the logins of identity providers that are linked to your account |
| `POST /api/auth/logins/unlink` | `{"provider", "subject", "password"}`, removes one of them and ends the other logins |
| `GET /api/auth/options` | whether sign-up is open, and the identity providers; no login needed |
| `GET /api/auth/oidc` | the identity providers; no login needed |
| `GET /api/auth/oidc/{id}/start` | starts a login there, meant for the browser; `?fresh=1` asks the provider to authenticate you again |
| `GET /api/auth/oidc/{id}/callback` | where the provider sends the browser back; not for scripts |
| `POST /api/auth/oidc/{id}/link` | `{"password"}`, returns the `url` that links the provider to your account |

Changing the password, deleting the account, and linking or removing a login need the account's password. An account
without a password must have authenticated at its provider during the last 10 minutes instead. If that is longer ago,
the answer is `403` with `"code": "reauth_required"`: log in through `start?fresh=1` and repeat the request. Removing a
login answers `200` also when the login was not linked to your account.

## Imports

| Request | Purpose |
|---|---|
| `GET /api/sources` | the sources with their event types and whether they are experimental; no login needed |
| `POST /api/import?source=<id>&account=<label>` | uploads ZIP files in the form field `archive`, up to 64 |
| `GET /api/imports` | the 20 newest imports |
| `GET /api/imports/{id}` | status, progress and report of one |
| `POST /api/imports/{id}/reprocess` | reads the stored archive again |
| `POST /api/imports/{id}/cancel` | cancels a waiting or running import |
| `DELETE /api/imports/{id}` | deletes the import with its events, media and archive |

`account` is the connection label, `default` if it is missing, at most 200 bytes long.

## Events

| Request | Purpose |
|---|---|
| `GET /api/events` | a page of events, newest first |
| `GET /api/events/histogram` | events per day; `by=source` or `by=category` splits them |
| `GET /api/events/{id}` | one event |
| `POST /api/events/{id}/annotation` | `{"favourite"}`, `{"note"}`, `{"tags"}` or several: changes your star, your note or your tags on an event. What you leave out stays as it is; `false`, an empty note and `[]` remove them. The note is text of at most 4096 bytes. `tags` is the whole set the event shall have: at most 20, each 1 to 64 bytes without commas, control characters or invisible formatting characters (the zero-width joiner and non-joiner are allowed), stored in lower case. Answers what the event has then: `favourite`, `note`, `tags` and `updated_at`. An event then carries `favourite`, `note` and `tags` wherever it is read, also in the export |
| `GET /api/tags` | your tags with the number of events that carry each: `{"tags": [{"tag", "events"}]}`. |
| `GET /api/events/{id}/media/{index}` | an attachment, counted from 0; supports `Range` |
| `GET /api/connections` | the accounts you imported, one per source and connection label: `id`, `source`, `label`, `created_at`, `events` |
| `POST /api/connections/{id}/rename` | body `{"label": "…"}` (1 to 200 bytes, no control or invisible formatting characters): gives the connection another label and answers with it. Its events and its id stay, its imports carry the new label. `409` when another connection of the source has the label (`code: label_taken`) or while one of its imports is queued or running |

The first two take the same filters:

| Parameter | Meaning |
|---|---|
| `source`, `category`, `type` | one value, or several separated by commas |
| `connection` | ids from `GET /api/connections`, separated by commas: only the events of these accounts. Anything that is not an id is a `400`. |
| `favourite` | `1`: only the events you marked with a star |
| `tag` | one of your tags, or several separated by commas: the events with any of them, at most 100. Upper and lower case do not matter. |
| `thread` | the id of one of your events: only the conversation it is part of (the events of the same account with the same `thread_external_id`). `404` when the event is not yours, does not exist or is part of no conversation; `400` when it is not an id. |
| `q` | words to find, at most 512 bytes, see [Search](/docs/timeline/#search-for-words) |
| `from`, `to` | `2023-09-16`, the whole day included, or a time in RFC 3339 |
| `tz` | time zone for day boundaries, such as `Europe/Berlin`; UTC if missing |

`/api/events` also takes:

| Parameter | Meaning |
|---|---|
| `limit` | events per page, 50 if missing, at most 500 |
| `cursor` | `next_cursor` of the previous page; missing on the last page |
| `collapse=1` | folds runs of similar events into `items` of the kind `cluster` |
| `collapse_gap` | longest pause inside a run, `30m` if missing, at most `24h` |

`facets` and `total` describe the whole result and are filled on the first page only. Times in answers are UTC.
`occurred_at` is `0001-01-01T00:00:00Z` for an event without a date.

## The server

| Request | Answer |
|---|---|
| `GET /api/about` | which build runs: `version`, `commit`, `commit_date`, `modified` (built with uncommitted changes), `go_version`, `platform`. What the build does not know is left out |

## Without login

| Request | Answer |
|---|---|
| `GET /healthz` | `ok` while the process runs |
| `GET /readyz` | `ready` if the database and the file store work, otherwise `503` |
| `GET /metrics` | Prometheus metrics, see [Reverse proxy](/docs/production/#watch-it) |
| `GET /api/openapi.yaml` | the description of this API (OpenAPI 3.1) |

## Errors and limits

A path under `/api/` that does not exist, or one asked with a method it does not take, answers `404` as JSON.

An error is `{"error": "<text>"}` with one of these codes:

| Code | When |
|---|---|
| `400` | a parameter or the upload is malformed, or the password does not meet the rules |
| `401` | not logged in, or a wrong email or password at login |
| `403` | sign-up is closed, the request comes from another origin, or the current password is wrong when you change it or delete the account |
| `404` | no such event, import or file in your account |
| `409` | the email address is taken, or an import that is waiting or running is in the way |
| `413` | the upload is larger than `MAX_UPLOAD_MB`, or your storage is full |
| `429` | too many requests, failed logins or waiting imports; wait for the time in `Retry-After` if there is one |
| `503` | the query took longer than 30 seconds; narrow it |
| `507` | not enough free disk space for the upload |

Each client address, for IPv6 each /64 network, may send 10 requests a minute to the login, sign-up, password and
OpenID Connect endpoints together, and 30 imports an hour. All requests to the API together may be 1200 a minute, see
`API_RATE_LIMIT`. The counters start again when the server restarts.
