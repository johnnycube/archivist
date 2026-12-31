---
title: Run Archivist behind a reverse proxy
linkTitle: Reverse proxy
description: Put Archivist behind Caddy, nginx or Traefik with HTTPS, set secure cookies, the number of proxies, upload size and the metrics token.
weight: 60
---

To let other people use your Archivist server, put a reverse proxy with HTTPS in front of it and tell the server about
the proxy in `.env`. The application itself speaks plain HTTP and stays on `127.0.0.1:8080`. It is made to run
as one instance on one machine.

This page continues the installation of [Getting started](/docs/getting-started/).

## Tell the server about the proxy

```ini
COOKIE_SECURE=1
TRUSTED_PROXIES=1
PUBLIC_URL=https://archive.example.org
METRICS_TOKEN=<at least 16 random characters>
```

Run `docker compose up -d` afterwards.

- `COOKIE_SECURE=1` sends the session cookie over HTTPS only and switches on HSTS for one year, including subdomains.
  From then on, logging in over plain HTTP does not work.
- `TRUSTED_PROXIES` is the number of proxies between the browser and Archivist. The server takes the client's address
  from that place in `X-Forwarded-For`, counted from the right. With 0 behind a proxy, all users share one rate limit.
  With a number that is too high, clients can invent their address.
- `METRICS_TOKEN` protects `/metrics`, which is open without it.

Leave the port bound to `127.0.0.1` in `docker-compose.yml`. A client that reaches it directly bypasses HTTPS and can
write its own `X-Forwarded-For`.

## Caddy

```text
archive.example.org {
	respond /metrics 404
	reverse_proxy 127.0.0.1:8080
}
```

Caddy gets the certificate, adds the headers and does not limit the size of uploads.

## nginx

```nginx
server {
    listen 443 ssl;
    server_name archive.example.org;
    ssl_certificate     /etc/ssl/archive.example.org/fullchain.pem;
    ssl_certificate_key /etc/ssl/archive.example.org/privkey.pem;

    client_max_body_size 8g;

    location = /metrics { return 404; }
    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_request_buffering off;
        proxy_read_timeout 300s;
    }
}
```

nginx allows 1 MB per request if you do not set `client_max_body_size`; keep it at `MAX_UPLOAD_MB` or above.
`proxy_request_buffering off` hands an upload through while it arrives, instead of writing gigabytes to nginx's own disk
first. `Host` must be passed on unchanged: Archivist compares it with the page a request comes from and rejects
mismatches with `cross-origin request rejected`.

With Traefik or another proxy, the same three points count: forward `Host` and `X-Forwarded-For`, allow large request
bodies, and give uploads enough time.

## Make room

Archivist keeps every uploaded ZIP and additionally the pictures, audio and video in it. Plan up to twice the size of
the exports, and 1 GiB that has to stay free: an upload is refused and a running import fails rather than fill the disk
below that. Each user may occupy 50 GiB, see `MAX_USER_ARCHIVE_GB`
in the [configuration](/docs/configuration/#limits), and [Storage](/docs/storage/) for where the files are.

The Compose file sets `GOMEMLIMIT=1GiB`, a soft limit for the memory of the Go runtime. If you give the container a hard
limit, keep `GOMEMLIMIT` at 80 to 90 per cent of it.

## Watch it

`/healthz` answers as long as the process runs. `/readyz` answers `ready` only if the database and the file store work
as well, so it is the one to monitor.

```sh
curl -H "Authorization: Bearer $METRICS_TOKEN" http://127.0.0.1:8080/metrics
```

`/metrics` is in the Prometheus format:

| Metric | Meaning |
|---|---|
| `archivist_http_requests_total`, `archivist_http_request_duration_seconds`, `archivist_http_in_flight_requests` | requests by route |
| `archivist_imports_total` | finished imports by source and outcome: `done`, `cancelled`, `timeout`, `too_many_events`, `storage_quota`, `archive_error`, `server_fault` |
| `archivist_import_duration_seconds`, `archivist_import_events_total` | duration and events by source |
| `archivist_imports_queued`, `archivist_imports_running` | the queue |
| `archivist_build_info` | the version, as a label |

A `server_fault` is worth an alert: the import failed because of the database or the disk, not because of the file.

The log goes to standard output as JSON, or as text with `LOG_FORMAT=text`. It contains addresses and paths of requests,
user ids and the source and id of imports. Paths are written without their parameters, so searches do not show up.

If an import fails, the log also has the name of the file inside the ZIP where it stopped. Such names can contain the
names of people, as in `WhatsApp Chat with Jana.txt` or the folder of a conversation. Think of that before you send logs
to another system or put them into a bug report.
