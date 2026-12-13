---
title: X (Twitter) archive in Archivist
linkTitle: X (Twitter)
description: Download your X archive, import it into Archivist, and search tweets, replies, direct messages, likes and follows without an X account.
weight: 14
---

Archivist reads the archive you can download from X, formerly Twitter: tweets with their pictures, direct messages, likes,
follows and lists. The file comes in one format only, so there is nothing to choose.

## Request it

1. Open [x.com/settings/download_your_data](https://x.com/settings/download_your_data), or **More**, **Settings and
   privacy**, **Your account**, **Download an archive of your data**.
2. Enter your password and the code X sends you.
3. Choose **Request archive**.

X tells you when the file is ready, usually after 24 hours, sometimes after several days. You can download it for a few
days. [X's help](https://help.x.com/en/managing-your-account/how-to-download-your-x-archive) has the details.

## Import it

Choose the source **Twitter / X** and upload the ZIP unchanged. If the archive came in parts, select all of them together.

## What Archivist makes of it

| In the archive | Event |
|---|---|
| tweets, replies, retweets, also deleted ones and those for a circle or a community, with pictures and video | `twitter.tweet` |
| long posts | `twitter.note_tweet` |
| direct messages, one to one and in groups, with attachments | `twitter.dm` |
| who joined, left or renamed a group | `twitter.dm_event` |
| likes | `twitter.like` |
| accounts you follow, and your followers | `twitter.follow`, `twitter.follower` |
| blocked and muted accounts | `twitter.block`, `twitter.mute` |
| lists, saved searches, Moments | `twitter.list`, `twitter.saved_search`, `twitter.moment` |
| account and profile | `twitter.account` |

## What is missing

- Bookmarks are not in the archive of X at all.
- Likes, follows, followers, blocks, mutes, lists, saved searches and your profile have no date and come at the end of the
  timeline. A like does contain the text of the tweet, so search finds it.
- A direct message names its sender by number. Your own number is in the `twitter.account` event.
- Advertising data, inferred interests and the settings of TweetDeck stay `twitter.unknown`.
