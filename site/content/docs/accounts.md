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
not compare it with lists of leaked passwords and does not know a second factor. If you need one, use
[OpenID Connect](/docs/oidc/) with a provider that has it.

There is no "forgot password" mail, because the server sends no mail at all. The operator resets passwords.

Blocking a person at your identity provider leaves their password and their open sessions in Archivist as they are. What
to do then is under [What the provider does not control](/docs/oidc/#what-the-provider-does-not-control).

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
