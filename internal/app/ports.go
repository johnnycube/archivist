// Package app is the application layer of the hexagon: it defines the driven
// ports (interfaces the outside world must satisfy) and the use cases that
// orchestrate the domain. It depends on the domain only — never on any adapter,
// database, or transport. Adapters depend inward on these interfaces.
package app

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/johnnycube/archivist/internal/domain"
)

// ErrEmailTaken is returned by Users.Create when the email already exists.
var ErrEmailTaken = errors.New("email already registered")

// ErrIdentityTaken is returned by Users.LinkIdentity when the identity is
// linked to a different user.
var ErrIdentityTaken = errors.New("identity already linked to another account")

// ErrLastLogin is returned by Users.UnlinkIdentity when the identity is the
// only way left to log in to the account.
var ErrLastLogin = errors.New("this is the account's only login")

// ErrNotFound is returned by use cases when the entity does not exist for that
// user. Ports keep reporting absence as (…, false, nil); use cases translate.
var ErrNotFound = errors.New("not found")

// ErrJobFinished is returned when a finished import job is asked to cancel.
var ErrJobFinished = errors.New("import has already finished")

// ErrJobBusy is returned when an import job is queued or running and so cannot
// be reprocessed or deleted right now (or, for account deletion, while any of
// the user's imports is).
var ErrJobBusy = errors.New("import is queued or running")

// ErrInsufficientStorage is returned by Staging.CheckSpace when the staging
// area cannot take an upload of the declared size, and by a Blobs adapter
// whose disk is (nearly) full.
var ErrInsufficientStorage = errors.New("not enough free disk space")

// Query describes a timeline request. Filters are ANDed; empty filters match
// everything. Pagination is keyset via Cursor (see Cursor / DecodeCursor).
//
//   - From/To bound OccurredAt inclusively; as soon as either is set, undated
//     events are excluded.
//   - Search is word search over title and body: every whitespace-separated
//     term must occur as a whole word, case-insensitively. A search without
//     any word in it matches nothing.
//   - Limit follows ClampLimit. TimelineService normalizes the query
//     (Query.Normalize) before a repository sees it.
//   - Loc is the VIEWER'S time zone: the zone every day boundary of this query
//     is drawn in — the histogram's buckets (HistogramBucket.Day) and the
//     collapse rule's "same day" (CollapseRule.Continues). nil means UTC, which
//     is what a request without a zone gets, so a query that names none behaves
//     exactly as it did before zones existed. From/To are absolute instants and
//     do not depend on it; a transport that accepts a date-only bound resolves
//     it in this zone before filling them in.
//
// Loc must be a location time.LoadLocation can produce (an IANA name such as
// "Europe/Berlin", or time.UTC): a store may hand its name to a database, which
// only knows the IANA zones. A time.FixedZone is not portable across stores.
type Query struct {
	UserID  string
	Sources []string
	// Accounts narrows to the events of these connections (ids as
	// Accounts.List gives them). Only the user's own ever match; an id that
	// is nobody's, or not an id at all, matches nothing.
	Accounts   []string
	Categories []string
	Types      []string
	Search     string
	// Favourites narrows to the events the user marked as favourite.
	Favourites bool
	// Tags narrows to the events the user gave at least one of these tags
	// (normalized: NormalizeTags).
	Tags []string
	// ThreadOf asks for the conversation the event with this id is part of.
	// It is for the callers of TimelineService, which resolves it to Thread;
	// stores do not read it.
	ThreadOf string
	// Thread narrows to one conversation: the events of that connection and
	// source with exactly that thread id. Like every filter it only ever
	// matches the query's user's events; a key whose account is not an id,
	// or whose thread id is empty, matches nothing.
	Thread *ThreadKey
	From   time.Time
	To     time.Time
	Limit  int
	Cursor string
	Loc    *time.Location
	// SkipSummary spares the store the Total and Facets of the whole filtered
	// set (a count and three GROUP BYs over it): a page after the first does
	// not need them again. Page.Total is then 0 and the facets empty.
	SkipSummary bool
}

// EmptyFacets are the facets of a query that skipped its summary.
func EmptyFacets() Facets {
	return Facets{Sources: []FacetCount{}, Categories: []FacetCount{}, Types: []FacetCount{}}
}

// Zone is the query's time zone, UTC when it names none. Every day boundary an
// adapter draws goes through this, so "no zone" means UTC in one place only.
func (q Query) Zone() *time.Location { return Zone(q.Loc) }

// Zone returns loc, or UTC when loc is nil.
func Zone(loc *time.Location) *time.Location {
	if loc == nil {
		return time.UTC
	}
	return loc
}

// FacetCount is one value of a facet with its count.
type FacetCount struct {
	Value string
	Count int
}

// Facets are counts for the primary filter dimensions over the filtered set.
type Facets struct {
	Sources    []FacetCount
	Categories []FacetCount
	Types      []FacetCount
}

// Page is one keyset page of the timeline.
type Page struct {
	Events     []domain.StoredEvent
	NextCursor string
	Facets     Facets
	Total      int
}

// --- driven ports (implemented by adapters) ---

// HistogramBucket is one day of the archive: event counts per key — per source
// (Histogram) or per category (HistogramByCategory). The day is the calendar
// day in the query's zone (Query.Loc, UTC when unset), so the buckets describe
// the same days the viewer sees on the timeline. Clients aggregate days into
// months/years as needed. Undated events are excluded.
type HistogramBucket struct {
	Day    string // YYYY-MM-DD in the query's zone
	Counts map[string]int
}

// ImportRun is the provenance SaveBatch records: the import job that writes
// the events and the one run of it (a first import or a reprocess) that does.
// Both may be empty (events owned by no import, e.g. seeded ones).
type ImportRun struct {
	JobID string
	RunID string
}

