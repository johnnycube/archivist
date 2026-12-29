-- +goose Up
-- (Migration-runner annotation. No Down section: migrations are forward-only.
-- The runner wraps this file in a transaction.)
--
-- What the browser called itself (its User-Agent, cut short) when the session
-- was issued: the account page lists a user's sessions, and "created in March,
-- last used yesterday" alone does not tell them which device one is. It is a
-- label the client chose — never trusted, never used for a decision — and it
-- goes with the session. '' = unknown, which is what existing sessions get.
ALTER TABLE sessions ADD COLUMN client text NOT NULL DEFAULT '';
