-- +goose Up
-- (Migration-runner annotation. No Down section: migrations are forward-only.
-- The runner wraps this file in a transaction.)
--
-- Passkeys (ADR 0022): WebAuthn credentials a user logs in with.
--
-- credential_id is the authenticator's id of the credential; a login knows
-- nothing else, so it is unique over all users. record is the verifier's
-- credential record (public key, flags, signature counter) as JSON; the
-- database does not look inside. A public key is no secret: who reads this
-- table cannot log in with it.
CREATE TABLE user_passkeys (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id       uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    credential_id bytea NOT NULL UNIQUE,
    record        jsonb NOT NULL,
    name          text NOT NULL,
    created_at    timestamptz NOT NULL,
    last_used_at  timestamptz
);
CREATE INDEX user_passkeys_user_idx ON user_passkeys (user_id, created_at, id);

-- A WebAuthn ceremony in progress: the challenge the server issued (inside
-- state), kept until it is answered — once — or expires after a few minutes.
-- key is the SHA-256 of a token only the browser holds. user_id is NULL for
-- a login: nobody is known before the answer.
CREATE TABLE webauthn_ceremonies (
    key        text PRIMARY KEY,
    kind       text NOT NULL,
    user_id    uuid REFERENCES users(id) ON DELETE CASCADE,
    state      bytea NOT NULL,
    expires_at timestamptz NOT NULL
);
CREATE INDEX webauthn_ceremonies_expires_idx ON webauthn_ceremonies (expires_at);