// EventRepository persists and queries Events per user. Save upserts on
// (user_id, account_id, source_id, external_id) — re-importing the same
// archive is idempotent, and two accounts of one source never share an event
// (ADR 0015); the returned bool is true when the event was archived for the
// first time and false when an existing event was refreshed.
//
// SaveBatch is the bulk form used by imports: same upsert semantics, one round
// trip per batch, attributing every event to run.JobID (the last import to
// write an event owns it) and stamping it with run.RunID. It returns how many
// events were new. DeleteByImport removes the events an import owns.
// SweepImport removes the events an import owns that its run run.RunID did
// not write — what a reprocess with an improved provider no longer derives
// from the archive; it does nothing for an empty RunID. Save is the non-import
// form (seeding, tools): the event it writes is owned by no import afterwards.
//
// Timeline orders by (occurred_at desc, id desc) with undated events last and
// issues/accepts cursors in the application's encoding (CursorAfter /
// DecodeCursor); a cursor that does not decode yields ErrBadCursor. Total and
// Facets describe the whole filtered set, not the page — unless q.SkipSummary,
// which leaves Total 0 and the facets empty. Facets, Events and the Histogram
// result are never nil.
//
// Collapsed is the same timeline (same filters, same order, same cursors) with
// runs of repetitive events folded into clusters as CollapseRule defines
// (collapse.go): q.Limit counts items, the cursor continues after the last
// event of the last item, and a store examines at most CollapseWindow events
// per page. Items, Facets and every Cluster.SampleTitles are never nil.
//
// Histogram counts dated events per UTC day and source; HistogramByCategory
// the same per category.
type EventRepository interface {
	Save(ctx context.Context, userID, accountID string, ev domain.Event) (domain.StoredEvent, bool, error)
	SaveBatch(ctx context.Context, userID, accountID string, run ImportRun, evs []domain.Event) (created int, err error)
	DeleteByImport(ctx context.Context, userID, importJobID string) (deleted int, err error)
	SweepImport(ctx context.Context, userID string, run ImportRun) (deleted int, err error)
	Timeline(ctx context.Context, q Query) (Page, error)
	Collapsed(ctx context.Context, q Query, rule CollapseRule) (CollapsedPage, error)
	Histogram(ctx context.Context, q Query) ([]HistogramBucket, error)
	HistogramByCategory(ctx context.Context, q Query) ([]HistogramBucket, error)
	Get(ctx context.Context, userID, id string) (domain.StoredEvent, bool, error)
}

// Users persists user accounts. Emails are identified by
// domain.NormalizeEmail: Create stores the normalized form and refuses a second
// account for it with ErrEmailTaken; ByEmail looks up case-insensitively.
// Delete of an unknown id is a no-op. Delete removes the
// user and everything they own in the sibling ports of the same store: events,
// accounts, import jobs and sessions (PostgreSQL: ON DELETE CASCADE; memory:
// memory.Store wires the adapters together). porttest.RunUserDeletion checks it.
//
// DeleteIdle is Delete for an account whose files have been deleted. It refuses
// with ErrJobBusy, and changes nothing, if one of the user's jobs is queued or
// running, or if their Jobs.LastClaim is not the one given, which the caller
// read before it began with the files: a run in between has stored some again.
// The check and the deletion are one atomic step: no job of the user is queued
// or claimed between them, and none after. A user who is gone already is no
// error, whatever the claim.
//
// The password has these operations, and their contracts are what keeps a
// password change from being undone or outlived:
//
//   - ReplacePassword is what a password CHANGE uses: it stores the hash and,
//     in the same atomic step, ends every session of the user (PostgreSQL: one
//     transaction; memory: again through memory.Store) — a change that failed
//     half-way must not leave the sessions of whoever knew the old password
//     alive beside the new one. porttest.RunPasswordReplacement checks it.
//     It is unconditional: the operator's reset. ReplacePasswordFrom is the
//     same step for a change its owner confirmed, done only if the user's
//     hash still is from — the one the confirmation was checked against —
//     and reporting whether it was: a change confirmed with a password that
//     was replaced meanwhile must not replace the newer one.
//   - UpgradeHash is for re-hashing the SAME password with stronger parameters
//     on login. It stores to only if the user's hash still is from (compare
//     and swap) and reports whether it did: a login that verified a password
//     which was replaced meanwhile must not write that old password back. It
//     ends no session.
//   - PasswordHash reads the user's current hash and is linearizable with
//     ReplacePassword: it does not return while a replacement is in flight,
//     and then returns the new hash. A login reads it AFTER creating its
//     session: either the replacement had not begun (then it ends that
//     session), or the login sees the new hash and gives the session up.
//     ByID makes no such promise.
//
// All of them are no-ops (false, where they report) for an unknown id.
type Users interface {
	Create(ctx context.Context, email, passwordHash string) (domain.User, error)
	ByEmail(ctx context.Context, email string) (domain.User, bool, error)
	ByID(ctx context.Context, id string) (domain.User, bool, error)
	ReplacePassword(ctx context.Context, id, passwordHash string) error
	ReplacePasswordFrom(ctx context.Context, id, from, to string) (replaced bool, err error)
	UpgradeHash(ctx context.Context, id, from, to string) (swapped bool, err error)
	PasswordHash(ctx context.Context, id string) (hash string, ok bool, err error)
	Delete(ctx context.Context, id string) error
	DeleteIdle(ctx context.Context, id string, lastClaim int64) error
	// ByIdentity finds the user an external identity (an OIDC provider's id
	// and its subject claim) is linked to.
	ByIdentity(ctx context.Context, provider, subject string) (domain.User, bool, error)
	// LinkIdentity attaches (provider, subject) to the user; email is the
	// address the provider reported ("" = none), kept for the record. Linking
	// the same identity to the same user again is a no-op; to another user it
	// fails with ErrIdentityTaken; to an unknown user with ErrNotFound. A
	// user's identities go with the user on Delete.
	LinkIdentity(ctx context.Context, userID, provider, subject, email string) error
	// LinkedProviders lists the provider ids the user has an identity at,
	// sorted, each once; never nil.
	LinkedProviders(ctx context.Context, userID string) ([]string, error)
	// Identities lists the user's external identities, ordered by provider,
	// then by when they were linked, then by subject; never nil.
	Identities(ctx context.Context, userID string) ([]domain.Identity, error)
	// UnlinkIdentity removes (provider, subject) from the user and reports
	// whether it was the user's: somebody else's identity, or none, is
	// (false, nil) and nothing changes. A user must keep a way to log in, so
	// the removal is refused with ErrLastLogin when the user has no password
	// and no OTHER identity at one of the usable providers would remain. The
	// check and the removal are one atomic step: of two concurrent removals
	// of a password-less user's last two identities, one is refused.
	UnlinkIdentity(ctx context.Context, userID, provider, subject string, usable []string) (bool, error)
	// MarkEmailVerified records that an identity provider vouched for the
	// user's email (domain.User.EmailVerified). Unknown ids are a no-op.
	MarkEmailVerified(ctx context.Context, id string) error
	// List returns every user, ordered by email; never nil. For the operator
	// (AdminService), not for any request path.
	List(ctx context.Context) ([]domain.User, error)
}

