# Sealing the secrets the server stores

- Status: accepted
- Date: 2026-12-29

## Context

Almost everything secret in the database is a hash: passwords (Argon2id),
session tokens, recovery codes, ceremony tokens. One thing is not and cannot
be: the TOTP secret of a two-factor login (ADR 0021), which the server needs
in the clear to compute codes. It was stored as it is, so a copy of the
database — a backup, a dump on a laptop, a read-only SQL injection — was
enough to compute everybody's codes. The README listed "encryption of stored
secrets" as not implemented.

## Decision

- **An optional key outside the database**, `SECRETS_KEY` (32 random bytes,
  base64). With it, the TOTP secret is stored as
  `sealed:v1:<key id>:<base64url(nonce ‖ ciphertext)>`: AES-256-GCM from the
  standard library, a random nonce per value.
- **Bound to its purpose and its user.** `totp:<user id>` is the additional
  authenticated data, so a sealed secret copied into another user's row does
  not open there, and would not open as another kind of secret either.
- **In an adapter, not in the use cases.** `crypto.SealedSecondFactors`
  wraps whichever `app.SecondFactors` store is wired and passes the same
  contract suite; the use cases still see a secret. The port gained one
  method, `Reseal` (swap the stored secret while it is the one named), which
  both stores implement.
- **Existing installations convert as they go.** A secret stored unsealed is
  read as it is and sealed on that read — at the account's next login, or
  when its owner opens the account page. Nothing has to be migrated and
  nothing breaks when the key is set.
- **The key can be replaced.** `SECRETS_KEY_PREVIOUS` still opens what the
  old key sealed; each secret is sealed with the new key the next time it is
  read. The key id in the value says which key it needs.
- **Without the key, a sealed secret does not open** and the second factor
  fails closed: the login of that account answers with a server error rather
  than letting the password in alone. `archivist admin disable-2fa` still
  works — removing a secret does not need to read it — and is the way out
  when a key is lost.
- **Optional, and said so at boot.** Without `SECRETS_KEY` the server works
  as before and logs that secrets are kept as they are. Requiring a key
  would break every existing deployment on upgrade for a feature most of
  them do not use.

## Consequences

- The key lives in `.env` beside the database password. That protects
  against a leaked database copy, not against someone who has the host: a
  backup made by `deploy/backup.sh` contains both the dump and `.env`, and
  is as sensitive as before.
- Losing the key loses the two-factor secrets, not the accounts: the
  operator switches the second factor off per account and people set it up
  again.
- An account that never logs in after the key was set keeps its unsealed
  secret until it does. There is no bulk conversion command.
- Only the TOTP secret is sealed. Passkey records hold public keys; OIDC
  client secrets and the S3 credentials are configuration, not stored data.
  Events and media are not encrypted by the application — that is the disk's
  or the object store's job (`BLOB_S3_SSE`).
- Sealing gives confidentiality against who reads the database, not
  integrity against who writes it: an unsealed secret is accepted (and then
  sealed) while a key is set — lazy conversion needs that — and an older
  sealed value can be put back into its own user's row. Who can write the
  database can replace a password hash as well.
- `SECRETS_KEY_PREVIOUS` is needed until every secret was read once; the
  server logs the current key's id at boot so that the rest can be counted
  (`secret NOT LIKE 'sealed:v1:<id>:%'`).
- With an unreadable secret a login answers with a server error after the
  password verified, where a wrong password is a 401: in that broken state
  the answer tells the two apart. The login throttles still count the wrong
  guesses.
- Removing `SECRETS_KEY` again after secrets were sealed locks those
  accounts' password logins until it is put back.
