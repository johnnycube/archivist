-- +goose Up
-- Tags (ADR 0027): the labels a user puts on an event, beside the favourite
-- mark and the note of 0031 and with the same life — deleted with the event.
-- An array on the annotation row: an event has a handful, they are always
-- read and written together with it, and one row stays one annotation.
ALTER TABLE event_annotations ADD COLUMN tags text[] NOT NULL DEFAULT '{}';

-- Listing a user's tags (GET /api/tags) reads only the tagged rows. The tag
-- filter does not need it: it probes by event id, the primary key.
CREATE INDEX event_annotations_tagged_idx ON event_annotations (user_id) WHERE tags <> '{}';