// Accounts provisions per-source connections and returns their id. There is
// exactly one account per (user, source, label) — an empty label means
// "default" — also when many callers Ensure the same one concurrently: all of
// them get the same id.
//
// List returns userID's connections, ordered by source, then label, each
// with the number of events it holds right now; never another user's.
//
// Rename gives userID's connection accountID another label; ok is false when
// the user has no such connection (an id that is no id included). The import
// jobs that went into it are relabelled in the same step: a job finds its
// connection by (source, label), so a job left behind would open a second
// connection under the old label the next time it is reprocessed. For the
// same reason Rename answers ErrJobBusy, and changes nothing, while one of
// those jobs is queued or running. A job enqueued while a rename is under
// way is either seen by it (ErrJobBusy) or keeps the old label and opens a
// connection of its own, like an import made after the rename. A label that
// only a waiting job names, and no connection yet, is free: that job then
// goes into the renamed connection. The label
// another connection of the same source has is ErrLabelTaken (also when a
// job is active); the label it has already is a success. The caller passes
// a label that passed NormalizeLabel.
type Accounts interface {
	Ensure(ctx context.Context, userID, source, label string) (accountID string, err error)
	List(ctx context.Context, userID string) ([]SourceAccount, error)
	Rename(ctx context.Context, userID, accountID, label string) (ok bool, err error)
}

// ErrLabelTaken is returned by Accounts.Rename when another connection of the
// same source carries the label already.
var ErrLabelTaken = errors.New("another connection of this source has that label")

// SourceAccount is one connection of a user: the account at a source whose
// exports were imported under one label.
type SourceAccount struct {
	ID        string
	Source    string
	Label     string
	CreatedAt time.Time
	// Events is how many events the connection holds.
	Events int
}

// PasswordHasher hashes and verifies passwords. NeedsRehash reports whether a
// stored hash was made with an outdated algorithm or parameters; a login then
// replaces it while the plaintext is at hand.
type PasswordHasher interface {
	Hash(password string) (string, error)
	Verify(encoded, password string) bool
	NeedsRehash(encoded string) bool
}

// Sessions is the revocable server-side session store. It only ever sees token
// HASHES: AuthService generates the opaque token, hands the client the token
// and the store its hash, so a leaked store does not leak live sessions.
// Logging out (or a password change) actually invalidates a session, unlike a
// stateless signed token.
//
// Time is passed in (the application's clock), never read by the store: a
// session created at now lives for the store's configured TTL, and Lookup
// reports ok only while now is before its expiry. Revoke of an unknown hash
// and RevokeUser of a user without sessions are no-ops.
//
// Idle timeout: a store configured with an idle TTL (> 0) also ends a session
// that no Lookup has used for that long, whatever its absolute expiry. A
// successful Lookup counts as use, but is written through at most once per
// SessionTouchInterval per session, so authenticating a request is normally a
// read. (The recorded "last seen" may therefore lag by up to that interval;
// the idle TTL must be well above it.)
//
// CreateReplacing is Create plus, in the same atomic step, the revocation of
// previousHash — but only if that session belongs to userID. A previous hash
// that is empty, unknown or somebody else's is left alone. It is what a login
// from a browser that already holds a session uses. authAt is when the
// session's holder proved who they are (a password just checked: now; a
// provider login: the time the provider reports for it); the zero time means
// unknown. Create is CreateReplacing with no previous session and authAt = now.
//
// AuthenticatedAt returns a live session's owner and its authAt (zero when
// unknown); ok is false exactly when Lookup's would be. It does not count as
// use.
//
// A session can hold ONE pending link: the hash of the state of a "link a
// provider login" attempt its holder confirmed, valid until expires.
// SetPendingLink stores it (replacing an earlier one) on userID's live
// session and reports whether there was such a session. TakePendingLink
// reports whether userID's live session holds exactly stateHash, unexpired at
// now, and removes it in the same atomic step — so one attempt links at most
// once, also under concurrent callbacks. Any mismatch (another user's
// session, another or no state, expired, a dead session) is (false, nil) and
// leaves the pending link as it is. It goes with the session on Revoke.
//
// A user can see and end their own sessions. List returns userID's sessions
// that are live at now (Lookup's rule), most recently used first (then newest
// first, then by token hash, so the order is total), at most SessionListMax of
// them; it does not count as use.
// The token hashes it returns stay inside the application layer. SetClient
// labels a session with what its client called itself (at most
// SessionClientMax bytes of printable text, the caller's duty); an unknown
// hash is a no-op. RevokeOwned revokes tokenHash only if it is userID's and
// reports whether it removed a session; RevokeOthers revokes every session of
// userID except keepHash and reports how many, but only if keepHash IS a
// session of userID (else it revokes nothing: the caller's own session was
// ended meanwhile) — neither touches another user's sessions, whatever hash
// is passed.
type Sessions interface {
	Create(ctx context.Context, tokenHash, userID string, now time.Time) error
	CreateReplacing(ctx context.Context, tokenHash, userID, previousHash string, now, authAt time.Time) error
	Lookup(ctx context.Context, tokenHash string, now time.Time) (userID string, ok bool, err error)
	AuthenticatedAt(ctx context.Context, tokenHash string, now time.Time) (userID string, authAt time.Time, ok bool, err error)
	SetPendingLink(ctx context.Context, tokenHash, userID, stateHash string, now, expires time.Time) (ok bool, err error)
	TakePendingLink(ctx context.Context, tokenHash, userID, stateHash string, now time.Time) (ok bool, err error)
	Revoke(ctx context.Context, tokenHash string) error
	RevokeUser(ctx context.Context, userID string) error
	List(ctx context.Context, userID string, now time.Time) ([]SessionInfo, error)
	SetClient(ctx context.Context, tokenHash, client string) error
	RevokeOwned(ctx context.Context, userID, tokenHash string) (revoked bool, err error)
	RevokeOthers(ctx context.Context, userID, keepHash string) (revoked int, err error)
}

