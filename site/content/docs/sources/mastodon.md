---
title: Mastodon archive in Archivist
linkTitle: Mastodon
description: Request the archive of your Mastodon account, import the ZIP into Archivist, and search your posts, boosts, likes and bookmarks on your own server.
weight: 7
---

Archivist reads the archive of a Mastodon account: your posts with their media, your boosts, likes, bookmarks and your
profile. There is no format to choose.

## Request it

1. Log in to your Mastodon server in a browser. The apps do not offer the archive.
2. Open **Preferences**, **Import and export**, **Data export**. The address is `https://<your server>/settings/export`.
3. Under **Request your archive** click the button.

The server sends an email when the archive is ready and lists it on the same page, usually after minutes to hours. An
archive can be requested once every 7 days. The [Mastodon documentation](https://docs.joinmastodon.org/user/moving/#export)
has the details.

## Import it

Choose the source **Mastodon** and upload the ZIP unchanged.

## What Archivist makes of it

| In the archive | Event |
|---|---|
| posts, also unlisted and followers-only ones, with polls and content warnings | `mastodon.post` |
| replies | `mastodon.reply` |
| posts addressed only to the people mentioned | `mastodon.direct` |
| boosts | `mastodon.boost` |
| likes | `mastodon.like` |
| bookmarks | `mastodon.bookmark` |
| your profile with avatar and header | `mastodon.profile` |

Pictures, videos and audio of your posts are stored with them, with the description you gave them.

## Good to know

- Likes and bookmarks have no date in the archive. They are at the end of the timeline, below everything that has one,
  and each links to the post it is about.
- A boost links to the boosted post; its text is not in the archive.
- Follows, followers, lists, mutes and blocks are not part of the archive. The CSV files Mastodon offers on the same page
  for some of them are not read.
- On a server whose handles use another domain than its web address (`@you@example.com` at `social.example.com`), posts
  and boosts show the web address: the archive does not say the other one with them.
- Mastodon writes a ZIP since version 4.2. An older server delivers a `.tar.gz`: unpack it and pack its files into a ZIP
  before you upload it.
- Other software that speaks ActivityPub writes archives of its own; only Mastodon's has been considered.
- The importer was written from Mastodon's export code and tested with an invented archive, not yet with a real one. If
  something is missing, the [coverage report](/docs/import/#read-the-report) of the import says what was not recognised.
