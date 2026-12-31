# Password reset by email

- Status: accepted
- Date: 2026-12-29

## Context

Who forgot their password had to ask the operator (`archivist admin
reset-password`). The server sent no mail at all, and "password reset by
email" stood in the list of what is not implemented. For a server with more
users than its operator, that is the first support request.

A reset by email makes the mailbox a way into the account. That is the
usual trade, but it has to be bounded: the link must be short-lived and
single-use, asking for one must not reveal who has an account or fill
somebody's inbox, and the mailbox alone must not get past a second factor.

## Decision

- **Optional, and off without mail.** The server sends mail only when
  `SMTP_HOST` and `SMTP_FROM` are set, through the new port `app.Mailer`
  (adapter `adapters/smtp` on `wneessen/go-mail`). The links also need
  `PUBLIC_URL` — never the request's Host header. Without both, the login
  page offers nothing and the routes answer 404.
- **STARTTLS is mandatory by default** (`SMTP_TLS=starttls`, port 587);
  `tls` is implicit TLS (465); `none` is for a relay on the same host and is
  refused together with credentials.
- **The request says nothing.** `POST /api/auth/password-reset/request`
  answers `202` for every address. What depends on the account — the lookup,
  the token, the mail — runs after the answer, so neither the status nor the
  time tells a known address from an unknown one.
- **Bounded.** At most 3 mails per address and 10 requests per client in 15
  minutes (the `AttemptLimiter`), on top of the per-IP limit of the route.
  Beyond the address limit the answer stays `202` and nothing is sent.
- **The token**: 130 random bits (`rand.Text`), stored only as its SHA-256,
  valid for 30 minutes, usable once. It travels in the URL fragment
  (`/reset-password#token=…`), which browsers send neither to the server nor
  in a `Referer`; the page removes it from the address bar and posts it in
  the request body.
- **Bound to the password it replaces.** The token carries a fingerprint of
  the password hash at issue time, and the replacement is a compare-and-swap
  on that hash (`Users.ReplacePasswordFrom`). So a link dies when the
  password changes by any other way, and of two links the first one used
  wins.
- **No new table.** The tokens live in the one-time store that passkey
  ceremonies use (`Passkeys.PutCeremony/TakeCeremony`, kind
  `password_reset`): same shape — a hashed key, a user, some bytes, an
  expiry, taken once.
- **A reset does not log in.** It replaces the password and ends every
  session; the new password then logs in, with the second factor if the
  account has one. A mailbox is not both factors.
- **Only accounts with a password.** An account created through an identity
  provider has none, gets no mail, and sets its first password while logged
  in (ADR 0019).
- A password the policy refuses does not use up the link.

## Consequences

- Whoever reads a user's mail within 30 minutes of a request can take over
  an account that has no second factor. That is what a reset by email is;
  operators who do not want it leave `SMTP_HOST` unset.
- A successful reset is in the account's activity log; a request is not
  (failed attempts are not recorded, ADR 0020), and no mail tells the owner
  afterwards that the password was changed.
- Passkeys and the second factor stay as they are after a reset.
- The mail is plain text in English, with a fixed wording.
- Mail that the SMTP server accepts and then loses is invisible to
  Archivist; a refused one is logged (`password reset: no link sent`).
- The work behind a request runs in a goroutine that shutdown does not wait
  for: a request in the last seconds before a restart may send nothing.
- A re-hash of the password on login (stronger parameters) changes its hash
  and so ends an outstanding link. Rare, and the user asks again.
