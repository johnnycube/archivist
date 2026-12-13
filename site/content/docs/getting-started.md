---
title: Get started with Docker Compose
linkTitle: Getting started
description: Start Archivist and PostgreSQL with Docker Compose on your own machine, create the first account and import a data export.
weight: 10
---

To run Archivist you need Docker with the Compose plugin, git, and one data export in a ZIP file. The steps below start
the published image and PostgreSQL on your own machine, reachable only from there, and take a few minutes.

The Compose plugin has to be version 2.24 or newer; `docker compose version` prints yours.

## Start the containers

```sh
git clone --branch v{{< version >}} https://github.com/johnnycube/archivist
cd archivist
cp .env.example .env
echo 'COMPOSE_FILE=docker-compose.yml:deploy/compose.registry.yml' >> .env
echo 'ARCHIVIST_IMAGE=ghcr.io/johnnycube/archivist:{{< version >}}' >> .env
docker compose up -d
```

`COMPOSE_FILE` adds the file that uses the published image. Without it Compose builds the image from the checkout, which
also works but takes longer. `ARCHIVIST_IMAGE` pins the release; without it you get `latest`. The image exists for
`linux/amd64` and `linux/arm64`.

Use the checkout of the release tag, not of `main`: the Compose file belongs to the image.

Check that both containers run and that the server is ready:

```console
$ docker compose ps --format '{{.Service}} {{.Status}}'
app Up 10 seconds
db Up 16 seconds (healthy)
$ curl http://localhost:8080/readyz
ready
```

## Create the first account

Nobody can sign up on a fresh server. You create accounts on the command line:

```console
$ docker compose exec app /app/archivist admin create-user -email you@example.org
create-user: done for you@example.org
password: <26 letters and digits>
(shown once; the user can change it on the account page)
```

The command also prints a few log lines, which you can ignore.

Open <http://localhost:8080> and log in.

## Import an export

If you have no export yet, two of them arrive at once: a [WhatsApp chat](/docs/sources/whatsapp/) exported on your phone, and
[Telegram](/docs/sources/telegram/) from its desktop client. The others take from minutes to a month. Request them now,
and read the page of the [service](/docs/sources/) before you do, because the preselected format is often the wrong one.

1. Open **Import**.
2. Choose the **Source** the file comes from.
3. Give the connection a label, for example the name of the account. It keeps two accounts of one service apart.
4. Choose the ZIP as you received it. If the service sent several parts, select all of them at once.
5. Press **Import** and wait for the status `done`.

The events are on the **Timeline**. What the numbers beside the import mean, and what happens to files Archivist does
not know, is on [Import a data export](/docs/import/).

## Look around without an export

The image can fill itself with an invented archive of all 14 sources, kept in memory:

```sh
docker run --rm -p 127.0.0.1:8081:8080 -e DATABASE_URL=memory -e SEED_DEMO=1 -e COOKIE_SECURE=0 \
  ghcr.io/johnnycube/archivist:{{< version >}}
```

Open <http://localhost:8081> and log in as `demo` with the password `demo`. Everything is gone when you stop it.

## Stop it, or remove it

```sh
docker compose down      # stops the containers, keeps the data
docker compose down -v   # deletes the database and every uploaded export too
```

The port is bound to `127.0.0.1`, and cookies are allowed over plain HTTP. Change both deliberately, as
[Run it behind a reverse proxy](/docs/production/) describes, before anyone else uses the server.
