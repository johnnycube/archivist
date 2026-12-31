---
title: Accounts and admin commands
linkTitle: Accounts
description: Create Archivist users, reset passwords, list and cancel imports and delete accounts with the admin command; what users can do themselves.
weight: 50
---

Archivist is multi-user: each account has its own archive, and no account sees another one's. As the operator you create
accounts with `archivist admin` on the server, unless people log in through [OpenID Connect](/docs/oidc/) or you open the
sign-up.

There is no administrator role in the web interface. Whoever can run commands in the container is the administrator.

## Commands

Run them in the app container:

```sh
docker compose exec app /app/archivist admin list-users
```

| Command | Options | What it does |
|---|---|---|
| `create-user` | `-email`, `-password-stdin` | Creates an account and prints a password once. |
| `reset-password` | `-email`, `-password-stdin` | Sets a new password and ends the account's sessions. |
| `unlink-logins` | `-email` | Removes every linked login of an identity provider and ends the account's sessions. Refused for an account without a password. |
| `disable-2fa` | `-email` | Switches off the two-factor login of an account. For a person who lost the authenticator app and the recovery codes. |
| `remove-passkeys` | `-email` | Removes every passkey of an account and ends its sessions. |
| `list-users` | | Lists the accounts with their logins, waiting imports and the space they use. |
| `list-imports` | `-email`, `-n` (20) | Lists the newest imports of an account with their ids. |
| `cancel-import` | `-email`, `-id` | Cancels a waiting or running import. |
| `delete-user` | `-email`, `-yes` | Deletes an account with its events, files and imports. Refused while an import waits or runs. |

```console
$ docker compose exec app /app/archivist admin list-users
EMAIL              PASSWORD  PROVIDERS  IMPORTS ACTIVE  STORED
mira@example.org   no        dex        0               0 B
other@example.org  yes       -          0               209.8 KiB
```

With `-password-stdin` the command reads the password from its input instead of inventing one:

```sh
docker compose exec -T app /app/archivist admin create-user -email you@example.org -password-stdin < password.txt
```

The commands need PostgreSQL and use the configuration of the server. They print log lines along with their result and
return 0 on success, 1 on an error and 2 for a wrong call.

## Passwords

A password has 8 to 1,024 bytes, is not the email address and does not consist of one repeated character. Archivist does
not compare it with lists of leaked passwords.

### Forgotten passwords

Without a mail server, the operator resets passwords with `reset-password`.

With one, users do it themselves. Set these in `.env` and run `docker compose up -d`:

```ini
PUBLIC_URL=https://archive.example.org
SMTP_HOST=mail.example.org
SMTP_FROM='Archivist <archivist@example.org>'
SMTP_USERNAME=archivist
SMTP_PASSWORD=<its password>
```

The login page then shows **Forgot your password?**. Who enters the address of their account gets a mail with a link.
The link works once, for 30 minutes, and only until the password is changed in another way. It sets a new password and
logs the account out everywhere. It does not log in: the new password does, together with the code of the authenticator
app if the account has a two-factor login.

- The page answers the same for every address, so it does not tell who has an account. At most 3 mails go to one address
  in 15 minutes.
- An account that was made through an identity provider and has no password gets no mail.
- A reset changes the password and nothing else. Passkeys and the two-factor login of the account stay. Who resets
  because somebody else may have been in the account should look at both on the **Account** page afterwards.
- With an open sign-up, addresses are not verified: somebody can sign up with an address that is not theirs, and the
  owner of that mailbox can then take the account over with a reset.
- Whoever can read a user's mail can take over an account without a two-factor login this way. If you do not want that,
  leave `SMTP_HOST` empty.
- The connection to the mail server must be encrypted (`SMTP_TLS`, see [Configuration](/docs/configuration/)).
- The server logs `password reset by email: on` at start. A mail that the mail server refused is logged as
  `password reset: no link sent`; that line can contain the address.

