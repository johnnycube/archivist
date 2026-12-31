---
title: Telegram export in Archivist
linkTitle: Telegram
description: Export Telegram chats with Telegram Desktop as JSON, zip the folder, import it into Archivist and search messages, media and contacts.
weight: 11
---

Archivist reads the export of Telegram Desktop in the format "Machine-readable JSON". The phone apps, the web version and
the Mac client from the App Store cannot create it. Telegram writes a folder, which you pack into a ZIP yourself.

## Export

1. Install [Telegram Desktop](https://desktop.telegram.org/) and log in.
2. Open the menu, **Settings**, **Advanced**, **Export Telegram data**.
3. Tick the chats and media you want, and raise the size limit if you want large files.
4. Under **Location and format** choose **Machine-readable JSON**. The preselected HTML cannot be read.
5. Choose **Export**. Telegram makes a newly logged-in computer wait 24 hours, unless you approve the export on your
   phone.
6. Pack the folder with `result.json` in it into a ZIP, with all its subfolders. On Linux:
   `zip -r telegram.zip DataExport_2026-11-08`.

A single chat can be exported in the same way, with **Export chat history** in the menu of the chat.
[Telegram's announcement](https://telegram.org/blog/export-and-more) shows the dialogs.

## Import it

Choose the source **Telegram** and the ZIP you made.

## What Archivist makes of it

| In the export | Event |
|---|---|
| messages of all chats, groups and channels, with media, polls, places, replies and reactions | `telegram.message` |
| calls, people joining, changed titles and other service messages | `telegram.service` |
| contacts | `telegram.contact` |

Everything else, such as the list of your sessions, becomes `telegram.unknown`.

## Good to know

Secret chats are never in an export, because they exist only on the two phones. A file above the size limit you chose is
named in the message but not contained. Media is found by its path next to `result.json`, so keep the folders as they are.
