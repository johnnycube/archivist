package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/johnnycube/archivist/internal/app"
)

// Sessions is a PostgreSQL app.Sessions. It stores what the application layer
// gives it — the SHA-256 of the opaque token, never the token — so a database
// leak does not leak live sessions. Time comes from the application's clock,
// not from now(), so expiry is the same rule in every store.
type Sessions struct {
	// IdleTTL ends sessions no Lookup has used for that long (<= 0: never).
	// Set it before the store is used.
	IdleTTL time.Duration

	db  *sql.DB
	ttl time.Duration
}

// NewSessions wraps a pool as a session store with the given TTL.
func NewSessions(db *sql.DB, ttl time.Duration) *Sessions {
	if ttl <= 0 {
		ttl = app.DefaultSessionTTL
	}
	return &Sessions{db: db, ttl: ttl}
}

var _ app.Sessions = (*Sessions)(nil)

// idleCutoff is the last_seen_at a session must be NEWER than to be live; with
// no idle timeout that is a time before every session.
func (s *Sessions) idleCutoff(now time.Time) time.Time {
	if s.IdleTTL <= 0 {
		return time.Time{}
	}
	return now.Add(-s.IdleTTL).UTC()
}

func (s *Sessions) Create(ctx context.Context, tokenHash, userID string, now time.Time) error {
	return s.CreateReplacing(ctx, tokenHash, userID, "", now, now)
}

// CreateReplacing inserts the session and revokes the previous one — if it is
// the same user's — in a single statement, hence atomically.
func (s *Sessions) CreateReplacing(ctx context.Context, tokenHash, userID, previousHash string, now, authAt time.Time) error {
	// Opportunistic sweep keeps the table from accumulating dead rows.
	_, _ = s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= $1 OR last_seen_at <= $2`,
		now.UTC(), s.idleCutoff(now))
	_, err := s.db.ExecContext(ctx, `
WITH revoked AS (
  DELETE FROM sessions WHERE token_hash = $5 AND user_id = $2 AND token_hash <> $1
)
INSERT INTO sessions (token_hash, user_id, created_at, expires_at, last_seen_at, authenticated_at) VALUES ($1, $2, $3, $4, $3, $6)`,
		tokenHash, userID, now.UTC(), now.Add(s.ttl).UTC(), previousHash,
		sql.NullTime{Time: authAt.UTC(), Valid: !authAt.IsZero()})
	return err
}

// Lookup is a read. Only when the recorded use is app.SessionTouchInterval old
// or older does it write the new one — at most one write per session per
// interval, however many requests the session authenticates.
func (s *Sessions) Lookup(ctx context.Context, tokenHash string, now time.Time) (string, bool, error) {
	var (
		userID   string
		lastSeen time.Time
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT user_id, last_seen_at FROM sessions WHERE token_hash=$1 AND expires_at > $2 AND last_seen_at > $3`,
		tokenHash, now.UTC(), s.idleCutoff(now)).Scan(&userID, &lastSeen)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if now.Sub(lastSeen) >= app.SessionTouchInterval {
		// The guard keeps a concurrent, later touch from being overwritten.
		if _, err := s.db.ExecContext(ctx,
			`UPDATE sessions SET last_seen_at=$2 WHERE token_hash=$1 AND last_seen_at < $2`,
			tokenHash, now.UTC()); err != nil {
			return "", false, err
		}
	}
	return userID, true, nil
}

