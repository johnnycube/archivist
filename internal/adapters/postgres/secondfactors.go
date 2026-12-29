package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/lib/pq"

	"github.com/johnnycube/archivist/internal/app"
)

// SecondFactors is a PostgreSQL app.SecondFactors over user_totp and
// user_recovery_codes (migration 0029).
type SecondFactors struct{ db *sql.DB }

// NewSecondFactors wraps a pool as the second-factor store.
func NewSecondFactors(db *sql.DB) SecondFactors { return SecondFactors{db: db} }

var _ app.SecondFactors = SecondFactors{}

// Begin upserts the pending secret; the conflict clause leaves a confirmed
// row alone, and the SELECT on users inserts nothing for a user that is gone.
func (p SecondFactors) Begin(ctx context.Context, userID, secret string, now time.Time) (bool, error) {
	if !isUUID(userID) {
		return false, nil
	}
	res, err := p.db.ExecContext(ctx, `
INSERT INTO user_totp (user_id, secret, created_at)
SELECT id, $2, $3 FROM users WHERE id = $1
ON CONFLICT (user_id) DO UPDATE SET secret = EXCLUDED.secret, created_at = EXCLUDED.created_at
WHERE user_totp.confirmed_at IS NULL`, userID, secret, now.UTC())
	return affectedOne(res, err)
}

// Confirm marks the pending secret confirmed and stores its recovery codes
// in one statement.
func (p SecondFactors) Confirm(ctx context.Context, userID, secret string, step int64, recoveryHashes []string, now time.Time) (bool, error) {
	if !isUUID(userID) {
		return false, nil
	}
	var confirmed int
	err := p.db.QueryRowContext(ctx, `
WITH c AS (
  UPDATE user_totp SET confirmed_at = $3, last_step = $4
  WHERE user_id = $1 AND secret = $2 AND confirmed_at IS NULL
  RETURNING user_id
), added AS (
  INSERT INTO user_recovery_codes (user_id, code_hash)
  SELECT c.user_id, h FROM c, unnest($5::text[]) AS h
  ON CONFLICT DO NOTHING
)
SELECT count(*) FROM c`, userID, secret, now.UTC(), step, pq.Array(recoveryHashes)).Scan(&confirmed)
	return confirmed == 1, err
}

// Get returns the user's state.
func (p SecondFactors) Get(ctx context.Context, userID string) (app.TOTPState, bool, error) {
	if !isUUID(userID) {
		return app.TOTPState{}, false, nil
	}
	var st app.TOTPState
	var confirmedAt sql.NullTime
	err := p.db.QueryRowContext(ctx, `
SELECT secret, created_at, confirmed_at, last_step,
       (SELECT count(*) FROM user_recovery_codes r WHERE r.user_id = t.user_id AND r.used_at IS NULL)
FROM user_totp t WHERE user_id = $1`, userID).Scan(&st.Secret, &st.Since, &confirmedAt, &st.LastStep, &st.RecoveryCodes)
	if errors.Is(err, sql.ErrNoRows) {
		return app.TOTPState{}, false, nil
	}
	if err != nil {
		return app.TOTPState{}, false, err
	}
	st.Since = st.Since.UTC()
	if confirmedAt.Valid {
		st.Confirmed, st.ConfirmedAt = true, confirmedAt.Time.UTC()
	}
	return st, true, nil
}

// UseStep is a compare-and-swap on last_step.
func (p SecondFactors) UseStep(ctx context.Context, userID string, step int64) (bool, error) {
	if !isUUID(userID) {
		return false, nil
	}
	res, err := p.db.ExecContext(ctx, `
UPDATE user_totp SET last_step = $2
WHERE user_id = $1 AND confirmed_at IS NOT NULL AND last_step < $2`, userID, step)
	return affectedOne(res, err)
}

// UseRecoveryCode marks the code used, if it is the user's and unused.
func (p SecondFactors) UseRecoveryCode(ctx context.Context, userID, codeHash string, now time.Time) (bool, error) {
	if !isUUID(userID) {
		return false, nil
	}
	res, err := p.db.ExecContext(ctx, `
UPDATE user_recovery_codes SET used_at = $3
WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL`, userID, codeHash, now.UTC())
	return affectedOne(res, err)
}

// ReplaceRecoveryCodes swaps the codes in one transaction, holding the row
// of the confirmed secret.
func (p SecondFactors) ReplaceRecoveryCodes(ctx context.Context, userID string, hashes []string) (bool, error) {
	if !isUUID(userID) {
		return false, nil
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	var one int
	err = tx.QueryRowContext(ctx, `
SELECT 1 FROM user_totp WHERE user_id = $1 AND confirmed_at IS NOT NULL FOR UPDATE`, userID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_recovery_codes WHERE user_id = $1`, userID); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO user_recovery_codes (user_id, code_hash)
SELECT $1, h FROM unnest($2::text[]) AS h ON CONFLICT DO NOTHING`, userID, pq.Array(hashes)); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// Remove deletes the row; the recovery codes go with it (foreign key).
func (p SecondFactors) Remove(ctx context.Context, userID string) (bool, error) {
	if !isUUID(userID) {
		return false, nil
	}
	var was bool
	err := p.db.QueryRowContext(ctx, `
DELETE FROM user_totp WHERE user_id = $1 RETURNING confirmed_at IS NOT NULL`, userID).Scan(&was)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return was, err
}

// Abandon deletes the row while it is pending.
func (p SecondFactors) Abandon(ctx context.Context, userID string) error {
	if !isUUID(userID) {
		return nil
	}
	_, err := p.db.ExecContext(ctx, `DELETE FROM user_totp WHERE user_id = $1 AND confirmed_at IS NULL`, userID)
	return err
}

// Reseal swaps the stored secret while it is from.
func (p SecondFactors) Reseal(ctx context.Context, userID, from, to string) (bool, error) {
	if !isUUID(userID) {
		return false, nil
	}
	return affectedOne(p.db.ExecContext(ctx, `UPDATE user_totp SET secret = $3 WHERE user_id = $1 AND secret = $2`, userID, from, to))
}

// affectedOne reports whether a statement changed exactly one row.
func affectedOne(res sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}
