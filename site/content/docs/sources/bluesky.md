---
title: Bluesky export in Archivist
linkTitle: Bluesky
description: Download the data of your Bluesky account as a CAR file, import it into Archivist, and search your posts, likes and follows on your own server.
weight: 1
---

Archivist reads the repository of a Bluesky account: the public records you made there, such as posts, reposts, likes and
follows, each with its date.

## Request the export

1. Log in to Bluesky in a browser or open the app.
2. Open **Settings → Account → Export my data**.
3. Under "Export my profile data" click **Download profile data**. The download starts at once; the file is called
   `repo.car`.

## Import it

Archivist takes ZIP files, so pack `repo.car` into one first: right-click it and choose "Compress" on macOS or
"Send to → Compressed folder" on Windows. Then choose the source **Bluesky** and upload the ZIP.

## What Archivist makes of it

| In the export | Event |
|---|---|
| posts, with languages, hashtags, links, quoted posts and the descriptions of pictures | `bluesky.post` |
| replies, together with your own posts of the same thread | `bluesky.reply` |
| reposts | `bluesky.repost` |
| likes of posts and feeds | `bluesky.like` |
| accounts you follow | `bluesky.follow` |
| accounts you blocked | `bluesky.block` |
| your lists, the accounts on them, and lists you blocked | `bluesky.list` |
| your profile | `bluesky.profile` |

A like and a repost link to the post on bsky.app. The address of your own post is in the details of the event.

## What stays unread

- Rules on who may reply or quote, starter packs, and the records of other apps that keep their data in the same account
  become `bluesky.unknown`.
- Pictures and videos are not in the file, only their descriptions. Neither are bookmarks, mutes and your followers.
- The same dialog offers your chat data, a file `chat.jsonl` with the messages you sent. Archivist does not read it yet.
- The file names accounts by their permanent id (`did:plc:…`) and does not know their handles. A follow therefore reads
  "Followed did:plc:…"; its link opens the profile.
- The importer was written from the published format and tested with an invented account, not yet with a real one. If
  something looks wrong, open an [issue](https://github.com/johnnycube/archivist/issues/new/choose).