// SessionInfo is one live session as Sessions.List reports it.
type SessionInfo struct {
	TokenHash  string
	Client     string // see Sessions.SetClient; "" = unknown
	CreatedAt  time.Time
	LastSeenAt time.Time // may lag by SessionTouchInterval
}

// SessionListMax bounds Sessions.List.
const SessionListMax = 200

// SessionClientMax bounds a session's client label, in bytes.
const SessionClientMax = 256

// SecondFactors is the port to each user's second factor for the password
// login (ADR 0021): one TOTP secret and the recovery codes that stand in for
// it. Every method is scoped by userID; a user that does not exist has
// nothing and gets nothing. All of it goes with the user.
//
// A secret is pending from Begin until Confirm, and only a confirmed one
// counts (TOTPState.Confirmed). Begin stores secret as the pending one,
// replacing an earlier pending one; it changes nothing and reports false when
// the user has a confirmed secret, or does not exist. Confirm turns the
// pending secret into the confirmed one, with step as the last step used and
// recoveryHashes as its recovery codes, in one atomic step — only while the
// pending secret IS secret (false otherwise: replaced meanwhile, confirmed
// already, or none).
//
// UseStep records that a code of step was accepted, and reports whether it
// may be: only for a confirmed secret, and only when step is newer than every
// step used before — of two concurrent calls with one step, one gets true.
// UseRecoveryCode consumes the unused recovery code with that hash; a code
// works once, of two concurrent calls one gets true. ReplaceRecoveryCodes
// puts hashes in the place of all codes of a confirmed secret (false: there
// is none). Remove deletes secret and codes, pending or confirmed, and
// reports whether a confirmed secret was removed. Abandon deletes a pending
// secret only; a confirmed one, or none, is left as it is.
//
// Get returns the user's state; ok is false when there is neither a pending
// nor a confirmed secret.
//
// Reseal puts to in the place of the stored secret, pending or confirmed,
// while that IS from, and changes nothing else about the state (false: it is
// another one, or there is none). It exists for the adapter that keeps
// secrets encrypted in the store (ADR 0023) to change how one is stored.
type SecondFactors interface {
	Begin(ctx context.Context, userID, secret string, now time.Time) (ok bool, err error)
	Confirm(ctx context.Context, userID, secret string, step int64, recoveryHashes []string, now time.Time) (ok bool, err error)
	Get(ctx context.Context, userID string) (state TOTPState, ok bool, err error)
	UseStep(ctx context.Context, userID string, step int64) (ok bool, err error)
	UseRecoveryCode(ctx context.Context, userID, codeHash string, now time.Time) (ok bool, err error)
	ReplaceRecoveryCodes(ctx context.Context, userID string, hashes []string) (ok bool, err error)
	Remove(ctx context.Context, userID string) (wasConfirmed bool, err error)
	Abandon(ctx context.Context, userID string) error
	Reseal(ctx context.Context, userID, from, to string) (ok bool, err error)
}

// TOTPState is what SecondFactors knows about one user.
type TOTPState struct {
	// Secret is the shared secret, as the OneTimeCodes port made it.
	Secret string
	// Since is when Begin stored it.
	Since time.Time
	// Confirmed reports that the login asks for a code; ConfirmedAt is since when.
	Confirmed   bool
	ConfirmedAt time.Time
	// LastStep is the newest step a code was accepted for (0 = none).
	LastStep int64
	// RecoveryCodes is how many recovery codes are still unused.
	RecoveryCodes int
}

// OneTimeCodes is the port to the TOTP arithmetic (RFC 6238: HMAC-SHA-1, six
// digits; the step length is the use case's, TOTPStep). NewSecret returns a
// fresh random secret in the form authenticator apps take (base32, no
// padding). Code returns the code of secret for the given step — the same
// input always gives the same code; an error means the secret is not one of
// NewSecret's.
type OneTimeCodes interface {
	NewSecret() (string, error)
	Code(secret string, step int64) (string, error)
}

