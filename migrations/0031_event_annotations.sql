-- +goose Up
-- What a user adds to an event of their own: a favourite mark and a note
-- (ADR 0025). A row belongs to its event and goes with it: deleting an
-- import, or a reprocess that no longer finds the event, deletes what was
-- written about it too. An upsert keeps the event's id, so a new import of
-- the same export keeps the annotation.
CREATE TABLE event_annotations (
    event_id   uuid PRIMARY KEY REFERENCES events(id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    favourite  boolean NOT NULL DEFAULT false,
    note       text NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL
);

-- The favourites filter starts from the few marked rows of a user.
CREATE INDEX event_annotations_favourites_idx ON event_annotations (user_id) WHERE favourite;
