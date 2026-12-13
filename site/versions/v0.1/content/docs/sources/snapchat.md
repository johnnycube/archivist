---
title: Snapchat data export in Archivist
linkTitle: Snapchat
description: Request My Data from Snapchat with JSON files, import it into Archivist, and search chats, snaps, friends, searches and calls.
weight: 9
---

Archivist reads the JSON files of Snapchat's "My Data": saved chats, the list of your snaps, memories, friends, searches
and calls. Switch on **Export JSON files** when you request it.

## Request it

1. Log in at [accounts.snapchat.com](https://accounts.snapchat.com/accounts/downloadmydata) and open **My Data**.
2. Select all categories.
3. Switch on **Export JSON files**.
4. Set the range to **All time**, or switch the date filter off.
5. Confirm your email address and submit.

Snapchat sends an email, after some hours or, for large exports, up to 7 days and more. The links work for about a week.
[Snapchat's help](https://help.snapchat.com/hc/en-us/articles/7012305371156-How-do-I-download-my-data-from-Snapchat) has
the details.

## Import it

Choose the source **Snapchat**. If there are several ZIP files, select all of them together.

## What Archivist makes of it

| In the export | Event |
|---|---|
| chat messages | `snapchat.message` |
| snaps sent and received, without the picture | `snapchat.snap` |
| memories, as links | `snapchat.memory` |
| friends, deleted and blocked ones | `snapchat.friend` |
| friend requests you sent | `snapchat.friend_request` |
| searches | `snapchat.search` |
| calls | `snapchat.call` |
| stories | `snapchat.story` |
| subscriptions | `snapchat.subscription` |
| logins | `snapchat.login` |

The HTML pages in the same ZIP repeat this and become `snapchat.unknown`.

## Save your memories yourself

The JSON lists memories as download links that expire. Archivist records the time, the kind and the link, and does not
download the picture. Fetch them from Snapchat soon after the export. For that, switch on **Export your Memories** when
you request your data; as Snapchat describes it, you then download them from the page `index.html` in the ZIP.

If the ZIP itself has pictures and videos, in the folders `memories/` and `chat_media/`, they are stored with the import. Archivist 0.1.0
does not connect them to the memory or the message they belong to, so the timeline does not show them. Keep your own copy
of the ZIP if you want to look at them.
