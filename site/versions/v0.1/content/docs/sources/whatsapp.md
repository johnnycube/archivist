---
title: WhatsApp chat export in Archivist
linkTitle: WhatsApp
description: Export WhatsApp chats from Android or iPhone as ZIP files, import them into Archivist and search them, with media and several phone languages.
weight: 13
---

Archivist reads the ZIP that WhatsApp creates with **Export chat**. There is one file per chat, made on the phone in
seconds, and no export of all chats at once. The report under "Request account info" contains no messages.

## Export a chat

On Android, open the chat, the menu at the top right, **More**, **Export chat**. On an iPhone, open the chat, tap its name,
scroll down to **Export Chat**. Choose with or without media, and save the file where you can reach it from the browser.

- With media, WhatsApp exports only about the newest 10,000 messages, without media about 40,000. For a long chat export
  without.
- If Android gives you a text file and loose pictures, put them into one ZIP.
- Keep the name of the file from an iPhone, `WhatsApp Chat - <name>.zip`. The name of the chat is nowhere else in it.

The steps are also in [WhatsApp's help](https://faq.whatsapp.com/1180414079177245).

## Import it

Choose the source **WhatsApp** and one file. Several files selected together are taken as parts of one export, so import
each chat on its own.

Use the same connection label each time, such as your name. On Android the name of the chat comes from the text file
inside, on an iPhone from the name of the ZIP. The label does not change it.

## What Archivist makes of it

| In the chat | Event |
|---|---|
| a message, with its picture, voice note or document | `whatsapp.message` |
| "… changed the subject", "Messages are end-to-end encrypted" and the like | `whatsapp.system` |

The text files differ with the language and settings of the phone. Archivist recognises days before months and months
before days, years with two and four digits, 12 and 24 hours, with and without seconds. Where a whole chat leaves it open
whether `4/5` is April or May, the event says in its metadata that the order was guessed.

## Good to know

The file contains no time zone. Archivist stores the times as UTC, so messages are off by the distance between your zone
and UTC.

A message has no id in the file. Archivist builds one from the chat's name, the time, the sender and the text. If you
export a chat again later, known messages are recognised. If the ZIP of an iPhone was renamed in between, the chat is
called "WhatsApp chat" and all its messages are imported a second time.

Decide for one way per chat, with or without media. The line of a picture reads differently in the two exports, so each
message with media appears twice if you import both. Messages of text only are recognised. To change over, delete the
earlier import first.
