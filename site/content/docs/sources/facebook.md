---
title: Facebook data export in Archivist
linkTitle: Facebook
description: Download your Facebook information as JSON and import it into Archivist to search posts, Messenger chats, comments, reactions and friends.
weight: 4
---

Archivist reads the Facebook data export, including Messenger, and puts posts, chats, comments, reactions and friendships
on one timeline. Choose **JSON** and **All time** when you request it, because HTML and the last year are preselected. This
is the one importer that was developed against a real export.

## Request it

1. Open [facebook.com/dyi](https://www.facebook.com/dyi), or **Settings & privacy**, **Settings**, **Accounts Center**,
   **Your information and permissions**, **Export your information**.
2. Choose **Create export**, the Facebook profile, then **Export to device**.
3. Set **Format** to **JSON** and **Date range** to **All time**. Leave all information selected. The media quality changes
   only the size.
4. Choose **Start export** and confirm with your password.

Facebook tells you in the app and by email when the files are ready, after minutes or a few days. They can be downloaded
for 4 days. [Facebook's help](https://www.facebook.com/help/212802592074644) has the details.

## Import it

Choose the source **Facebook**. If there are several ZIP files, select all of them together.

## What Archivist makes of it

| In the export | Event |
|---|---|
| your posts, and posts in groups | `facebook.post` |
| comments, also in groups | `facebook.comment` |
| posts by apps in your name | `facebook.app_post` |
| Messenger chats | `facebook.message` |
| likes and reactions | `facebook.reaction` |
| friends, sent, received and rejected requests | `facebook.friend`, `facebook.friend_request` |
| people and pages you follow or liked, unfollowed ones | `facebook.follow`, `facebook.unfollow` |
| groups you joined | `facebook.group_join` |
| invitations to events and your answers, dated by the start of the event | `facebook.event` |
| connected apps and websites | `facebook.app` |
| searches | `facebook.search` |
| photos in albums | `facebook.photo` |
| changes of your profile | `facebook.profile_update` |
| logins and account activity | `facebook.login` |

## What stays unread

Everything else becomes `facebook.unknown`, for example your profile information and settings.

The export does not say when you answered an invitation. A reaction names the person or page it was for only if the export
does; otherwise the event says "Reacted" with the kind of reaction. Reactions to a Messenger message are in the metadata
of that message, not events of their own.

Messenger chats with end-to-end encryption are not in this export. Messenger offers them as a separate download from its
secure storage, which Archivist does not read.
