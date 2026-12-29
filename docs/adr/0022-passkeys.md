# Passkeys as another way to log in

- Status: accepted
- Date: 2026-12-29

## Context

The password login has a second factor since ADR 0021, but it is still a
password: it can be typed into the wrong page, and a six-digit code can be
typed there after it. A passkey (WebAuthn) cannot: the browser signs for the
address it is on and for no other. The README listed passkeys as not
implemented.

## Decision

- **A passkey is another way in, never the only one.** It is added from a
  signed-in session; the account keeps its password or provider login.
  Losing the device therefore locks nobody out, and there is no recovery
  flow to build. There is no passkey-only signup.
- **A passkey login is complete by itself.** Both ceremonies require user
  verification (fingerprint, face, PIN), so possession and a second factor
  are proven in one step; the TOTP code of ADR 0021 is not asked for. The
  session it starts counts as a recent login (`authenticated_at`).
- **Discoverable credentials, no account name.** The login sends no email:
  the authenticator offers the passkeys it holds for this server. The server
  finds the account by credential id and checks that the user handle in the
  answer (the user id, nothing personal) is that passkey's user. Nothing in
  the ceremony tells whether an account exists.
- **Adding and removing take a `Confirmation`** (ADR 0019), like every
  sensitive change — given before a challenge is issued.
- **The challenge is kept by the server and answered once.**
  `Passkeys.PutCeremony`/`TakeCeremony` (`webauthn_ceremonies`, migration
  0030): the browser holds a random token, the store the SHA-256 of it, the
  challenge, what it was issued for (login or registration, and whose) and
  an expiry of five minutes. Taking is one `DELETE … RETURNING`, so a
  captured answer cannot be sent a second time, and a registration cannot be
  finished from another account's session. The token travels in the JSON
  body, not in a cookie: it is no credential, only the name of a challenge.
- **Bound to `PUBLIC_URL`.** The relying party id is that URL's host and its
  origin the only one accepted. Without `PUBLIC_URL`, or with one browsers
  offer no WebAuthn on (plain http other than localhost, an IP address), the
  server starts with passkeys off and says so in the log. Changing the host
  later orphans every passkey — they were made for the old one.
- **The session is re-checked against the passkey after it is created**,
  as the password login re-checks the password: a passkey removed in that
  instant (by the operator, who also ends the sessions) logs nobody in.
- **A counter that went backwards refuses the login.** It means two copies
  of the credential are in use. Synced passkeys report no counter at all, so
  this only ever fires for hardware that has one.
- **No attestation.** Which make of authenticator it is decides nothing
  here, and not asking spares a consent prompt.
- **The verification is `go-webauthn/webauthn`** behind the port
  `app.PasskeyVerifier` (`internal/adapters/webauthn`); the stored record is
  that library's credential record as JSON, opaque to the application and
  the stores. Tests drive it with `descope/virtualwebauthn`
  (`webauthntest.Device`).
- **The operator can remove them**: `archivist admin remove-passkeys -email`
  deletes an account's passkeys and ends its sessions, for the day somebody
  else may have added one.

## Consequences

- At most 20 passkeys per account; the limit is enforced with the insert.
- A password change or reset does not remove passkeys (nor linked logins):
  who took over an account and added a passkey keeps it until the owner
  removes it. The owner sees it in the list and in the activity log
  (`passkey_added`, `logged_in_passkey`); the operator has `remove-passkeys`.
- A stored public key is no secret: who reads the database cannot log in
  with it.
- A failed passkey login is not counted per account — no account is known
  before the signature verifies. The per-IP limit of the auth routes bounds
  the attempts, and there is nothing to guess.
- An unanswered challenge stays in `webauthn_ceremonies` until the next one
  is issued after its expiry; the per-IP limit bounds how many there are.
- `Confirmation` does not accept a passkey in place of the password yet: an
  account with a password still types it to confirm a change. An account
  without a password confirms by a recent login (ADR 0019), and a passkey
  login is one: for ten minutes after it, that account can set a first
  password, link or unlink logins, add passkeys and delete itself. User
  verification is what makes that acceptable.
- A login refused for a counter that went backwards is recorded in the
  owner's activity (`passkey_cloned`) — the one failed login that is,
  because it tells them a copy exists.
- Passkey and password logins share the per-IP limit of the auth routes (10
  a minute); a passkey login is two requests.
