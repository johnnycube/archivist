# Favourites and notes on events

- Status: accepted
- Date: 2026-12-29

## Context

The archive was read-only for its owner: nothing could be marked for later
or commented on. `ARCHITECTURE.md` plans `tags` and `event_tags`; nothing of
it was built. The first thing people ask of a timeline of their own history
is "let me find this again" and "let me write down what this was".

Two properties of the data model shape the answer. Events are **imported**:
a reprocess rewrites them, a completed run sweeps the ones it did not write,
deleting an import deletes them. And an event's id is assigned by the store,
while its identity across imports is `(user, account, source, external id)`
(ADR 0015/0016).

## Decision

- **One annotation per event: a favourite mark and a note** (plain text,
  at most 4096 bytes). No tags: they need a vocabulary, a manager and a
  facet, and can be added beside this later.
- **Stored apart from the event, under the event's upsert key**
  (`event_annotations`, migration 0031), not under its id and not as columns
  of `events`. What the user wrote is not imported data and no import
  touches it: an upsert keeps it, and when an import is deleted and the
  export uploaded again to the same connection, the annotations are on the
  events again. A row whose event is gone is invisible, not deleted.
- **A port of its own**, `app.Annotations` (`Annotate`, `Annotations`),
  implemented by the same store types as `EventRepository`, which sees the
  same data as `Query.Favourites`. `TimelineService` attaches annotations to
  the events it returns; repositories do not.
- **The client sends the state it wants**, not a change:
  `POST /api/events/{id}/annotation {"favourite", "note"}`. Nothing marked
  and no note removes the row.
- **On the wire** the event carries `favourite` and `note` only when set, so
  the shape of every other event is unchanged. `?favourite=1` filters every
  read that takes filters; the NDJSON export carries both fields.
- **Rendered as text**, like every other string from the archive.

## Consequences

- The search does not look into notes: `search_vector` is a column of
  `events` built from imported text. Favourites are found with the filter,
  notes by eye.
- An annotation is lost for good only with its connection or its account.
  One that points at an event that never comes back stays in the table,
  unseen; there is no clean-up, and a user cannot list such rows.
- If a provider changes how it derives external ids (ADR 0016 says it must
  not), annotations stay behind on the old keys.
- The same export imported under two connection labels is two sets of
  events, annotated separately.
- Clusters of the collapsed timeline show no mark; their members do once
  opened. A member annotated inside an open cluster shows the change after
  the next load.
- Annotations are not in the activity log, and `deploy/backup.sh` covers
  them with the database dump.
