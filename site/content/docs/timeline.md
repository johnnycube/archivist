---
title: Search and filter the timeline
linkTitle: Search and timeline
description: How full-text search, date ranges, sources, categories and event types work on the Archivist timeline, and what search cannot do.
weight: 30
---

The timeline of Archivist shows every imported event, newest first. You narrow it with words, dates, sources, categories
and types, and all filters work together. The address bar carries them, so you can bookmark a view.

![The timeline over eight years: filters on the left, buttons for each year above, a bar chart stacked by source, and cards with the events of 23 February 2024](../images/timeline.webp)

## Search for words

The search box finds whole words in the title and the text of events:

| You type | You find |
|---|---|
| `cassette` | events with the word cassette, in upper or lower case |
| `wheel cassette` | events that contain both words, in any order |
| `cassett` | nothing, because it is not a whole word |
| `wheels` | `wheels`, but not `wheel`: there are no word forms |

Phrases in quotes, `OR` and `*` have no special meaning. The metadata of an event, such as a link or a subreddit, is not
searched. Of a very long text, the first 150,000 characters are.

![A search for the word cassette with four results from Telegram, ChatGPT and Reddit on the same day](../images/search.webp)

## Choose a time

Click a year above the chart, then a month, a week and a day. Click a bar, or drag over several, to pick a range. The
date fields on the left take exact days. A day starts and ends at midnight in the time zone of your browser.

Two kinds of events do not sit where you would look for them:

- Some exports contain records without a date, for example your likes on X and your votes on Reddit. They come at the very end of
  the timeline, and a date range excludes them.
- Some exports name a time without its zone. Archivist then takes it as UTC. This concerns
  [WhatsApp](/docs/sources/whatsapp/) and parts of [LinkedIn](/docs/sources/linkedin/): such an event can be off by the
  distance between your zone and UTC.

## Filter by source, category and type

If you imported two accounts of one service under different connection labels, a list **Connection** appears below the
others. It narrows the timeline to one of these accounts. The numbers in it count all events of the account, not what
the other filters leave.

The lists on the left count what the current filters leave. Several entries of one list are added together, the lists
among each other narrow the result. Every event has a type named after its source, such as `reddit.comment`, and one of
nine categories:

| Category | Examples |
|---|---|
| content | posts, comments, notes, reviews |
| message | chats, direct messages, conversations with an assistant |
| reaction | likes, votes |
| save | saved posts, bookmarks, playlists |
| connection | friends, follows, subscriptions, servers |
| media | photos, stories, memories |
| profile | profile changes, positions, education |
| consumption | watched videos, played tracks, searches, visited pages |
| other | logins, trips, places, system messages, everything unknown |

## Keep long histories readable

Plays and watched videos can outnumber everything else. **Group repetitive events** folds a run of them into one card
that you can open: three or more of the same type, eight or more for the other categories, on one day and with no more
than 30 minutes in between. **Hide consumption** removes that category altogether.

## Open an event

![An opened event: a photo of a heron on a jetty, the caption, fields for tags and a note, and below them the source and the id of the record](../images/event.webp)

Click a card, or move with <kbd>j</kbd> and <kbd>k</kbd> and press <kbd>Enter</kbd>. The window shows the whole text,
pictures, audio and video that were in the export, and the fields Archivist kept: the id of the record, the conversation
it belongs to, the link, and whatever else the source provides. Other attachments, a PDF from a chat for example, are
offered as a download.

**Show the conversation** appears on an event that is part of one: a message of a chat, a comment under a post, a turn
of a session with an assistant. It narrows the timeline to that conversation and takes the other filters off; search,
the date range and the chart then work inside it, and the address can be bookmarked. **Show all events** above the
timeline leads back. A conversation is shown newest first and message by message, also when **Group repetitive events** is on.
What counts as one conversation is what the source's export says; the same chat imported under two connections is two.

**Favourite** at the top right marks the event with a star. Under the text you can write a **note**, up to 4096 bytes.
Both show on the card in the timeline. **Favourites only** in the sidebar narrows the timeline to the events with a star,
together with every other filter.

**Your tags** are labels of your own: type one and press <kbd>Enter</kbd>, click the × to take it off. A tag is up to 64
bytes, without commas and without invisible formatting characters such as a zero-width space or a soft hyphen (emoji and
the joiners that Persian or Indic writing needs are fine); upper and lower case are the same tag, and an event takes up to 20. The tags you use appear under
**Tag** in the sidebar with the number of their events; click one to narrow the timeline to it, several to see the
events with any of them. There is nothing to set up or clean up: a tag exists as long as an event has it.

Stars, notes and tags are yours, not part of the imported data, and they belong to their event. Importing a newer export of the
same account under the same connection keeps them. They are deleted together with the event: when you [delete its import](/docs/import/#delete-an-import), and when a
[reprocess](/docs/import/#reprocess-after-an-upgrade) no longer finds the event in the export. Download the
[export of your events](/docs/api/) first if you want a copy; it contains them. The search does not look into notes.

A picture is shown only if its file was in the export. Archivist never loads pictures from the original service; where an
export contains a web address instead of the file, you get a link.
