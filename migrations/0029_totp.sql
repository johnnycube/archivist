-- +goose Up
-- (Migration-runner annotation. No Down section: migrations are forward-only.
-- The runner wraps this file in a transaction.)
--
-- A second factor for the password login (ADR 0021): a TOTP secret per user
-- and one-time recovery codes for the day the authenticator is gone.
--
-- A row without confirmed_at is an enrolment in progress: the secret was
-- shown, no code of it was seen yet, and the login does not ask for one.
-- last_step is the newest 30-second step a code was accepted for; a code for
-- that step or an older one is refused, so a code read over a shoulder cannot
-- be used again. The secret is stored as it is — the server has to compute
-- codes from it; who reads the database reads it (see the ADR).
CREATE TABLE user_totp (
    user_id      uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    secret       text NOT NULL,
    created_at   timestamptz NOT NULL,
    confirmed_at timestamptz,
    last_step    bigint NOT NULL DEFAULT 0
);

-- Recovery codes exist only beside a confirmed secret and go with it. Only
-- their SHA-256 is stored (they are random, 50 bits: nothing to brute-force
-- faster than to guess); used_at marks the one use each has.
CREATE TABLE user_recovery_codes (
    user_id   uuid NOT NULL REFERENCES user_totp(user_id) ON DELETE CASCADE,
    code_hash text NOT NULL,
    used_at   timestamptz,
    PRIMARY KEY (user_id, code_hash)
);
