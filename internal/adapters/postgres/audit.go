package postgres

import (
	"context"
	"database/sql"

	"github.com/johnnycube/archivist/internal/app"
)

// Audit is a PostgreSQL app.AuditLog over audit_events (migration 0028).
type Audit struct{ db *sql.DB }

// NewAudit wraps a pool as the audit log.
func NewAudit(db *sql.DB) Audit { return Audit{db: db} }

var _ app.AuditLog = Audit{}

// Record inserts the entry and prunes the user's entries beyond
// app.AuditKeep in the same statement. The insert goes through a SELECT on
// users, so an entry for a user that is gone inserts nothing instead of
// failing on the foreign key.
func (p Audit) Record(ctx context.Context, e app.AuditEntry) error {
	if !isUUID(e.UserID) {
		return nil
	}
	_, err := p.db.ExecContext(ctx, `
WITH added AS (
  INSERT INTO audit_events (user_id, at, action, detail, ip, client)
  SELECT id, $2, $3, $4, $5, $6 FROM users WHERE id = $1
  RETURNING seq
)
DELETE FROM audit_events WHERE user_id = $1 AND seq IN (
  SELECT seq FROM audit_events WHERE user_id = $1
  ORDER BY at DESC, seq DESC OFFSET $7 - (SELECT count(*) FROM added)
)`, e.UserID, e.At.UTC(), e.Action, e.Detail, e.IP, e.Client, app.AuditKeep)
	return err
}

// List returns the user's newest entries.
func (p Audit) List(ctx context.Context, userID string, limit int) ([]app.AuditEntry, error) {
	if !isUUID(userID) {
		return nil, nil
	}
	if limit <= 0 || limit > app.AuditListMax {
		limit = app.AuditListMax
	}
	rows, err := p.db.QueryContext(ctx, `
SELECT at, action, detail, ip, client FROM audit_events
WHERE user_id = $1 ORDER BY at DESC, seq DESC LIMIT $2`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }() // read errors surface through rows.Err
	var out []app.AuditEntry
	for rows.Next() {
		e := app.AuditEntry{UserID: userID}
		if err := rows.Scan(&e.At, &e.Action, &e.Detail, &e.IP, &e.Client); err != nil {
			return nil, err
		}
		e.At = e.At.UTC()
		out = append(out, e)
	}
	return out, rows.Err()
}
