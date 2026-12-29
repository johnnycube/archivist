# Sensitive account changes are confirmed; linked logins can be listed and removed

- Status: accepted; amends [0013](0013-oidc-login-behind-a-provider-port.md) and [0014](0014-oidc-email-linking-needs-a-verified-account.md)
- Date: 2026-12-29

## Context

A linked provider login is a second key to an account. Linking one needed
only a session, there was no way to see which identities were linked (the
account page showed provider names, and one provider can hold several
identities of one user), and no way to remove one. Whoever had a session for
a few minutes — a stolen cookie, an unlocked browser — could link their own
provider account and keep access for good: a password change and the
operator's `reset-password` end sessions, not links.

An account created by a provider login has no password. For it, "confirm
with your password" accepted anything, so a session alone could set a first
password or delete the archive.

## Decision

- Four changes are sensitive and take an `app.Confirmation`: a new password,
  deleting the account, linking a login, removing a login.
  `AuthService.reauthenticate` is the one check.
- An account with a password confirms with the password, under the existing
  re-authentication throttle (10 wrong passwords per account in 15 minutes).
- An account without a password confirms by having logged in within
  `app.ReauthWindow` (10 minutes). Every login starts a new session, so the
  session's creation time (`Sessions.StartedAt`) is when its holder last
  proved who they are. An older session gets `ErrReauthRequired` (HTTP 403,
  `"code": "reauth_required"`); the person logs in through the provider
  again and repeats the change. A stolen session cookie cannot do that.
- `GET /api/auth/logins` lists every identity of the account with provider,
  subject, the email the provider reported and the date, including those at
  providers that are no longer configured.
- `POST /api/auth/logins/unlink` removes one. Every session of the account
  is revoked with it, because whoever logged in through that identity may
  hold one; the caller gets a fresh session.
- An account keeps a way in: `Users.UnlinkIdentity` refuses
  (`ErrLastLogin`, HTTP 409) to remove the last identity at a configured
  provider from an account without a password. The check and the removal are
  one atomic step (PostgreSQL: the user's row is locked for the transaction).
- The operator has `archivist admin unlink-logins -email E`, which removes
  all identities of an account that has a password and ends its sessions.

## Consequences

- A session alone no longer adds a login, and on an account without a
  password it no longer sets a password or deletes the archive.
- People who log in only through a provider are asked to log in again before
  such a change when their login is older than 10 minutes.
- The link request carries the password in its body; API clients that sent
  an empty `POST /api/auth/oidc/{id}/link` now get a 400.
- Removing a login signs the account out everywhere else, as a password
  change does.
- Sessions do not record which login made them, so removing one login
  cannot end only that login's sessions.
