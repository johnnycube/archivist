---
title: Discord data package in Archivist
linkTitle: Discord
description: Request your Discord data package, import package.zip into Archivist and search the messages you wrote in servers and direct messages.
weight: 3
---

Archivist reads Discord's data package and makes every message you wrote searchable, in servers, groups and direct
messages. The package has only your own side of a conversation. This is a limit of Discord's export.

## Request it

1. Open **User Settings**, **Data & Privacy**.
2. At **Request all of my data**, choose **Request Data**.
3. If you are asked for categories, keep Account, Messages and Servers ticked.

Discord sends the link to the verified address of the account, mostly after a few days, at the latest after 30. You can ask
once every 30 days. [Discord's help](https://support.discord.com/hc/en-us/articles/360004027692-Requesting-a-Copy-of-your-Data)
has the details.

## Import it

Choose the source **Discord** and upload `package.zip` unchanged.

## What Archivist makes of it

| In the package | Event |
|---|---|
| your messages, with the number of the channel | `discord.message` |
| the channels and chats you wrote in | `discord.channel` |
| the servers you are a member of | `discord.server` |
| friends, blocked people and requests | `discord.friend` |

Account settings and the activity logs become `discord.unknown`.

## Good to know

Attachments are not in the package, only their web addresses. Archivist shows the address as a link and does not download
the file.

A message is titled "Message in channel" and a number, because the package names the channel elsewhere. The event
`discord.channel` with the same `channel_id` in its metadata has the name, as "Channel general in Garden Club" or "Direct
Message with jane". Filter by the type `discord.channel` to see them all.

Servers, channels and friends are lists without a date, and come at the end of the timeline.
