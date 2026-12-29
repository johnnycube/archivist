# A conversation is a timeline filter named by one of its events

- Status: accepted
- Date: 2026-12-30

## Context

Every provider with chats or comment threads writes `thread_external_id` on
its events, and nothing read it: a message stood alone on the timeline,
between a song and a search. `ARCHITECTURE.md` planned a `threads` table
with normalized conversations; migration 0006 dropped it unused.

A thread id means something only inside one connection at one source. Two
accounts at a source, or two sources, can use the same id for different
conversations. The API deliberately puts no account id on an event.

## Decision

- **A conversation is the events of one connection and one source that
  carry the same `thread_external_id`.** No table, no normalization: the
  column that is there is the model.
- **It is a filter of the timeline, named by an event**:
  `?thread=<event id>` on every read that takes filters (page, collapsed
  page, histogram, export). The server looks the event up as the caller's
  own and takes connection, source and thread id from it
  (`TimelineService.inThread` → `Query.Thread`, an `app.ThreadKey`). The
  client never sends a thread id or an account id, so neither needs to be
  validated, escaped or exposed.
- **One answer for every event that names no conversation** — no such
  event, somebody else's event, an event in no thread: `404`, the same
  body. A parameter that is not an id is a `400`.
- **Because it is a filter, the rest comes for free**: search and date
  range inside a conversation, its histogram, its export as NDJSON.
- **An index in timeline order** (0032, partial: only rows with a thread
  id), like the filter indexes of 0022, so a page of a long chat is an
  ordered scan that stops after the page.
- **The UI** opens it from an event ("Show the conversation"), clears the
  other filters, shows a banner with the way back, and does not fold
  repeats while it is shown: a chat is a run of one source and type and
  would become one cluster.

## Consequences

- The link to a conversation contains an event id. When that event is
  deleted (its import deleted, a reprocess that no longer finds it) the
  link answers 404 although other events of the conversation may remain;
  the UI then shows the whole archive and says so.
- A conversation is read newest first, like the timeline. There is no
  chat-style view (oldest first, bubbles, "who said it" on the side) and
  no jump to the place of the event it was opened from; the date range
  does that by hand.
- Replies (`parent_external_id`) are not drawn as a tree.
- There is no list of conversations and no facet for them.
- What a provider calls a thread decides what the filter shows: a chat for
  the messengers, a post with its comments for Reddit, a session for the
  assistants. Providers that write no thread id get no button.
- The same conversation imported under two connection labels is two
  conversations.
