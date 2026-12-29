-- +goose Up
-- (Migration-runner annotation. No Down section: migrations are forward-only.
-- The runner wraps this file in a transaction.)
--
-- What happened to an account that its owner should be able to see: logins,
-- a changed password, a linked or removed login, sessions ended (ADR 0020).
-- action is one of app's Audit* names, detail what it concerned (a provider's
-- id); ip and client are where the request came from, '' for the operator's
-- CLI. The adapter keeps the newest 500 rows per user (app.AuditKeep), so the
-- table needs no janitor; the rows go with the user.
--
-- seq orders entries of the same instant and gives the pruning a total order.
CREATE TABLE audit_events (
    seq     bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    at      timestamptz NOT NULL,
    action  text NOT NULL,
    detail  text NOT NULL DEFAULT '',
    ip      text NOT NULL DEFAULT '',
    client  text NOT NULL DEFAULT ''
);
CREATE INDEX audit_events_user_idx ON audit_events (user_id, at DESC, seq DESC);
