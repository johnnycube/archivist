-- +goose Up
-- What a user adds to an event of their own: a favourite mark and a note
-- (ADR 0025). Keyed like the events' upsert key (0018), not by the event's
-- id: the row outlives its event, so that deleting an import and uploading
-- the export again brings the annotations back with the events. A row
-- without an event is invisible.
CREATE TABLE event_annotations (
    user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    account_id  uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    source_id   text NOT NULL,
    external_id text NOT NULL,
    favourite   boolean NOT NULL DEFAULT false,
    note        text NOT NULL DEFAULT '',
    updated_at  timestamptz NOT NULL,
    PRIMARY KEY (user_id, account_id, source_id, external_id)
);

-- The favourites filter starts from the few marked rows of a user.
CREATE INDEX event_annotations_favourites_idx ON event_annotations (user_id) WHERE favourite;
