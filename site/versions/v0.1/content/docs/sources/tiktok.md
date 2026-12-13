---
title: TikTok data export in Archivist
linkTitle: TikTok
description: Download your TikTok data as JSON, import it into Archivist, and search watch history, likes, favourites, comments and messages by date.
weight: 12
---

Archivist reads the TikTok data export: the history of watched videos, likes, favourites, comments, messages and
searches. Choose **JSON** as the file format when you request it. TXT is preselected.

## Request it

1. In the app open **Profile**, the menu, **Settings and privacy**, **Account**, **Download your data**. On the web it is
   under [Settings](https://www.tiktok.com/setting), **Privacy**, **Data**.
2. Keep **All data** selected.
3. Set **File format** to **JSON**.
4. Choose **Request data**.

TikTok tells you in the app when the file is ready, after 1 to 4 days. It can be downloaded for 4 days.
[TikTok's help](https://support.tiktok.com/en/account-and-privacy/personalized-ads-and-data/requesting-your-data) has the
details.

## Import it

Choose the source **TikTok** and upload the ZIP unchanged.

If you already have the TXT version, try it before you ask again. Archivist reads it too, although the help inside the
app of this release says otherwise. The format is less well documented, so more of it may stay `tiktok.unknown`.

## What Archivist makes of it

| In the export | Event |
|---|---|
| watched videos | `tiktok.watch` |
| searches | `tiktok.search` |
| likes | `tiktok.like` |
| favourite videos, sounds, effects and hashtags | `tiktok.save` |
| shared videos and profiles | `tiktok.share` |
| your videos | `tiktok.post` |
| comments | `tiktok.comment` |
| direct messages | `tiktok.message` |
| accounts you follow, followers, blocked accounts | `tiktok.follow`, `tiktok.follower`, `tiktok.block` |
| logins | `tiktok.login` |

Profile, settings, ads and shopping data become `tiktok.unknown`.

## Good to know

Watched, liked and shared videos are web addresses with a date. TikTok does not say what the video was about, so a search
for its subject finds nothing, and the address stops working when the video is deleted. Your own videos are links too.
