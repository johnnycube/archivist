---
title: Instagram data export in Archivist
linkTitle: Instagram
description: Download your Instagram data as JSON, import the ZIP into Archivist, and search messages, posts, comments, likes and follows by date and text.
weight: 6
---

Archivist reads the Instagram data export and makes your posts, stories, direct messages, comments, likes and follows
searchable. Choose **JSON** and **All time** when you request it. Instagram preselects HTML, which Archivist cannot read,
and the last year only.

## Request it

1. Open the [export page in the Accounts Center](https://accountscenter.instagram.com/info_and_permissions/dyi/), or in the
   app your profile, the menu, **Accounts Center**, **Your information and permissions**, **Export your information**.
2. Choose **Create export**, the Instagram profile, then **Export to device**.
3. Set **Format** to **JSON** and **Date range** to **All time**. Leave all information selected. The media quality changes
   only the size.
4. Choose **Start export** and confirm with your password.

Meta sends an email, usually within hours and at most after two days. The files can be downloaded for 4 days.
[Instagram's help](https://help.instagram.com/181231772500920) has the details.

## Import it

Choose the source **Instagram**. If there are several ZIP files, select all of them together: messages and pictures are
spread over the parts.

## What Archivist makes of it

| In the export | Event |
|---|---|
| posts, reels, IGTV, archived posts | `instagram.post` with the pictures |
| stories | `instagram.story` |
| Threads posts | `instagram.thread_post` |
| comments on posts and reels | `instagram.comment` |
| direct messages, with reactions, shared posts, attachments and calls | `instagram.message` |
| likes of posts, comments, stories and threads | `instagram.like` |
| saved posts | `instagram.save` |
| saved collections, and the posts in them | `instagram.collection` |
| accounts you follow, close friends | `instagram.follow` |
| followers, follow requests | `instagram.follower`, `instagram.follow_request` |
| unfollowed and blocked accounts | `instagram.unfollow` |
| searches for profiles and words | `instagram.search` |
| logins and logouts | `instagram.login` |

## What stays unread

Your personal information, the ads and posts you have seen, shopping, and polls and quizzes in stories
become `instagram.unknown`.

Instagram writes accented letters and emoji in a broken encoding. Archivist repairs them, so "cafÃ©" reads "café".
