# A second factor for the password login

- Status: accepted
- Date: 2026-12-29

## Context

An archive holds years of private messages and photos, and the only thing
between it and whoever learns the password was the password. People reuse
passwords and type them into the wrong page. The documentation's answer was
"use OpenID Connect with a provider that has a second factor", which helps
nobody who runs the server for a family and has no identity provider.

## Decision

- **TOTP (RFC 6238)**, six digits, 30 seconds, HMAC-SHA-1: what every
  authenticator app does without being configured. The arithmetic is
  `pquerna/otp` behind the port `app.OneTimeCodes`; the state is behind
  `app.SecondFactors` (`user_totp`, `user_recovery_codes`, migration 0029)
  with an in-memory twin and a contract suite.
- **It guards the password login, nothing else.** A login through an
  identity provider is not asked for a code: the provider vouches for the
  person with whatever factors it demands, and asking again would put the
  weaker factor behind the stronger one. An account whose owner wants no way
  around the code removes its linked logins.
- **Confirming a sensitive change does not ask for a code.** `Confirmation`
  (ADR 0019) exists so that a stolen session is not enough; the password is
  what such a session lacks. Switching the second factor on, off, and making
  new recovery codes each take a `Confirmation`.
- **Enrolment is two steps.** `TwoFactorSetup` (confirmed) stores a pending
  secret and returns it once, as text and as an `otpauth://` URI that the
  page draws as a QR code itself (`uqr`; the secret goes to no image
  service). The login changes only when `TwoFactorEnable` has seen a code of
  that secret. A pending secret is replaced by starting again, removed by
  cancelling, and no longer accepted 15 minutes after it was made
  (`TwoFactorSetupWindow`): an unfinished setup is not left for a stolen
  session to guess codes of.
- **The login is one endpoint, sent twice.** `POST /api/auth/login` with a
  correct password and no code answers 401 `second_factor_required`; the
  client asks for the code and sends email, password and code together. No
  half-authenticated state is kept on the server. That answer tells that the
  password was right — any two-step login does.
- **A code works once.** `last_step` is the newest 30-second step a code was
  accepted for; `UseStep` is a compare-and-swap, so a code is refused for
  that step and every older one. One step before and after the server's
  clock is accepted.
- **Wrong codes have their own, small budget:** 10 per account in 15 minutes
  over all clients (`MaxSecondFactorFailures`), checked only after the
  password verified, so it reveals nothing to anybody else. They also count
  as failed logins. A good code does not reset the budget. Completing a
  setup draws on the same budget. Counting and recording are two steps, as
  in the login throttle: attempts running in parallel can overshoot the 10
  by their number.
- **Ten recovery codes** (`xxxxx-xxxxx`, 50 random bits each), shown once
  when the factor is switched on, stored as SHA-256, each good for one
  login. New ones replace all old ones. Their use is in the activity log.
- **The operator can switch it off** (`archivist admin disable-2fa -email
  E`) for the owner who lost phone and codes. It is recorded in the owner's
  activity log.

## Consequences

- The TOTP secret is stored in the clear: the server has to compute codes
  from it. Who reads the database can compute them too — and can read the
  archive itself, which is what the code protects. Encrypting it would need a
  key outside the database, which the server does not have yet.
- Someone who knows the password can spend the account's budget of wrong
  codes and so keep the owner from logging in with the password for as long
  as they keep at it. The owner's open sessions keep working, a recovery
  code does not help (same budget), the operator does not either: the way
  out is to change the password from an open session, or a password reset.
- A linked provider login opens the account without a code. That is the
  decision above, and it is the owner's choice to have such a login; the
  account page says so.
- An account without a password cannot switch a second factor on: there is
  no login it would guard.
- Switching the factor on ends no session. Someone who is already logged in
  stays so; the owner ends the other sessions on the account page.
- A code is used up when it is checked, before the session exists. A login
  that fails after that (a database error) has spent it — also a recovery
  code.
- No "remember this device": every password login asks for a code. Sessions
  last `SESSION_TTL`, so that is rarely.
- WebAuthn/passkeys are not part of this; they would be a further kind of
  second factor behind the same step of the login.
