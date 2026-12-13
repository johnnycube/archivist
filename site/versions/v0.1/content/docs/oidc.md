---
title: Log in with OpenID Connect
linkTitle: OpenID Connect
description: Connect Archivist to Keycloak, Authentik, Gitea, Google or another OIDC provider, with callback URL, account linking and error messages.
weight: 55
---

Archivist can offer logins through any number of OpenID Connect providers, such as Keycloak, Authentik, Gitea or Google,
beside its own passwords. You register Archivist at the provider, put the client id and secret into `.env`, and make sure
Compose hands these settings to the container.

## Register the client

Create a confidential client for the authorization code flow at your provider. Its redirect URI is

```text
https://archive.example.org/api/auth/oidc/keycloak/callback
```

with your host name, and with the id you choose for the provider in place of `keycloak`. The id consists of lower-case
letters, digits and hyphens. The client needs the scopes `openid`, `email` and `profile`, and the provider should send
`email_verified`.

## Configure Archivist

Add the provider to `.env`. The id is written in capitals in the names of the variables, a hyphen becomes an underscore:

```ini
PUBLIC_URL=https://archive.example.org
ARCHIVIST_OIDC_PROVIDERS=keycloak
ARCHIVIST_OIDC_KEYCLOAK_ISSUER=https://id.example.org/realms/home
ARCHIVIST_OIDC_KEYCLOAK_CLIENT_ID=archivist
ARCHIVIST_OIDC_KEYCLOAK_CLIENT_SECRET=<the client's secret>
ARCHIVIST_OIDC_KEYCLOAK_NAME="Home login"
```

The Compose file of the release passes only a few named settings to the container, and these are not among them. Create
`compose.local.yml` next to `docker-compose.yml`, which passes all of `.env`:

```yaml
services:
  app:
    env_file: .env
```

Name it in `COMPOSE_FILE` in `.env` and restart:

```ini
COMPOSE_FILE=docker-compose.yml:deploy/compose.registry.yml:compose.local.yml
```

```console
$ docker compose up -d
$ docker compose logs app | grep 'oidc provider ready'
{"level":"INFO","msg":"oidc provider ready","id":"keycloak","issuer":"https://id.example.org/realms/home", …}
```

![The login form with email and password, and below it the button Continue with Example login](../images/login-oidc.webp)

The container has to reach the issuer under the same address as the browser. Archivist asks the provider for its
configuration at every start and does not start if that fails. All variables of a provider are in the
[configuration reference](/docs/configuration/#openid-connect).

## Who gets which account

The first matching rule applies:

1. The login is already linked to an account: that account.
2. An account has the same email address, and both the provider and Archivist have verified it: the login is linked to
   that account. `…_LINK_BY_EMAIL=0` switches this off.
3. Otherwise Archivist creates an account, if the provider sent a verified address. `…_AUTO_SIGNUP=0` switches this off,
   then only existing accounts get in.

An account made with a password has no verified address. So a provider's login is not attached to it by itself, even if
the address is the same. Otherwise somebody could register your address first and receive your login later. To connect the
two, log in with the password, open **Account** and press **Link**.

![The account page with the section Linked logins and the button Link beside Example login](../images/account-linked-logins.webp)

`ALLOW_SIGNUP` has no effect on these logins. With `AUTO_SIGNUP` on, everyone the provider lets through gets an account.
For Google that is everyone with a Google account, so set `ARCHIVIST_OIDC_GOOGLE_AUTO_SIGNUP=0` there.

An account that came from a provider has no password until its owner sets one on the account page. Passwords stay
possible for the others; there is no setting that removes the password form.

## What the provider does not control

The provider decides who can log in through it. Everything after that is up to Archivist:

- A password that exists keeps working. Someone you block at the provider can still log in with it.
- A session that exists goes on, up to 30 days. Blocking at the provider does not end it.
- A link cannot be undone, neither by the user nor with a command.
- A deleted person who is still admitted by the provider gets a new, empty account at the next login, unless
  `…_AUTO_SIGNUP=0`.

To lock somebody out, block them at the provider, then end their sessions and replace the password:

```sh
docker compose exec app /app/archivist admin reset-password -email person@example.org
```

The command prints the new password; keep it to yourself. To remove the archive as well, use
`archivist admin delete-user -email person@example.org -yes`. Both are described under
[Accounts](/docs/accounts/#commands).

## Messages on the login page

| Message | What to do |
|---|---|
| The login attempt expired or did not match; try again. | Start again from the login page, with cookies allowed, under the address of `PUBLIC_URL`. |
| The identity provider refused the login. | Look into the provider's log: the user may lack access to the client. |
| There is no account for this login. | `AUTO_SIGNUP` is `0`. Create an account, and let the user link the login. |
| The identity provider did not supply an email address. | Add the `email` scope or claim to the client. |
| An account with this email already exists. | Log in with the password and link the provider on the account page. |
| The identity provider has not verified your email address | Verify the address at the provider. |
| Login with the identity provider failed; try again. | The server's log names the reason, for example a wrong client secret. |
