---
title: "Sources: the 16 data exports Archivist reads"
linkTitle: Sources
description: The data exports of 16 services that Archivist can import, with the format to choose, the waiting time and a page for each service.
weight: 40
---

Archivist reads the official data exports of 16 services. In the EU and the UK the GDPR obliges them to hand you your
data, and most offer the same file everywhere. Read the page of a service before you request its export: where there is a
choice of format, the preselected one is often HTML, which Archivist reads only from Google.

| Service | Choose | Usual waiting time |
|---|---|---|
| [ChatGPT](/docs/sources/chatgpt/) | no choice | hours, up to 7 days |
| [Claude](/docs/sources/claude/) | no choice | minutes to hours |
| [Discord](/docs/sources/discord/) | keep Messages ticked | days, up to 30 |
| [Facebook](/docs/sources/facebook/) | JSON instead of HTML, all time | minutes to days |
| [Google Takeout](/docs/sources/google/) | JSON instead of HTML for activity and history, `.zip` | minutes to days |
| [Instagram](/docs/sources/instagram/) | JSON instead of HTML, all time | hours to 2 days |
| [LinkedIn](/docs/sources/linkedin/) | the larger archive | 24 to 48 hours |
| [Mastodon](/docs/sources/mastodon/) | no choice | minutes to hours |
| [Bluesky](/docs/sources/bluesky/) | no choice; pack the file into a ZIP | at once |
| [Reddit](/docs/sources/reddit/) | all data | hours to 30 days |
| [Snapchat](/docs/sources/snapchat/) | Export JSON files, all time | hours to 7 days |
| [Spotify](/docs/sources/spotify/) | extended streaming history | 5 days, or up to 30 |
| [Telegram](/docs/sources/telegram/) | machine-readable JSON, from the desktop client | made on your computer |
| [TikTok](/docs/sources/tiktok/) | JSON | 1 to 4 days |
| [WhatsApp](/docs/sources/whatsapp/) | one export per chat | made on your phone |
| [X (Twitter)](/docs/sources/twitter/) | no choice | 24 hours or more |

The steps on these pages follow the help pages of the services as of September 2026. Menus move; if a label is not where
the page says, the linked help article of the service is the better guide. The same instructions are in the app under
**Help**.

## How far to trust the importers

Only the Facebook importer was developed against a real export. The other 14 were written from the documented formats and
from other open source readers of them, and tested with synthetic files. The import form marks them as experimental.

In practice this means: compare a few months of the timeline with what you remember, and look at the files in the report
that nobody read. The original ZIP stays on the server, so an importer that improves in a later release can
[read it again](/docs/import/#reprocess-after-an-upgrade). If something is missing, open an
[issue](https://github.com/johnnycube/archivist/issues/new/choose) with the copied report.

## What is not supported

A service that is not in the table cannot be imported, and there is no generic importer for CSV or JSON files. Among
the services without an importer are Signal, WeChat and Pinterest. Signal can now export the
chat history from its settings, but Archivist does not read that file.
