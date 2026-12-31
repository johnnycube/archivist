package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/johnnycube/archivist/internal/app"
	"github.com/johnnycube/archivist/internal/domain"

	"github.com/lib/pq"
)

// Users is a PostgreSQL app.Users.
type Users struct{ db *sql.DB }

func NewUsers(db *sql.DB) Users { return Users{db: db} }

var _ app.Users = Users{}

func (p Users) Create(ctx context.Context, email, hash string) (domain.User, error) {
	email = domain.NormalizeEmail(email)
	var id string
	err := p.db.QueryRowContext(ctx,
		`INSERT INTO users (email, password_hash) VALUES ($1,$2) RETURNING id`, email, hash).Scan(&id)
	if err != nil {
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code.Name() == "unique_violation" {
			return domain.User{}, app.ErrEmailTaken
		}
		return domain.User{}, err
	}
	return domain.User{ID: id, Email: email, PasswordHash: hash}, nil
}

func (p Users) ByEmail(ctx context.Context, email string) (domain.User, bool, error) {
	return p.scan(ctx, `SELECT id, email, password_hash, email_verified FROM users WHERE email=$1`, domain.NormalizeEmail(email))
}

func (p Users) ByID(ctx context.Context, id string) (domain.User, bool, error) {
	if !isUUID(id) {
		return domain.User{}, false, nil
	}
	return p.scan(ctx, `SELECT id, email, password_hash, email_verified FROM users WHERE id=$1`, id)
}

