---
title: Claude export in Archivist
linkTitle: Claude
description: Export your conversations and projects from Claude, import the ZIP into Archivist, and search questions and answers on your own server.
weight: 2
---

Archivist reads the data export of Claude: all conversations, and your projects with their documents. There is no format
to choose.

## Request it

1. Open [claude.ai](https://claude.ai/settings/data-privacy-controls) in a browser or the desktop app. The phone apps do
   not offer the export.
2. Open **Settings**, **Privacy**.
3. Choose **Export data** and confirm.

The link arrives by email, usually after minutes. It works for 24 hours and only while you are logged in. On Team and
Enterprise plans members can export their own data once an owner has allowed it. The [help page](https://support.claude.com/en/articles/9450526-export-your-claude-data)
has the details.

## Import it

Choose the source **Claude** and upload the ZIP unchanged.

## What Archivist makes of it

| In the export | Event |
|---|---|
| messages of all conversations | `claude.message` |
| projects | `claude.project` |
| documents in projects | `claude.project_doc` |

`users.json` and `memories.json` become one `claude.unknown` entry each. A message without text is kept if it has an
attachment or a file; completely empty ones are left out.
