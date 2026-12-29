-- +goose Up
-- (Migration-runner annotation. No Down section: migrations are forward-only.
-- The runner wraps this file in a transaction.)
--
-- When the holder of a session last proved who they are: the moment of a
-- password login, or the time an identity provider reports for its own login
-- (the ID token's auth_time). An account without a password confirms sensitive
-- changes by this being recent (ADR 0019). NULL = unknown, which confirms
-- nothing: that is what the sessions that exist right now get, so their
-- holders log in once more before such a change. Nobody is logged out.
ALTER TABLE sessions ADD COLUMN authenticated_at timestamptz;

-- The link of a provider login that this session's holder confirmed and has
-- not finished yet: the SHA-256 of the attempt's state, and until when the
-- provider's answer is accepted. The callback that links the identity
-- consumes it, so only an attempt the server itself started — after the
-- confirmation — can link anything; what the browser carries (the attempt
-- cookie) is not proof of that. NULL = none.
ALTER TABLE sessions ADD COLUMN link_state_hash text;
ALTER TABLE sessions ADD COLUMN link_expires_at timestamptz;