// AuthenticatedAt reads authenticated_at (NULL = unknown = the zero time)
// under Lookup's liveness rule.
func (s *Sessions) AuthenticatedAt(ctx context.Context, tokenHash string, now time.Time) (string, time.Time, bool, error) {
	var (
		userID string
		authAt sql.NullTime
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT user_id, authenticated_at FROM sessions WHERE token_hash=$1 AND expires_at > $2 AND last_seen_at > $3`,
		tokenHash, now.UTC(), s.idleCutoff(now)).Scan(&userID, &authAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", time.Time{}, false, nil
	}
	if err != nil {
		return "", time.Time{}, false, err
	}
	return userID, authAt.Time, true, nil // the zero time when NULL
}

// SetPendingLink stores the pending link on the user's live session.
func (s *Sessions) SetPendingLink(ctx context.Context, tokenHash, userID, stateHash string, now, expires time.Time) (bool, error) {
	if !isUUID(userID) {
		return false, nil
	}
	res, err := s.db.ExecContext(ctx, `
UPDATE sessions SET link_state_hash = $3, link_expires_at = $4
WHERE token_hash = $1 AND user_id = $2 AND expires_at > $5 AND last_seen_at > $6`,
		tokenHash, userID, stateHash, expires.UTC(), now.UTC(), s.idleCutoff(now))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// TakePendingLink matches and clears the pending link in one statement, so
// of two concurrent callbacks with the same state one finds it gone.
func (s *Sessions) TakePendingLink(ctx context.Context, tokenHash, userID, stateHash string, now time.Time) (bool, error) {
	if !isUUID(userID) || stateHash == "" {
		return false, nil
	}
	res, err := s.db.ExecContext(ctx, `
UPDATE sessions SET link_state_hash = NULL, link_expires_at = NULL
WHERE token_hash = $1 AND user_id = $2 AND link_state_hash = $3 AND link_expires_at > $4
  AND expires_at > $4 AND last_seen_at > $5`,
		tokenHash, userID, stateHash, now.UTC(), s.idleCutoff(now))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (s *Sessions) Revoke(ctx context.Context, tokenHash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash=$1`, tokenHash)
	return err
}

func (s *Sessions) RevokeUser(ctx context.Context, userID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=$1`, userID)
	return err
}

// List returns the user's live sessions under Lookup's liveness rule.
func (s *Sessions) List(ctx context.Context, userID string, now time.Time) ([]app.SessionInfo, error) {
	if !isUUID(userID) {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT token_hash, client, created_at, last_seen_at FROM sessions
WHERE user_id = $1 AND expires_at > $2 AND last_seen_at > $3
ORDER BY last_seen_at DESC, created_at DESC, token_hash LIMIT $4`,
		userID, now.UTC(), s.idleCutoff(now), app.SessionListMax)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }() // read errors surface through rows.Err
	var out []app.SessionInfo
	for rows.Next() {
		var i app.SessionInfo
		if err := rows.Scan(&i.TokenHash, &i.Client, &i.CreatedAt, &i.LastSeenAt); err != nil {
			return nil, err
		}
		i.CreatedAt, i.LastSeenAt = i.CreatedAt.UTC(), i.LastSeenAt.UTC()
		out = append(out, i)
	}
	return out, rows.Err()
}

// SetClient labels a session; an unknown hash updates nothing.
func (s *Sessions) SetClient(ctx context.Context, tokenHash, client string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sessions SET client = $2 WHERE token_hash = $1`, tokenHash, client)
	return err
}

// RevokeOwned deletes the session only where it is the user's.
func (s *Sessions) RevokeOwned(ctx context.Context, userID, tokenHash string) (bool, error) {
	if !isUUID(userID) {
		return false, nil
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = $1 AND user_id = $2`, tokenHash, userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// RevokeOthers deletes the user's sessions except keepHash, and only while
// keepHash is a session of that user as this statement sees it (two of them
// running concurrently do not see each other's deletions).
func (s *Sessions) RevokeOthers(ctx context.Context, userID, keepHash string) (int, error) {
	if !isUUID(userID) {
		return 0, nil
	}
	res, err := s.db.ExecContext(ctx, `
DELETE FROM sessions WHERE user_id = $1 AND token_hash <> $2
  AND EXISTS (SELECT 1 FROM sessions k WHERE k.token_hash = $2 AND k.user_id = $1)`, userID, keepHash)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}
