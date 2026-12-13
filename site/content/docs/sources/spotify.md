---
title: Spotify streaming history in Archivist
linkTitle: Spotify
description: Request Spotify's extended streaming history, import it into Archivist, and look up what you listened to on any day since you joined.
weight: 10
---

Archivist reads both data packages of Spotify. The one to ask for is **Extended streaming history**: every track, episode
and video you played since the account was made. The package **Account data** covers only the last year of plays, and adds
searches, saved items and playlists.

## Request it

1. Open [spotify.com/account/privacy](https://www.spotify.com/account/privacy/) in a browser and log in.
2. Under **Download your data**, tick **Extended streaming history**, and **Account data** if you want searches and
   playlists.
3. Choose **Request data**.
4. Open the email Spotify sends at once and confirm. Without that, nothing happens.

Account data arrives within about 5 days, the extended history within 30. The links work for 14 days.
[Spotify's help](https://support.spotify.com/us/article/understanding-your-data/) describes the files.

## Import it

The packages arrive as separate ZIP files. Choose the source **Spotify** and import each on its own; they are not parts
of one archive.

## What Archivist makes of it

| In the export | Event |
|---|---|
| plays of music, podcasts and videos | `spotify.play` |
| searches | `spotify.search` |
| saved tracks, albums, shows and episodes, and artists you follow | `spotify.save` |
| playlists and their tracks | `spotify.playlist`, `spotify.playlist_item` |

Payments, the accounts of people you follow, user data and Spotify's guesses about you become `spotify.unknown`.

## Good to know

- If you import both packages, the plays of the last year appear twice. The extended history has seconds, the account data
  has only minutes, so Archivist cannot tell that they are the same. The field `export` of an event says where it is from.
- The time of a play is the moment it *ended*. The field `ms_played` says how long it lasted, also for skipped tracks.
- Saved items and followed artists have no date and come at the end of the timeline.
- A long history has hundreds of thousands of plays. [Group repetitive events or hide
  consumption](/docs/timeline/#keep-long-histories-readable) to see the rest.
