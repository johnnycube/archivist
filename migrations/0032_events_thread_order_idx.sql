-- +goose Up
-- A conversation (ADR 0026) is the events of one connection that share a
-- thread_external_id. Its pages are read in timeline order like every other
-- filter's (0022), so the index has that order and a page of a chat with a
-- hundred thousand messages stops after its 50 rows.
CREATE INDEX events_thread_order_idx
    ON events (user_id, account_id, thread_external_id, (COALESCE(occurred_at, TIMESTAMPTZ '-infinity')) DESC, id DESC)
    WHERE thread_external_id IS NOT NULL;
