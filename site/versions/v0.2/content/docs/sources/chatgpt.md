---
title: ChatGPT export in Archivist
linkTitle: ChatGPT
description: Export your ChatGPT conversations, import the ZIP into Archivist, and search every question and answer by word and date on your own server.
weight: 1
---

Archivist reads the export of ChatGPT and makes every message searchable, your questions as well as the answers. There is
no format to choose.

## Request it

1. Open ChatGPT, then **Settings**, **Data controls**.
2. At **Export data** choose **Export**, then **Confirm export**.

The link arrives by email, often within hours. OpenAI allows for up to 7 days. It works for 24 hours. In the workspaces of
ChatGPT Business and Enterprise the export is not available. [OpenAI's
help](https://help.openai.com/en/articles/7260999-how-do-i-export-my-chatgpt-history-and-data) has the details.

## Import it

Choose the source **ChatGPT** and upload the ZIP unchanged.

## What Archivist makes of it

Each message of `conversations.json`, or of `conversations-000.json` and the following files if the export is split, becomes a `chatgpt.message` with the title of the conversation. This includes the
output of tools and code, and the versions you left behind when you edited a question or asked for another answer. Such
messages have `on_current_branch` set to `false`.

Messages without text, picture and attachment are left out. They are part of how ChatGPT stores a conversation.

The other files, such as `chat.html`, `user.json` and the feedback, become `chatgpt.unknown`.

## Good to know

A picture in a conversation is named by its identifier, but the app does not show it, because the export names the file
differently. It is still in the stored ZIP.

A few messages that ChatGPT creates itself have no time. They take the time of the message before them, and the event
carries the note `time_inferred`.
