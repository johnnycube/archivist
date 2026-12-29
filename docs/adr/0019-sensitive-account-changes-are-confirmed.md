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
- An account without a password confirms by having authenticated at its
  provider within `app.ReauthWindow` (10 minutes). A session records when
  its holder proved who they are (`sessions.authenticated_at`, migration
  0026, `Sessions.AuthenticatedAt`): the moment of a password login, or for
  a provider login the ID token's `auth_time` — not the time of the login
  here, because a provider with a session of its own lets a person through
  without asking. Older or unknown gets `ErrReauthRequired` (HTTP 403,
  `"code": "reauth_required"`).
- The person then logs in again through
  `GET /api/auth/oidc/{id}/start?fresh=1`, which sends `max_age=0` (OpenID
  Connect Core 3.1.2.1): the provider must authenticate them now and must
  report `auth_time`. A reported `auth_time` is believed whatever was asked
  for; one up to a minute ahead of the server's clock counts as now, one
  further ahead as unknown (`app.oidcAuthTime`).
- A login without `auth_time` confirms nothing, also after a fresh attempt:
  the claim is mandatory for a `max_age` request, and both that request and
  the attempt's "fresh" flag (an unsigned cookie) pass through the browser,
  so somebody at the browser can drop the one and keep the other. For a
  provider that never reports `auth_time`, the operator can accept that
  with `ARCHIVIST_OIDC_<ID>_REAUTH_WITHOUT_AUTH_TIME=1`: a fresh attempt's
  login then counts from the moment it was made.
- A confirmed link attempt is recorded on the session that confirmed it:
  the hash of the attempt's state, valid for 10 minutes
  (`sessions.link_state_hash`, `link_expires_at`, migration 0026;
  `Sessions.SetPendingLink`). The callback links only after consuming that
  record (`TakePendingLink`, one atomic step, before the code is redeemed),
  so an attempt links at most once. A provider error on the callback (the
  person cancelled there) consumes the record too (`OIDCAbandonLink`). After
  writing the link the use case checks the session once more: if it was
  revoked during the round trip to the provider — a password reset, a
  removed login — a link that was not there before is taken back, so it
  does not survive the cleanup. The attempt cookie the browser carries
  is not signed and proves nothing: without the record, a holder of a
  session could write a cookie naming the session's user and link a login
  with no confirmation at all.
- `GET /api/auth/logins` lists every identity of the account with provider,
  subject, the email the provider reported and the date, including those at
  providers that are no longer configured.
- `POST /api/auth/logins/unlink` removes one. Every session of the account
  is revoked with it, because whoever logged in through that identity may
  hold one; the caller gets a fresh session, which keeps the old one's
  authentication time. The call is idempotent: a login that is not (or no
  longer) the account's is answered like a removal, sessions are revoked
  all the same, so a call that failed between the removal and the
  revocation is completed by repeating it. A provider login that looked up
  an identity just before its removal re-checks it after creating its
  session and revokes that session if the identity is gone.
- An account keeps a way in: `Users.UnlinkIdentity` refuses
  (`ErrLastLogin`, HTTP 409) to remove the last identity at a configured
  provider from an account without a password. The check and the removal are
  one atomic step (PostgreSQL: the user's row is locked for the transaction).
- The operator has `archivist admin unlink-logins -email E`, which removes
  all identities of an account that has a password and ends its sessions.

## Consequences

- A confirmed link attempt that is neither finished nor cancelled stays
  redeemable for its 10 minutes: whoever is at that browser in that time
  (the provider's page left open, the URL in the history) can finish it
  with a provider account of their own. Accepted; the window is the price
  of a round trip to the provider.
- A session alone no longer adds a login, and on an account without a
  password it no longer sets a password or deletes the archive. Against a
  stolen session cookie this holds with every provider, with one exception
  that is in the nature of the rule: on an account without a password, a
  cookie stolen within 10 minutes of the authentication at the provider is
  as good as that authentication, until the window ends. Against somebody at
  an unlocked browser it holds with providers that report `auth_time` and
  authenticate again for `max_age=0`. A provider that reports none confirms
  nothing unless `REAUTH_WITHOUT_AUTH_TIME` is set for it, and then its own
  session decides, as it does for the login itself.
- People who log in only through a provider are asked to log in again before
  such a change when their authentication there is older than 10 minutes.
  With a provider that reports no `auth_time` they cannot confirm at all
  until the operator sets the option or gives the account a password
  (`admin reset-password`).
- Sessions that exist at the upgrade have no authentication time. Accounts
  with a password do not notice; the others log in again before their next
  sensitive change. Nobody is logged out.
- The link request carries the password in its body; API clients that sent
  an empty `POST /api/auth/oidc/{id}/link` now get a 400.
- Removing a login signs the account out everywhere else, as a password
  change does.
- Sessions do not record which login made them, so removing one login
  cannot end only that login's sessions.