// UpgradeHash swaps the hash from → to in one statement (see app.Users).
func (p Users) UpgradeHash(ctx context.Context, id, from, to string) (bool, error) {
	if !isUUID(id) {
		return false, nil
	}
	res, err := p.db.ExecContext(ctx, `UPDATE users SET password_hash=$3 WHERE id=$1 AND password_hash=$2`, id, from, to)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// PasswordHash reads the hash FOR SHARE: that waits for a ReplacePassword in
// flight (its UPDATE holds the row) and then reads what it committed. A plain
// SELECT would return the old hash until the commit — and a login's session,
// inserted after the replacement's DELETE looked, would pass its re-check and
// outlive the change. (FOR SHARE does not conflict with the KEY SHARE locks
// that inserts referencing the user take.)
func (p Users) PasswordHash(ctx context.Context, id string) (string, bool, error) {
	if !isUUID(id) {
		return "", false, nil
	}
	var hash string
	err := p.db.QueryRowContext(ctx, `SELECT password_hash FROM users WHERE id=$1 FOR SHARE`, id).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return hash, err == nil, err
}

// ReplacePassword stores the hash and ends the user's sessions in one
// transaction: both or neither. A session inserted while it runs is not
// seen by the DELETE (the row lock an insert's foreign key takes does not
// conflict with this UPDATE); PasswordHash is what the login that inserted
// it reads next, and that waits for this transaction.
//
// The UPDATE comes first, and inside the transaction: its row lock is what
// PasswordHash waits for. DELETE first, or no transaction, reopens the race.
func (p Users) ReplacePassword(ctx context.Context, id, hash string) error {
	_, err := p.replacePassword(ctx, id, nil, hash)
	return err
}

// ReplacePasswordFrom is ReplacePassword if the hash still is from.
func (p Users) ReplacePasswordFrom(ctx context.Context, id, from, to string) (bool, error) {
	return p.replacePassword(ctx, id, &from, to)
}

func (p Users) replacePassword(ctx context.Context, id string, from *string, to string) (bool, error) {
	if !isUUID(id) {
		return false, nil
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	// from NULL = whatever the hash is.
	res, err := tx.ExecContext(ctx,
		`UPDATE users SET password_hash=$2 WHERE id=$1 AND ($3::text IS NULL OR password_hash=$3)`,
		id, to, sql.NullString{String: deref(from), Valid: from != nil})
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=$1`, id); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// Delete removes the user; accounts, events, jobs, and sessions cascade via
// their foreign keys (see migrations).
func (p Users) Delete(ctx context.Context, id string) error {
	if !isUUID(id) {
		return nil
	}
	_, err := p.db.ExecContext(ctx, `DELETE FROM users WHERE id=$1`, id)
	return err
}

// DeleteIdle locks the user's row first. Whatever queues a job of theirs locks
// it too (CreateWithin, Requeue; Recover only what is active already), so what the check finds holds until the end.
func (p Users) DeleteIdle(ctx context.Context, id string, lastClaim int64) error {
	if !isUUID(id) {
		return nil
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	var claim int64
	err = tx.QueryRowContext(ctx, `SELECT coalesce(last_import_claim, 0) FROM users WHERE id=$1 FOR UPDATE`, id).Scan(&claim)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	// A statement of its own: it sees what was committed while the lock was waited for.
	var active bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM import_jobs WHERE user_id=$1 AND status IN ('queued','running'))`, id).Scan(&active); err != nil {
		return err
	}
	if active || claim != lastClaim {
		return app.ErrJobBusy
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM users WHERE id=$1`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// ByIdentity finds the user an external identity is linked to.
func (p Users) ByIdentity(ctx context.Context, provider, subject string) (domain.User, bool, error) {
	var u domain.User
	err := p.db.QueryRowContext(ctx, `
SELECT u.id, u.email, u.password_hash, u.email_verified FROM user_identities i JOIN users u ON u.id = i.user_id
WHERE i.provider = $1 AND i.subject = $2`, provider, subject).Scan(&u.ID, &u.Email, &u.PasswordHash, &u.EmailVerified)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.User{}, false, nil
	}
	if err != nil {
		return domain.User{}, false, err
	}
	return u, true, nil
}

// LinkIdentity is one statement on the primary key (provider, subject): the
// conflict arm updates only when the row already belongs to this user, so a
// missing RETURNING row means the identity is somebody else's.
func (p Users) LinkIdentity(ctx context.Context, userID, provider, subject, email string) error {
	if !isUUID(userID) {
		return fmt.Errorf("link identity to user %q: %w", userID, app.ErrNotFound)
	}
	var owner string
	err := p.db.QueryRowContext(ctx, `
INSERT INTO user_identities (provider, subject, user_id, email) VALUES ($1, $2, $3, NULLIF($4, ''))
ON CONFLICT (provider, subject) DO UPDATE SET email = EXCLUDED.email
WHERE user_identities.user_id = EXCLUDED.user_id
RETURNING user_id`, provider, subject, userID, email).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return app.ErrIdentityTaken
	}
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && pqErr.Code.Name() == "foreign_key_violation" {
		return fmt.Errorf("link identity to user %q: %w", userID, app.ErrNotFound)
	}
	return err
}

// LinkedProviders lists the providers the user has an identity at.
func (p Users) LinkedProviders(ctx context.Context, userID string) ([]string, error) {
	out := []string{}
	if !isUUID(userID) {
		return out, nil
	}
	rows, err := p.db.QueryContext(ctx,
		`SELECT DISTINCT provider FROM user_identities WHERE user_id = $1 ORDER BY provider`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }() // read errors surface through rows.Err
	for rows.Next() {
		var provider string
		if err := rows.Scan(&provider); err != nil {
			return nil, err
		}
		out = append(out, provider)
	}
	return out, rows.Err()
}

// Identities lists the user's external identities.
func (p Users) Identities(ctx context.Context, userID string) ([]domain.Identity, error) {
	out := []domain.Identity{}
	if !isUUID(userID) {
		return out, nil
	}
	rows, err := p.db.QueryContext(ctx, `
SELECT provider, subject, COALESCE(email, ''), created_at FROM user_identities
WHERE user_id = $1 ORDER BY provider, created_at, subject`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }() // read errors surface through rows.Err
	for rows.Next() {
		var i domain.Identity
		if err := rows.Scan(&i.Provider, &i.Subject, &i.Email, &i.LinkedAt); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// UnlinkIdentity locks the user's row for the transaction, so the "another
// login remains" check and the removal cannot interleave with a concurrent
// removal for the same user.
func (p Users) UnlinkIdentity(ctx context.Context, userID, provider, subject string, usable []string) (bool, error) {
	if !isUUID(userID) {
		return false, nil
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }() // a no-op after Commit
	var hash string
	err = tx.QueryRowContext(ctx, `SELECT password_hash FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var own bool
	if err := tx.QueryRowContext(ctx, `
SELECT EXISTS (SELECT 1 FROM user_identities WHERE user_id = $1 AND provider = $2 AND subject = $3)`,
		userID, provider, subject).Scan(&own); err != nil {
		return false, err
	}
	if !own {
		return false, nil
	}
	if hash == "" {
		var others int
		if err := tx.QueryRowContext(ctx, `
SELECT count(*) FROM user_identities
WHERE user_id = $1 AND provider = ANY($4) AND NOT (provider = $2 AND subject = $3)`,
			userID, provider, subject, pq.Array(usable)).Scan(&others); err != nil {
			return false, err
		}
		if others == 0 {
			return false, app.ErrLastLogin
		}
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM user_identities WHERE user_id = $1 AND provider = $2 AND subject = $3`,
		userID, provider, subject); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// List returns every user, ordered by email.
func (p Users) List(ctx context.Context) ([]domain.User, error) {
	rows, err := p.db.QueryContext(ctx, `SELECT id, email, password_hash, email_verified FROM users ORDER BY email`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }() // read errors surface through rows.Err
	out := []domain.User{}
	for rows.Next() {
		var u domain.User
		if err := rows.Scan(&u.ID, &u.Email, &u.PasswordHash, &u.EmailVerified); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// MarkEmailVerified records that a provider vouched for the user's email.
func (p Users) MarkEmailVerified(ctx context.Context, id string) error {
	if !isUUID(id) {
		return nil
	}
	_, err := p.db.ExecContext(ctx, `UPDATE users SET email_verified = true WHERE id = $1`, id)
	return err
}

func (p Users) scan(ctx context.Context, q, arg string) (domain.User, bool, error) {
	var u domain.User
	err := p.db.QueryRowContext(ctx, q, arg).Scan(&u.ID, &u.Email, &u.PasswordHash, &u.EmailVerified)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.User{}, false, nil
	}
	if err != nil {
		return domain.User{}, false, err
	}
	return u, true, nil
}

// Accounts is a PostgreSQL app.Accounts.
type Accounts struct{ db *sql.DB }

func NewAccounts(db *sql.DB) Accounts { return Accounts{db: db} }

var _ app.Accounts = Accounts{}

// Ensure is one statement on the unique index accounts_user_source_label_key
// (migration 0007), so concurrent callers all get the same account. The
// conflict arm is a no-op UPDATE rather than DO NOTHING on purpose: DO NOTHING
// returns no row for the loser, and a follow-up SELECT in the same statement
// cannot see a row a concurrent transaction has just committed (it runs on the
// statement's snapshot). DO UPDATE waits for the winner and returns its row.
func (p Accounts) Ensure(ctx context.Context, userID, source, label string) (string, error) {
	if label == "" {
		label = "default"
	}
	var id string
	err := p.db.QueryRowContext(ctx, `
INSERT INTO accounts (user_id, source_id, label) VALUES ($1,$2,$3)
ON CONFLICT (user_id, source_id, label) DO UPDATE SET label = EXCLUDED.label
RETURNING id`, userID, source, label).Scan(&id)
	return id, err
}

// Rename is one transaction. It locks the user's connections of the source
// in id order (two renames that swap labels queue up instead of deadlocking),
// then the jobs that went into this one: a requeue or a claim of one of them
// waits for the commit (Claim skips a locked row) and then reads the new
// label. Only the jobs it locked are relabelled - a job enqueued meanwhile
// was not seen, keeps the old label in its row and in its worker alike, and
// is an import under the old label made after the rename.
//
// The locks are FOR NO KEY UPDATE: a running import's batch holds FOR KEY
// SHARE on its job and on the connection (the events' foreign keys), in an
// order of its own, and must neither wait for a rename nor deadlock with it.
// The rename then sees the job running and answers ErrJobBusy. The label's
// UPDATE takes the stronger lock only once no job of the connection is
// active, when nothing writes events into it.
func (p Accounts) Rename(ctx context.Context, userID, accountID, label string) (bool, error) {
	if !isUUID(userID) || !isUUID(accountID) {
		return false, nil
	}
	tx, err := beginForUser(ctx, p.db, userID)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }() // a no-op after Commit
	source, old, found, taken, err := lockSourceAccounts(ctx, tx, userID, accountID, label)
	switch {
	case err != nil || !found:
		return false, err
	case old == label:
		return true, nil
	case taken:
		return false, app.ErrLabelTaken
	}
	jobs, busy, err := lockAccountJobs(ctx, tx, userID, source, old)
	if err != nil {
		return false, err
	}
	if busy {
		return false, app.ErrJobBusy
	}
	if _, err := tx.ExecContext(ctx, `UPDATE accounts SET label = $1 WHERE id = $2 AND user_id = $3`, label, accountID, userID); err != nil {
		// An Ensure of the label that committed since the lock was taken.
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" {
			return false, app.ErrLabelTaken
		}
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE import_jobs SET label = $1 WHERE id = ANY($2::uuid[]) AND user_id = $3`,
		label, pq.Array(jobs), userID); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// lockSourceAccounts locks the user's connections of the source accountID
// belongs to and reports that one's source and label (found = it is the
// user's) and whether another of them has the label wanted.
func lockSourceAccounts(ctx context.Context, tx *sql.Tx, userID, accountID, want string) (source, label string, found, taken bool, err error) {
	rows, err := tx.QueryContext(ctx, `
SELECT id, source_id, label FROM accounts
WHERE user_id = $1 AND source_id = (SELECT source_id FROM accounts WHERE id = $2 AND user_id = $1)
ORDER BY id FOR NO KEY UPDATE`, userID, accountID)
	if err != nil {
		return "", "", false, false, err
	}
	defer func() { _ = rows.Close() }() // read errors surface through rows.Err
	for rows.Next() {
		var id, src, l string
		if err := rows.Scan(&id, &src, &l); err != nil {
			return "", "", false, false, err
		}
		if id == accountID {
			source, label, found = src, l, true
		} else if l == want {
			taken = true
		}
	}
	return source, label, found, taken, rows.Err()
}

// lockAccountJobs locks the user's import jobs of a source under a label (none
// means "default", as in Ensure); it returns their ids and whether one is
// queued or running.
func lockAccountJobs(ctx context.Context, tx *sql.Tx, userID, source, label string) (ids []string, busy bool, err error) {
	rows, err := tx.QueryContext(ctx, `
SELECT id, status FROM import_jobs
WHERE user_id = $1 AND source = $2 AND COALESCE(NULLIF(label, ''), 'default') = $3
ORDER BY id FOR NO KEY UPDATE`, userID, source, label)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = rows.Close() }() // read errors surface through rows.Err
	for rows.Next() {
		var id, status string
		if err := rows.Scan(&id, &status); err != nil {
			return nil, false, err
		}
		ids = append(ids, id)
		if s := domain.JobStatus(status); s == domain.JobQueued || s == domain.JobRunning {
			busy = true
		}
	}
	return ids, busy, rows.Err()
}

// List returns the user's connections with their event counts. The count is
// an index-only scan per account (events_upsert_key leads with user_id,
// account_id).
func (p Accounts) List(ctx context.Context, userID string) ([]app.SourceAccount, error) {
	if !isUUID(userID) {
		return nil, nil
	}
	rows, err := p.db.QueryContext(ctx, `
SELECT a.id, a.source_id, a.label, a.created_at,
       (SELECT count(*) FROM events e WHERE e.user_id = a.user_id AND e.account_id = a.id)
FROM accounts a WHERE a.user_id = $1 ORDER BY a.source_id, a.label`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }() // read errors surface through rows.Err
	var out []app.SourceAccount
	for rows.Next() {
		var a app.SourceAccount
		if err := rows.Scan(&a.ID, &a.Source, &a.Label, &a.CreatedAt, &a.Events); err != nil {
			return nil, err
		}
		a.CreatedAt = a.CreatedAt.UTC()
		out = append(out, a)
	}
	return out, rows.Err()
}
