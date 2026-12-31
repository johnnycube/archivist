package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/lib/pq"

	"github.com/johnnycube/archivist/internal/app"
)

// Passkeys is a PostgreSQL app.Passkeys over user_passkeys and
// webauthn_ceremonies (migration 0030).
type Passkeys struct{ db *sql.DB }

// NewPasskeys wraps a pool as the passkey store.
func NewPasskeys(db *sql.DB) Passkeys { return Passkeys{db: db} }

var _ app.Passkeys = Passkeys{}

// Add inserts p. The user's row is locked first (NO KEY: inserts that
// reference the user go on), so that two registrations at once count each
// other; the unique index on credential_id refuses a
// credential that is stored already.
func (p Passkeys) Add(ctx context.Context, k app.Passkey, limit int) (string, error) {
	if !isUUID(k.UserID) {
		return "", app.ErrNotFound
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	// Two statements: the count has to see what a registration that held
	// the lock a moment ago committed, and a statement sees what was
	// committed when it began.
	var n int
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE`, k.UserID).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return "", app.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM user_passkeys WHERE user_id = $1`, k.UserID).Scan(&n); err != nil {
		return "", err
	}
	if n >= limit {
		return "", app.ErrTooManyPasskeys
	}
	var id string
	err = tx.QueryRowContext(ctx, `
INSERT INTO user_passkeys (user_id, credential_id, record, name, created_at)
VALUES ($1, $2, $3::jsonb, $4, $5)
ON CONFLICT (credential_id) DO NOTHING
RETURNING id`, k.UserID, k.CredentialID, string(k.Record), k.Name, k.CreatedAt.UTC()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", app.ErrPasskeyExists
	}
	if err != nil {
		return "", err
	}
	return id, tx.Commit()
}

const pkColumns = `id, user_id, credential_id, record, name, created_at, last_used_at`

func scanPasskey(row interface{ Scan(...any) error }) (app.Passkey, error) {
	var (
		k    app.Passkey
		used sql.NullTime
	)
	if err := row.Scan(&k.ID, &k.UserID, &k.CredentialID, &k.Record, &k.Name, &k.CreatedAt, &used); err != nil {
		return app.Passkey{}, err
	}
	k.CreatedAt = k.CreatedAt.UTC()
	if used.Valid {
		k.LastUsedAt = used.Time.UTC()
	}
	return k, nil
}

// List returns the user's passkeys, oldest first.
func (p Passkeys) List(ctx context.Context, userID string) ([]app.Passkey, error) {
	if !isUUID(userID) {
		return nil, nil
	}
	rows, err := p.db.QueryContext(ctx, `SELECT `+pkColumns+` FROM user_passkeys WHERE user_id = $1 ORDER BY created_at, id`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []app.Passkey
	for rows.Next() {
		k, err := scanPasskey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// ByCredential finds a passkey by the authenticator's id of it.
func (p Passkeys) ByCredential(ctx context.Context, credentialID []byte) (app.Passkey, bool, error) {
	k, err := scanPasskey(p.db.QueryRowContext(ctx, `SELECT `+pkColumns+` FROM user_passkeys WHERE credential_id = $1`, credentialID))
	if errors.Is(err, sql.ErrNoRows) {
		return app.Passkey{}, false, nil
	}
	return k, err == nil, err
}

// Used stores the record after a login.
func (p Passkeys) Used(ctx context.Context, userID, id string, record []byte, at time.Time) (bool, error) {
	if !isUUID(userID) || !isUUID(id) {
		return false, nil
	}
	return affectedOne(p.db.ExecContext(ctx, `
UPDATE user_passkeys SET record = $3::jsonb, last_used_at = $4 WHERE user_id = $1 AND id = $2`,
		userID, id, string(record), at.UTC()))
}

// Remove deletes one passkey of the user.
func (p Passkeys) Remove(ctx context.Context, userID, id string) (bool, error) {
	if !isUUID(userID) || !isUUID(id) {
		return false, nil
	}
	return affectedOne(p.db.ExecContext(ctx, `DELETE FROM user_passkeys WHERE user_id = $1 AND id = $2`, userID, id))
}

// RemoveAll deletes the user's passkeys.
func (p Passkeys) RemoveAll(ctx context.Context, userID string) (int, error) {
	if !isUUID(userID) {
		return 0, nil
	}
	res, err := p.db.ExecContext(ctx, `DELETE FROM user_passkeys WHERE user_id = $1`, userID)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// PutCeremony stores c and deletes the expired ones.
func (p Passkeys) PutCeremony(ctx context.Context, key string, c app.Ceremony, now time.Time) error {
	if _, err := p.db.ExecContext(ctx, `DELETE FROM webauthn_ceremonies WHERE expires_at < $1`, now.UTC()); err != nil {
		return err
	}
	var user sql.NullString
	if c.UserID != "" {
		if !isUUID(c.UserID) {
			return app.ErrNotFound
		}
		user = sql.NullString{String: c.UserID, Valid: true}
	}
	_, err := p.db.ExecContext(ctx, `
INSERT INTO webauthn_ceremonies (key, kind, user_id, state, expires_at) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (key) DO UPDATE SET kind = EXCLUDED.kind, user_id = EXCLUDED.user_id, state = EXCLUDED.state, expires_at = EXCLUDED.expires_at`,
		key, c.Kind, user, c.State, c.Expires.UTC())
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && pqErr.Code == "23503" { // the user is gone
		return app.ErrNotFound
	}
	return err
}

// TakeCeremony deletes the ceremony under key and returns it: one statement,
// so of two answers to one challenge only one gets it.
func (p Passkeys) TakeCeremony(ctx context.Context, key string, now time.Time) (app.Ceremony, bool, error) {
	var (
		c    app.Ceremony
		user sql.NullString
	)
	err := p.db.QueryRowContext(ctx, `
DELETE FROM webauthn_ceremonies WHERE key = $1 RETURNING kind, user_id, state, expires_at`, key).
		Scan(&c.Kind, &user, &c.State, &c.Expires)
	if errors.Is(err, sql.ErrNoRows) {
		return app.Ceremony{}, false, nil
	}
	if err != nil {
		return app.Ceremony{}, false, err
	}
	c.UserID, c.Expires = user.String, c.Expires.UTC()
	if c.Expires.Before(now) {
		return app.Ceremony{}, false, nil
	}
	return c, true, nil
}