// AuditLog is the port to the record of security-relevant things that
// happened to an account (ADR 0020): its owner reads it to notice access that
// was not theirs.
//
// Record appends an entry for e.UserID and keeps the store bounded: the
// entry just recorded stays, and of the user's others the newest (by At, then
// by insertion) until there are AuditKeep in all. Concurrent Records for one
// user may leave an entry more for the moment; the next Record removes it. An
// entry for a user that does not exist is dropped without an error — the
// account may have been deleted meanwhile. List returns userID's entries,
// newest first, at most limit of them (limit <= 0 or > AuditListMax means
// AuditListMax); never another user's. The entries go with the user.
type AuditLog interface {
	Record(ctx context.Context, e AuditEntry) error
	List(ctx context.Context, userID string, limit int) ([]AuditEntry, error)
}

// AuditEntry is one recorded event. Action is one of the Audit* constants;
// Detail says which thing it concerned where that is not obvious (a
// provider's id); IP and Client are where the request came from, as the HTTP
// edge saw it ("" when there was no request, e.g. the operator's CLI).
type AuditEntry struct {
	UserID string
	At     time.Time
	Action string
	Detail string
	IP     string
	Client string
}

// AuditKeep is how many entries per user an AuditLog retains; AuditListMax is
// the most List returns.
const (
	AuditKeep    = 500
	AuditListMax = 100
)

// SessionTouchInterval is the least time between two "last seen" writes of one
// session (see Sessions).
const SessionTouchInterval = 5 * time.Minute

// AttemptRetention is how long an AttemptLimiter must remember a failure.
// Windows passed to Failures must not exceed it.
const AttemptRetention = time.Hour

// AttemptLimiter records FAILED attempts per opaque key in a sliding window —
// the shared state behind the login throttle, so it holds across processes and
// restarts. Keys are hashes made by the application (AuthService); no email or
// client address reaches a store.
//
//   - Failures counts the key's failures in (now-window, now] and returns the
//     time of the oldest one among them (zero when there is none), which is
//     when the window starts to free up.
//   - RecordFailure adds one failure at now. Stores prune on write: failures
//     older than AttemptRetention may be discarded (of any key).
//   - Reset forgets the key's failures; an unknown key is a no-op.
//
// Time is the caller's clock, never the store's.
type AttemptLimiter interface {
	Failures(ctx context.Context, key string, now time.Time, window time.Duration) (count int, oldest time.Time, err error)
	RecordFailure(ctx context.Context, key string, now time.Time) error
	Reset(ctx context.Context, key string) error
}

// Blobs stores ingested binary artifacts (original archives, extracted media),
// namespaced per user. The store is WRITE-ONCE: a Put to an existing key is a
// no-op — ingested artifacts are immutable and are never rewritten — and does
// not read r: what a Put reads is what it means to write, which the import
// worker holds against the user's storage limit. Open on a
// missing key returns an error satisfying errors.Is(err, fs.ErrNotExist).
// Delete is the one way an artifact goes away — an explicit user request to
// remove an import — and is a no-op for a missing key. DeleteUser removes
// everything stored for a user (account deletion); it is idempotent, so a user
// with no blobs is not an error.
type Blobs interface {
	Put(ctx context.Context, userID, key string, r io.Reader) error
	Open(ctx context.Context, userID, key string) (io.ReadCloser, error)
	Delete(ctx context.Context, userID, key string) error
	DeleteUser(ctx context.Context, userID string) error
}

// ArchivePart is one ZIP part of an export, opened for random access — what
// archive/zip needs (io.ReaderAt + size). Name is the ORIGINAL file name of the
// upload ("" if unknown); providers may need it (a WhatsApp iOS export carries
// the chat name nowhere else), so every Staging adapter has to supply it.
type ArchivePart interface {
	io.ReaderAt
	Size() int64
	Name() string
}

// StagedFile is an opened staged upload. Name is the ORIGINAL file name of the
// upload as recorded on the import job (sanitised by SanitizeUploadName; "" if
// the client gave none) — never the name or path it is staged under.
type StagedFile interface {
	ArchivePart
	io.Closer
	Name() string
}

// StagedRef describes one file in the staging area (Staging.List).
type StagedRef struct {
	Ref string
	// UserID owns the file ("" if the adapter cannot tell).
	UserID string
	// ModTime is when the file was last written to.
	ModTime time.Time
}

// Staging holds uploaded archive parts between the upload request and the
// worker that imports them. It must survive restarts (queued imports do). Refs
// are opaque, adapter-issued handles: they are stored on the job and never
// leave the server; no server path crosses this port.
//
//   - CheckSpace returns ErrInsufficientStorage when an upload of size bytes
//     (plus the adapter's safety margin) would not fit. size <= 0 checks the
//     margin only.
//   - Put streams r into a new staged file owned by userID.
//   - Open returns an error satisfying errors.Is(err, fs.ErrNotExist) once the
//     ref has been removed (or never existed). name is what the opened file
//     reports from Name(): staging does not store names, the import job does.
//   - Remove and RemoveUser are idempotent.
//   - List enumerates every staged file, in the ref form Put issues, for the
//     janitor (ImportService.SweepStaging). Files being written right now are
//     included; their ModTime is recent.
type Staging interface {
	CheckSpace(ctx context.Context, size int64) error
	Put(ctx context.Context, userID string, r io.Reader) (ref string, size int64, err error)
	Open(ctx context.Context, ref, name string) (StagedFile, error)
	List(ctx context.Context) ([]StagedRef, error)
	Remove(ctx context.Context, ref string) error
	RemoveUser(ctx context.Context, userID string) error
}

