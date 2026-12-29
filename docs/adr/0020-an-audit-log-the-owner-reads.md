# An audit log of account activity that the owner reads

- Status: accepted
- Date: 2026-12-29

## Context

An account's owner had no way to notice access that was not theirs. The
session list (0027) shows what is signed in now; it says nothing about a
login last week, a password that was changed and changed back, or a provider
login that was linked and removed again. The server's log has some of this,
but it is the operator's, it is not kept per account, and it goes when the
container does.

## Decision

- A port `app.AuditLog` (`Record`, `List`) with a table `audit_events`
  (migration 0028) and an in-memory twin. An entry is: user, time, action,
  detail, IP address, client.
- Recorded are things that **happened** to an account and that its owner
  would want to know about: account created (by signup, by a provider
  login or by the operator), login (password or provider),
  password changed (by the owner) or reset (by the operator), a login linked
  (by the owner, or by a provider login that matched the account's verified
  email) or removed (by the owner or the operator), one session or all others ended.
  The action names (`app.Audit*`) are stored and go over the wire; they are
  only ever added to.
- **Failed attempts are not recorded.** A wrong password for a known email
  would let anyone who knows the address write into that account's log and,
  with the bound below, push the real entries out of it. The login throttle
  and the server log cover attempts.
- The log describes; it never decides. `AuthService.audit` runs after the
  change, and an entry that cannot be written is logged and given up: the
  change is not rolled back and not reported as failed.
- Where a request came from travels in the context (`app.WithClient`, set
  by the HTTP edge): the address the rate limits use and the User-Agent,
  cleaned and cut like a session's label. The operator's CLI has neither.
- **Bounded per user, no janitor:** the adapter keeps the newest 500 entries
  of a user (`app.AuditKeep`) and prunes in the statement that inserts. The
  entries go with the user (foreign key, cascade). `GET /api/auth/activity`
  returns the newest 100; the account page shows 20.

## Consequences

- IP addresses of logins are stored for as long as the entries are: personal
  data, visible to the account's owner and to whoever reads the database.
  There is no setting to turn that off yet.
- 500 entries are years for most accounts and days for a script that logs
  in every minute. There is no age limit. Whoever HAS the password can log
  in 500 times and so push an earlier entry (a login they linked) out of the
  log; what remains is the flood itself. The log shows that something
  happened, it does not preserve evidence against someone inside the account.
- The log is not tamper-evident and not an operator's audit trail: whoever
  can write the database can rewrite it, and it does not record what the
  operator reads.
- Import, reprocess, delete-import and export are not recorded; they are
  visible in the import list or change nothing.
