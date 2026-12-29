# Favourites and notes on events

- Status: accepted
- Date: 2026-12-29

## Context

The archive was read-only for its owner: nothing could be marked for later
or commented on. `ARCHITECTURE.md` plans `tags` and `event_tags`; nothing of
it was built. The first thing people ask of a timeline of their own history
is "let me find this again" and "let me write down what this was".

Events are **imported**: a reprocess rewrites them, a completed run sweeps
the ones it did not write, deleting an import deletes them. An event's
identity across imports is `(user, account, source, external id)` (ADR
0015/0016), and an upsert on it keeps the row and its id.

## Decision

- **One annotation per event: a favourite mark and a note** (plain text,
  at most 4096 bytes). No tags: they need a vocabulary, a manager and a
  facet, and can be added beside this later.
- **Stored apart from the event, and deleted with it** (`event_annotations`,
  migration 0031: the event's id as primary key, `ON DELETE CASCADE`). No
  import writes to it, so importing an export again keeps what the user
  wrote. Whatever deletes the event deletes the annotation: deleting the
  import, a reprocess that no longer finds the event, deleting the account.
- **Considered and dropped: keying by the upsert key**, so that annotations
  survive "delete the import, upload it again". It leaves a user's notes in
  the database after they deleted the data the notes were about, with no
  way to see or remove them. Delete has to mean delete.
- **A port of its own**, `app.Annotations` (`Annotate`, `Annotations`),
  implemented by the same store types as `EventRepository`, which sees the
  same data as `Query.Favourites`. `TimelineService` attaches annotations to
  the events it returns; repositories do not.
- **The mark and the note change independently.**
  `POST /api/events/{id}/annotation` takes `favourite`, `note` or both; a
  part that is absent stays as it is, merged in the store in one statement.
  A browser tab that shows an old state can therefore not wipe a note by
  setting a star, or the other way round. Nothing marked and no note
  removes the row. The answer is the whole annotation.
- **On the wire** the event carries `favourite` and `note` only when set, so
  the shape of every other event is unchanged. `?favourite=1` filters every
  read that takes filters; the NDJSON export carries both fields.
- **Rendered as text**, like every other string from the archive.

## Consequences

- Deleting an import deletes the stars and notes on its events, and
  uploading the export again does not bring them back. So does a reprocess
  for events the export no longer yields. The export (`/api/export/events`)
  is the way to keep a copy.
- An event belongs to the import that wrote it last: with two overlapping
  exports, deleting the newer one removes the shared events and their
  annotations, although reprocessing the older one brings the events back.
- The search does not look into notes: `search_vector` is a column of
  `events` built from imported text.
- The same export imported under two connection labels is two sets of
  events, annotated separately.
- Clusters of the collapsed timeline show no mark; their members do once
  opened. A member annotated inside an open cluster shows the change after
  the next load.
- Annotations are not in the activity log; `deploy/backup.sh` covers them
  with the database dump.