// ProviderCatalog lists the available sources. How a source is parsed is the
// archive engine's business; the application only needs to know which exist.
type ProviderCatalog interface {
	Descriptors() []domain.Descriptor
	Known(id string) bool
}

// ArchiveInput is one archive to parse: its ZIP part(s) and the sinks.
type ArchiveInput struct {
	// Parts are the opened parts of the export, imported as a single archive.
	Parts []ArchivePart
	// Emit receives each normalized Event.
	Emit func(domain.Event) error
	// PutBlob (optional) receives media members so attachments survive the
	// import: the member's archive path, the SHA-256 of its content (hex) and
	// the content.
	PutBlob func(path, sha256 string, size int64, r io.Reader) error
	// Progress (optional) reports uncompressed bytes consumed / in total. It
	// fires often; the receiver throttles.
	Progress func(doneBytes, totalBytes int64)
}

// ArchiveEngine parses an export archive of the source with the given id
// (one the ProviderCatalog knows).
type ArchiveEngine interface {
	Import(ctx context.Context, sourceID string, in ArchiveInput) (*domain.Coverage, error)
}

// JobDeletion is the outcome of Jobs.Delete.
type JobDeletion int

const (
	// JobNotFound: the user has no such job.
	JobNotFound JobDeletion = iota
	// JobBusy says that the job is running, or was changed meanwhile, and was left
	// untouched.
	JobBusy
	// JobDeleted: the job is gone.
	JobDeleted
	// JobHasMedia says that the job alone refers to blobs that are to be deleted
	// first; it is still there.
	JobHasMedia
)

// JobUsage is what a user's import jobs currently consume (quota input).
type JobUsage struct {
	Active       int   // queued + running jobs
	ArchiveBytes int64 // uploaded archive bytes over all of the user's jobs
	// BlobBytes are the bytes of the media the user's jobs stored
	// (Jobs.RecordBlobs), each distinct key once.
	BlobBytes int64
}

// Stored is what the user's imports occupy in the blob store: the uploaded
// archives and the media extracted from them. The storage quota counts it.
func (u JobUsage) Stored() int64 { return u.ArchiveBytes + u.BlobBytes }

// JobStats is the state of the import queue over all users (for metrics).
type JobStats struct {
	Queued  int
	Running int
}

// ImportObserver is told how each run of the import worker ended — what a
// metrics adapter counts. Outcomes: done, cancelled, timeout,
// too_many_events, storage_quota, archive_error, server_fault.
type ImportObserver interface {
	ImportFinished(source, outcome string, duration time.Duration, events int)
}

// JobBlob is one media member a job's run stored: Path is its LedgerPath —
// what events refer to — and Key the content-addressed key the
// blob lies under (MediaKey), Bytes its size.
type JobBlob struct {
	Path  string
	Key   string
	Bytes int64
}

// MediaKey is the content-addressed blob key of media with the given SHA-256
// (hex): identical files share one blob, whatever export they came in.
func MediaKey(source, sha256 string) string { return source + "/sha256/" + sha256 }

