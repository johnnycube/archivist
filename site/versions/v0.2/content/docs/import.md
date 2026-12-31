---
title: Import a data export
linkTitle: Import an export
description: Upload the ZIP of a data export to Archivist, read the coverage report, import newer exports, reprocess, cancel and delete imports.
weight: 20
---

You import a data export into Archivist by uploading its ZIP on the **Import** page. The server keeps the file, reads it
in the background and turns every record into an event on your timeline. How to request the file from each service is
described under [Sources](/docs/sources/).

![The import page: a form with source, connection label and file chooser on the left, below it the supported sources, and on the right the connections with their event counts above a table of finished imports with their event counts and the buttons Copy report, Reprocess and Delete](../images/import.webp)

## Upload the file

**Source** decides which importer reads the file. Archivist does not guess it. A Reddit export imported as Google ends
up as a handful of `google.unknown` entries; delete that import and upload the file again.

**Connection label** names the account, `default` if you leave it. Events are unique per label, so use one label per
account and keep it for later exports of the same account. With another label, the same export is imported a second time.

**Archive** takes the ZIP as the service sent it. Do not unpack or repack it. Large exports of Google, Meta, Snapchat
and X come in parts: select all of them in the one file dialog, 64 at most, and they are read as one archive. Separate
exports, such as two WhatsApp chats, are separate imports.

One upload may have 8 GiB. The server's operator can change that and the other limits, see
[Configuration](/docs/configuration/#limits).

## While it runs

The upload is copied to the server first, and only then the import starts. You can leave the page after the upload. One
import runs at a time for the whole server, and the users take turns. You can have three imports waiting or running.

**Cancel** stops an import within a few seconds. Events saved up to then stay until you delete the import.

## Read the report

| Number | Meaning |
|---|---|
| new | events that were not in your archive before |
| already archived | events an earlier import had brought; they were refreshed, not doubled |
| mapped | files in the ZIP that an importer read |
| generic | files nobody read; each became one `<source>.unknown` event |

A whole file Archivist does not know, and a record its importer cannot read, is stored as `<source>.unknown` with its
name, size, checksum and the beginning of its content. A few such entries are normal, for example account settings. The
report does not mention single fields that an importer does not know inside a record it can read. Those are only in the
stored ZIP. If *everything* is unknown, the export has the wrong format, usually HTML instead of JSON.

**Copy report** puts the numbers and the names of the unread files on the clipboard, for a
[bug report](https://github.com/johnnycube/archivist/issues). It contains no content of your export, but read the file
names before you post them. Never attach the export itself.

## Import a newer export

Request a new export of the same account and import it under the same label. Records that are already there are updated,
new ones are added, and events that are missing from the new export stay. This holds because each event has an id made
from the record, such as the id of a Reddit comment.

Two cases lead to doubles: another connection label, and a file that names its records differently. A WhatsApp chat
exported once with and once without media is such a case. The pages of [WhatsApp](/docs/sources/whatsapp/#good-to-know)
and [Spotify](/docs/sources/spotify/#good-to-know) have the details.

## Rename a connection

The list **Connections** on the import page shows each account you imported with its label and the number of its
events. **Rename** gives it another label. The events stay where they are, the imports of the connection show the new
label. Type the new label when you import the next export of that account: an import under the old label starts a new
connection.

A label can be used once per source. A connection cannot be renamed while one of its imports is queued or running.

## Reprocess after an upgrade

**Reprocess** reads the stored ZIP again with the importers of the running version. Use it after an upgrade that
improved an importer. Events the new version no longer produces are removed at the end, and the report counts them as
superseded. Your stars, notes and tags stay on every event the run still produces; those on a superseded event are
removed with it.

If you have several exports of one account, reprocess them from the oldest to the newest. Each run writes its own version
of an event over the one that is there, so reprocessing an older export last brings back its older text.

## Delete an import

**Delete** removes the import, the stored ZIP, its events with the stars, notes and tags you put on them, and the pictures and
videos that came only with it. There is no undo: uploading the export again brings back the events, not your stars, notes and
tags.

An event belongs to the import that read it last. So if two exports of an account overlap, deleting the older one leaves
the shared events in place, and deleting the newer one removes them, although the older export contains them too. Press
**Reprocess** on the older import to bring them back.

## What an import cannot exceed

These limits protect the server from broken and hostile files. They are fixed, no setting changes them:

| Limit | Value |
|---|---|
| files in the archive, all parts together | 200,000 |
| size after unpacking, all parts together | 20 GiB |
| the path of a file in the archive | 4,096 bytes |
| one JSON record | 64 MiB and 1,000,000 values; in Twitter messages and Hangouts, values are counted per message |
| one text in a JSON record | 16 MiB |
| files of one event | 10,000; the event says how many more there were |
| one CSV row | 4 MiB, 1,024 columns with names of 16 KiB together |
| title and text of one event | 4 KiB and 1 MiB; longer ones are cut and counted in the report |
| metadata of one event | 256 KiB; larger metadata is replaced by a note of its size and counted in the report |

An archive above 20 GiB is refused as a whole. When you request a Google Takeout, leave YouTube's "videos" out and
pick only the photo albums you want here.