Blocking a person at your identity provider leaves their password and their open sessions in Archivist as they are. What
to do then is under [What the provider does not control](/docs/oidc/#what-the-provider-does-not-control).

## Two-factor login

Every person can switch on a second factor for their own account, on the **Account** page under **Two-factor login**:
they enter their password, scan the QR code with an authenticator app (any app for TOTP codes works) and type the
six-digit code it shows. From then on, logging in with the password also asks for a code.

The page then shows ten recovery codes, once. Each of them logs in one time in place of a code from the app. The person
can make new ones on the same page, which ends the old ones, and can switch the second factor off again. Both ask for
the password.

- A code works once, and for about a minute.
- After ten wrong codes for an account, the server refuses further codes for that account for up to 15 minutes.
- A login through an identity provider is not asked for the code. The provider is then responsible for a second factor.
  A person who wants no way around the code removes their linked logins.
- An account without a password has no two-factor login, because it has no password login.
- You cannot require it for everybody.

If a person has lost both the app and the recovery codes, switch it off for them:

```sh
docker compose exec app /app/archivist admin disable-2fa -email you@example.org
```

Their password then logs in alone. The change appears in the activity list of their account.

The server has to keep the secret of the authenticator app, because it computes the codes from it. Without
[`SECRETS_KEY`](/docs/configuration/) it is in the database as it is, and someone who can read your database can compute
the codes too. Set `SECRETS_KEY` to store it encrypted:

```sh
echo "SECRETS_KEY=$(openssl rand -base64 32)" >> .env
docker compose up -d
```

Secrets that are already there are encrypted the next time their account logs in with its password or opens its
**Account** page.

This protects a copy of the database that comes without the key: a dump, a database backup, a read through a hole in
the application. It does not protect against someone who has the host, and not a backup that holds both: `deploy/backup.sh`
writes the dump and your `.env` into one directory. Encrypt that directory before it leaves the machine, or keep the
key in a second place and the dump apart from it.

Do not lose the key. Without it, the accounts with a two-factor login cannot log in with their password; put the key
back, or switch the second factor off for them with `disable-2fa`.

To replace the key, move the old value to `SECRETS_KEY_PREVIOUS` and set a new `SECRETS_KEY`. Each secret is encrypted
with the new key the next time its account logs in with its password or opens its **Account** page, so accounts that
do neither keep the old one. The server logs the
id of the current key at start (`key_id`); this counts the secrets that still need the previous key or none:

```sh
docker compose exec db psql -U archivist -c "SELECT count(*) FROM user_totp WHERE secret NOT LIKE 'sealed:v1:<key_id>:%'"
```

Remove `SECRETS_KEY_PREVIOUS` when it says 0. If it does not get there because some accounts are never used, you can
remove it anyway: those accounts then cannot log in with their password until you run `disable-2fa` for them.

## Passkeys

A passkey logs a person in with the fingerprint, face or PIN of their device instead of the password. It works only at
the address of your server, so it cannot be given to a fake login page.

Passkeys need [`PUBLIC_URL`](/docs/configuration/) with an `https` address. Without it, the server does not offer them
and says so in its log at start. Do not change the host name later: every passkey was made for the old one and stops
working.

A person adds a passkey on the **Account** page under **Passkeys**, confirms with their password, and then uses **Log
in with a passkey** on the login page. They can hold up to 20 and remove each of them there.

- A passkey is an additional way in. The password or the provider login of the account stays, so a lost device locks
  nobody out.
- A login with a passkey is not asked for a two-factor code. The device has already checked who holds it.
- Changing or resetting a password does not remove passkeys. If somebody else may have added one, remove them:

```sh
docker compose exec app /app/archivist admin remove-passkeys -email you@example.org
```

This also ends the sessions of the account. Additions, removals and logins with a passkey appear in the activity list.

## What users do themselves

On the **Account** page people change their password, which signs out all their other sessions, link a login of an
identity provider, remove a linked login, and delete their account with everything in it. Each of these asks for the
password; deleting also asks for the sentence `delete my archive`.

The section **Linked logins** shows every login that opens the account, with the address the provider reported and the
day it was linked. Remove one you do not recognise: that also signs out all other sessions. The last login of an account
without a password cannot be removed.

**Export** downloads every event of the archive as one file with one JSON object per line. Its last line says that the
export is complete. Media files are not in it.

**Recent activity** lists logins and changes to the account with the time, the browser and the IP address: logins,
a changed or reset password, linked and removed logins, sessions that were signed out. Failed logins are not listed.
The server keeps the newest 500 entries of an account, and they are deleted with it.

The section **Sessions** shows where the account is signed in: the browser and system as the browser reported them at
login, when it signed in and when it was last used. Sign out a session you do not recognise, or all others at once, and
then change the password. The time of last use can be up to five minutes behind.

An account that was made through a provider has no password. There the page asks for none, but you must have
authenticated at the provider during the last 10 minutes. Otherwise the page asks you to log in through the provider
again, and then to repeat the change. A stolen session is not enough to set a password, link a login or delete the archive, once the authentication at the
provider is older than 10 minutes. How well this protects a browser you left open depends on the provider, see
[Confirming changes without a password](/docs/oidc/#confirming-changes-without-a-password).

A login ends 30 days after it began or after 14 days without use. Both times are
[settings](/docs/configuration/#logins).

## Open the sign-up

`ALLOW_SIGNUP=1` in `.env` lets everyone who reaches the server create an account, each with a storage quota of 50 GiB.
Addresses are not verified. This is meant for a server in a private network. Run `docker compose up -d` after the change.