// Jobs is the durable import queue. Create enqueues: the store assigns the ID,
// derives Parts from ZipPaths, keeps the supplied CreatedAt/UpdatedAt (the
// application's clock; zero = the store's own), and defaults Status to queued.
//
// Claim atomically dequeues a queued job for a worker — no two claimers ever
// get the same job (Postgres uses FOR UPDATE SKIP LOCKED). The order is fair
// across users (round-robin): among the queued jobs, the one whose user was
// served least recently wins — users never served first — then the older
// CreatedAt, then the smaller ID. So one user's backlog cannot starve
// everybody else: A1 A2 A3 B1 is claimed as A1, B1, A2, A3.
//
// Progress updates a running job's counters; Complete records the outcome and
// resets the job's crash counter (Attempts). Get/List are read models for the
// UI. Status rules live on domain.ImportJob (CanRequeue, CanDelete).
type Jobs interface {
	Create(ctx context.Context, job domain.ImportJob) (domain.ImportJob, error)
	// CreateWithin is Create with the user's quotas enforced in the same
	// atomic step: admissions of one user are serialised, so concurrent
	// uploads cannot overshoot. It returns ErrTooManyImports when the user
	// already has limits.MaxActiveImports queued or running jobs, and
	// ErrStorageQuota when what they store (JobUsage.Stored) plus
	// job.ArchiveBytes would exceed limits.MaxArchiveBytes. A zero limit is
	// unlimited.
	CreateWithin(ctx context.Context, job domain.ImportJob, limits Limits) (domain.ImportJob, error)
	Get(ctx context.Context, userID, id string) (domain.ImportJob, bool, error)
	List(ctx context.Context, userID string, limit int) ([]domain.ImportJob, error)
	// Usage sums up the user's jobs for quota checks.
	Usage(ctx context.Context, userID string) (JobUsage, error)
	// LastClaim is the number of the last Claim of a job of the user, 0 before
	// the first. A later Claim has a higher one, also when its job is deleted
	// since (Users.DeleteIdle).
	LastClaim(ctx context.Context, userID string) (int64, error)
	// StagedRefs returns every staging ref any job of any user points at,
	// whatever the job's status (the janitor must not remove those).
	StagedRefs(ctx context.Context) ([]string, error)
	Claim(ctx context.Context) (domain.ImportJob, bool, error)
	Progress(ctx context.Context, id string, saved int, bytesDone, bytesTotal int64) error
	Complete(ctx context.Context, id string, status domain.JobStatus, saved int, cov *domain.Coverage, errMsg string) error
	// Requeue puts a finished (done|error) job back on the queue. Attempts is
	// NOT reset: it only goes back to zero when a run records an outcome, so
	// reprocessing an archive that crashes the process stays bounded by
	// Recover's maxAttempts. ok is false when the user has no such job; a
	// queued or running job yields ErrJobBusy.
	Requeue(ctx context.Context, userID, id string) (job domain.ImportJob, ok bool, err error)
	// Delete removes the user's job, or says what keeps it. JobBusy: it is
	// running, or was changed since seen, its UpdatedAt when the caller began
	// to delete what belongs to it (a run in between stored some of it again).
	// JobHasMedia: its ledger has blobs no other job of the user refers to.
	// left are their keys, sorted, the first of them when there are many; the job has them under their UndeletedPath
	// only from now on, for the caller to delete the blobs, ForgetBlobs and
	// call Delete again. What another job has as undeleted is no reference: it
	// is being deleted there.
	//
	// All of it is one atomic step, for a user also with RecordBlobs and
	// ForgetBlobs: of two jobs that share a blob and are deleted at once the second learns of it.
	Delete(ctx context.Context, userID, id string, seen time.Time) (outcome JobDeletion, left []string, err error)
	// RequestCancel cancels the user's job, atomically with the status check:
	// a queued job becomes an error job with domain.JobCancelledMessage at
	// once; a running one gets CancelRequested, which its worker acts on. ok
	// is false when the user has no such job; a finished one yields
	// ErrJobFinished. Claim, Requeue and Complete clear CancelRequested;
	// Recover fails (does not requeue) a running job that has it.
	RequestCancel(ctx context.Context, userID, id string) (job domain.ImportJob, ok bool, err error)
	// RecordBlobs notes what a run of the user's job stored (the job's
	// ledger): per path, the key and size. Recording a path again replaces its
	// key and size, also within one call: of entries with the same path the
	// last one counts. A job that is not the user's records nothing. Ledger
	// entries go with the job row. orphaned are the blobs to delete: the keys
	// (each once, with its size; no Path) the replaced entries had that no
	// ledger entry of the user refers to any more (one under an UndeletedPath
	// does not). The same step gives each an
	// entry under its UndeletedPath, so none is lost sight of when the answer
	// or the deletion fails; ForgetBlobs removes it. Never nil.
	RecordBlobs(ctx context.Context, userID, jobID string, blobs []JobBlob) (orphaned []JobBlob, err error)
	// ForgetBlobs removes the entries the user's job has under the
	// UndeletedPath of the keys: their blobs are deleted. It touches no other.
	ForgetBlobs(ctx context.Context, userID, jobID string, keys []string) error
	// MediaKey resolves a file to the key its blob lies under. paths are the
	// names it may be recorded by (its LedgerPath; its path as it is, by an
	// earlier version), the preferred one first. It is looked for by all of
	// them in the ledger of the user's job jobID, then in the ledger of the
	// user's most recent job that recorded one; ok is false when no job of the
	// user did (media stored before the ledger existed, seeded media).
	MediaKey(ctx context.Context, userID, jobID string, paths ...string) (key string, ok bool, err error)
	// ReleaseLegacyMedia follows a completed run of the user's job. If the
	// job's earlier runs stored media under its path (before content
	// addressing: an import older than migration 0025), it returns the paths
	// in the job's ledger whose path-keyed blob nothing shows any more —
	// every event of the user that names the path has its own job's ledger
	// entry for it, and no ledger entry uses the path as its key — and the
	// job stops counting as such. The caller deletes those blobs. Any other
	// job, or one that is not the user's, returns none. Never nil.
	ReleaseLegacyMedia(ctx context.Context, userID, jobID string) ([]string, error)
	// Stats counts the queued and running jobs of all users.
	Stats(ctx context.Context) (JobStats, error)
	// Recover requeues jobs orphaned in 'running' by a crash. Jobs claimed
	// maxAttempts times or more without ever recording an outcome are failed
	// instead of requeued (the rule is domain.ImportJob.Exhausted; they get
	// domain.JobGaveUpMessage). Call on startup, before the worker runs.
	Recover(ctx context.Context, maxAttempts int) (requeued, failed int, err error)
}

// Passkey is a WebAuthn credential a user logs in with (ADR 0022).
type Passkey struct {
	// ID names the passkey towards its owner (a uuid); CredentialID is the
	// authenticator's own id of it, unique over all users.
	ID           string
	UserID       string
	CredentialID []byte
	// Record is the verifier's credential record (public key, counters,
	// flags) as JSON. It is the PasskeyVerifier's to read and write; stores
	// keep its content (not necessarily its bytes: PostgreSQL holds jsonb).
	Record []byte
	// Name is what its owner calls it.
	Name       string
	CreatedAt  time.Time
	LastUsedAt time.Time // zero = never
}

// Ceremony kinds: what a stored challenge was issued for.
const (
	CeremonyPasskeyLogin    = "login"
	CeremonyPasskeyRegister = "register"
	// CeremonyPasswordReset is no WebAuthn ceremony: the one-time token of
	// a password reset link lives in the same store. UserID is the account,
	// State a fingerprint of the password hash the link was issued for.
	CeremonyPasswordReset = "password_reset"
)

// Ceremony is the server's half of a WebAuthn ceremony in progress: the
// challenge it issued (inside State, the verifier's own record), what for,
// for whom (UserID, empty for a login — nobody is known yet) and until when.
type Ceremony struct {
	Kind    string
	UserID  string
	State   []byte
	Expires time.Time
}

// Passkeys is the port to the passkeys and to the ceremonies in progress.
//
// Passkeys: Add stores p for p.UserID and returns its id. ErrPasskeyExists
// when the credential id is stored already (for anyone), ErrTooManyPasskeys
// when the user has limit already (also when the credential is known besides) — checked with the insert, so that two
// registrations at once cannot both fit — and ErrNotFound for a user that
// does not exist. List returns a user's passkeys, oldest first. ByCredential
// finds the passkey with that credential id, whoever owns it: a login starts
// with nothing else. Used stores the record after a login and when it was;
// Remove deletes one passkey of the user; both report false for an id that
// is not a passkey of that user. RemoveAll deletes a user's passkeys and
// returns how many there were. A deleted user's passkeys and ceremonies go
// with the user.
//
// Ceremonies: PutCeremony stores c under key (the SHA-256 of a token only
// the browser holds) and removes ceremonies that expired before now.
// TakeCeremony returns the ceremony under key and removes it in the same
// step — a challenge is answered once, whoever asks twice gets (…, false) the
// second time — and reports false for one that expired. The same store keeps
// the one-time tokens of password reset links (CeremonyPasswordReset).
type Passkeys interface {
	Add(ctx context.Context, p Passkey, limit int) (string, error)
	List(ctx context.Context, userID string) ([]Passkey, error)
	ByCredential(ctx context.Context, credentialID []byte) (Passkey, bool, error)
	Used(ctx context.Context, userID, id string, record []byte, at time.Time) (bool, error)
	Remove(ctx context.Context, userID, id string) (bool, error)
	RemoveAll(ctx context.Context, userID string) (int, error)
	PutCeremony(ctx context.Context, key string, c Ceremony, now time.Time) error
	TakeCeremony(ctx context.Context, key string, now time.Time) (Ceremony, bool, error)
}

// Mail is one plain-text message to one address.
type Mail struct {
	To      string
	Subject string
	Text    string
}

// Mailer hands mail to whatever delivers it. Send returns once the message
// was accepted for delivery or refused; it honours ctx. The sender address
// is the adapter's configuration.
type Mailer interface {
	Send(ctx context.Context, m Mail) error
}

// AnnotationChange is what to change of an annotation: nil leaves that part
// as it is.
type AnnotationChange struct {
	Favourite *bool
	Note      *string
	// Tags replaces the event's tags as a set (normalized by the caller:
	// NormalizeTags); a pointer to an empty slice removes them all.
	Tags *[]string
}

// Annotations is the port to what users add to their events (ADR 0025).
// Both methods are scoped by userID: an event of another user is unknown.
//
//   - Annotate applies change to the annotation of the event with that id
//     and returns what the event has afterwards; false when the user has no
//     such event. A part the change leaves nil keeps its stored value, and
//     the merge is atomic: changes of different parts (the mark, the
//     note, the tags) that meet lose nothing of each other. When nothing is left
//     (Annotation.Empty) the row is removed and the answer is the zero
//     Annotation; otherwise its UpdatedAt is now. An annotation belongs to its event: an
//     import that updates the event keeps it, and whatever deletes the
//     event (DeleteByImport, SweepImport, the user's deletion) deletes it.
//   - Annotations returns the annotations of those of eventIDs that have
//     one, by event id; ids that are unknown, malformed or another user's
//     are left out. The map is never nil. Tags are sorted.
//   - Tags returns the user's tags with the number of events carrying
//     each, sorted by tag; never nil.
//
// Query.Favourites and Query.Tags are the same data seen from the EventRepository; a store
// implements both ports on one type.
type Annotations interface {
	Annotate(ctx context.Context, userID, eventID string, change AnnotationChange, now time.Time) (domain.Annotation, bool, error)
	Annotations(ctx context.Context, userID string, eventIDs []string) (map[string]domain.Annotation, error)
	Tags(ctx context.Context, userID string) ([]TagCount, error)
}

// ErrPasskeyExists and ErrTooManyPasskeys are Passkeys.Add's refusals.
var (
	ErrPasskeyExists   = errors.New("this passkey is registered already")
	ErrTooManyPasskeys = errors.New("too many passkeys")
)

// PasskeyUser is what a passkey is created for: the handle the authenticator
// stores and hands back at login (the user id, nothing personal) and the name
// it shows in its account picker.
type PasskeyUser struct {
	ID   string
	Name string
}

// PasskeyAssertion is a verified login: the passkey it was made with, its
// record as it is now (the counter moved) and whether the authenticator's
// counter went backwards — the sign of a copied credential.
type PasskeyAssertion struct {
	Passkey Passkey
	Record  []byte
	Cloned  bool
}

// PasskeyVerifier is the port to WebAuthn: it issues the options a browser
// passes to navigator.credentials, and verifies what comes back. options and
// response are the JSON of the WebAuthn API; state is the verifier's record
// of the ceremony (the challenge, above all) that the caller keeps between
// the two steps, out of the client's reach, and hands back unchanged.
//
// Both ceremonies require user verification (the authenticator asked for a
// fingerprint, face or PIN) and both check the challenge, the origin and the
// relying party; a registration asks for a discoverable credential and
// excludes the authenticators that hold one of existing. Anything that does
// not verify is an error wrapping ErrPasskeyRejected.
//
// FinishLogin does not know whose login it is: find is asked for the passkey
// with the credential id of the response, and its error (ErrNotFound for an
// unknown one) is FinishLogin's. The user handle of the response must be the
// passkey's UserID.
type PasskeyVerifier interface {
	BeginRegistration(u PasskeyUser, existing []Passkey) (options, state []byte, err error)
	FinishRegistration(u PasskeyUser, existing []Passkey, state, response []byte) (credentialID, record []byte, err error)
	BeginLogin() (options, state []byte, err error)
	FinishLogin(state, response []byte, find func(credentialID []byte) (Passkey, error)) (PasskeyAssertion, error)
}

// ErrPasskeyRejected is a WebAuthn response that did not verify.
var ErrPasskeyRejected = errors.New("the passkey was not accepted")
