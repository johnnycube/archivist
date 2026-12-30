package memory

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/johnnycube/archivist/internal/app"
	"github.com/johnnycube/archivist/internal/domain"
)

// Jobs is an in-memory app.Jobs. Claim is fair across users (see app.Jobs).
type Jobs struct {
	mu sync.Mutex
	m  map[string]domain.ImportJob
	// served is, per user, the number of the claim that last served them
	// (claims counts them); a user without an entry was never served. It is
	// the memory form of users.last_import_claim in PostgreSQL.
	served map[string]uint64
	claims uint64
	clock  func() time.Time
	// blobs is each job's ledger (app.Jobs.RecordBlobs): path → entry.
	blobs map[string]map[string]ledgerEntry
	// gone are the deleted users: a job of theirs is refused, as the foreign
	// key does in PostgreSQL.
	gone map[string]bool
}

func NewJobs() *Jobs {
	return &Jobs{m: map[string]domain.ImportJob{}, served: map[string]uint64{}, clock: time.Now, blobs: map[string]map[string]ledgerEntry{}, gone: map[string]bool{}}
}

var _ app.Jobs = (*Jobs)(nil)

func (j *Jobs) Create(_ context.Context, job domain.ImportJob) (domain.ImportJob, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.create(job)
}

// CreateWithin checks the quotas and creates the job under one lock.
func (j *Jobs) CreateWithin(_ context.Context, job domain.ImportJob, limits app.Limits) (domain.ImportJob, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	usage := j.usage(job.UserID)
	if limits.MaxActiveImports > 0 && usage.Active >= limits.MaxActiveImports {
		return domain.ImportJob{}, app.ErrTooManyImports
	}
	if limits.MaxArchiveBytes > 0 && usage.Stored()+job.ArchiveBytes > limits.MaxArchiveBytes {
		return domain.ImportJob{}, app.ErrStorageQuota
	}
	return j.create(job)
}

// create stores a new job; the caller holds the lock.
func (j *Jobs) create(job domain.ImportJob) (domain.ImportJob, error) {
	if j.gone[job.UserID] {
		return domain.ImportJob{}, errors.New("the user of the job is deleted")
	}
	job.ID = newID()
	job.Parts = len(job.ZipPaths)
	if job.Status == "" {
		job.Status = domain.JobQueued
	}
	now := j.clock().UTC()
	if job.CreatedAt.IsZero() {
		job.CreatedAt = now
	}
	if job.UpdatedAt.IsZero() {
		job.UpdatedAt = now
	}
	j.m[job.ID] = job
	return job, nil
}

func (j *Jobs) Get(_ context.Context, userID, id string) (domain.ImportJob, bool, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	job, ok := j.m[id]
	if !ok || job.UserID != userID {
		return domain.ImportJob{}, false, nil
	}
	return job, true, nil
}

func (j *Jobs) List(_ context.Context, userID string, limit int) ([]domain.ImportJob, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := []domain.ImportJob{}
	for _, job := range j.m {
		if job.UserID == userID {
			out = append(out, job)
		}
	}
	// Newest first; the id breaks ties so the order is total.
	sort.Slice(out, func(a, b int) bool {
		if c := out[a].CreatedAt.Compare(out[b].CreatedAt); c != 0 {
			return c > 0
		}
		return out[a].ID > out[b].ID
	})
	if len(out) > max(limit, 0) {
		out = out[:max(limit, 0)]
	}
	return out, nil
}

func (j *Jobs) Usage(_ context.Context, userID string) (app.JobUsage, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.usage(userID), nil
}

func (j *Jobs) StagedRefs(context.Context) ([]string, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	refs := []string{}
	for _, job := range j.m {
		refs = append(refs, job.ZipPaths...)
	}
	return refs, nil
}

// relabel is the jobs' half of Accounts.Rename: all of the user's jobs of the
// source under one label get the other, or none when one of them is active.
func (j *Jobs) relabel(userID, source, from, to string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	mine := func(job domain.ImportJob) bool {
		return job.UserID == userID && job.Source == source && jobLabel(job) == from
	}
	for _, job := range j.m {
		if mine(job) && job.Active() {
			return app.ErrJobBusy
		}
	}
	for id, job := range j.m {
		if mine(job) {
			job.Label = to
			j.m[id] = job
		}
	}
	return nil
}

// jobLabel is the label a job's connection has: none means "default", as in
// Accounts.Ensure.
func jobLabel(job domain.ImportJob) string {
	if job.Label == "" {
		return "default"
	}
	return job.Label
}

func (j *Jobs) deleteUser(userID string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.removeUser(userID)
}

// deleteIdleUser is deleteUser if none of the user's jobs is active and their
// revision is the one given; it reports whether that was so.
func (j *Jobs) deleteIdleUser(userID, revision string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.usage(userID).Active > 0 || j.revision(userID) != revision {
		return false
	}
	j.removeUser(userID)
	return true
}

// Revision is a listing of the user's jobs with what changes (see app.Jobs).
func (j *Jobs) Revision(_ context.Context, userID string) (string, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.revision(userID), nil
}

// revision lists the user's jobs with what changes; the caller holds the lock.
func (j *Jobs) revision(userID string) string {
	var states []string
	for id, job := range j.m {
		if job.UserID == userID {
			states = append(states, fmt.Sprint(id, job.Status, job.Attempts, job.UpdatedAt.UnixNano()))
		}
	}
	slices.Sort(states)
	return strings.Join(states, ",")
}

// removeUser removes the user's jobs for good; the caller holds the lock.
func (j *Jobs) removeUser(userID string) {
	j.gone[userID] = true
	for id, job := range j.m {
		if job.UserID == userID {
			delete(j.m, id)
			delete(j.blobs, id)
		}
	}
	delete(j.served, userID)
}

// usage sums up a user's jobs; the caller holds the lock.
func (j *Jobs) usage(userID string) app.JobUsage {
	var u app.JobUsage
	for _, job := range j.m {
		if job.UserID != userID {
			continue
		}
		if job.Active() {
			u.Active++
		}
		u.ArchiveBytes += job.ArchiveBytes
	}
	for _, bytes := range j.userBlobs(userID) {
		u.BlobBytes += bytes
	}
	return u
}

// ledgerEntry is what a job's ledger holds for one path.
type ledgerEntry struct {
	key   string
	bytes int64
}

// userBlobs is the union of the user's job ledgers, each key once with its
// largest recorded size; the caller holds the lock.
func (j *Jobs) userBlobs(userID string) map[string]int64 {
	out := map[string]int64{}
	for id, ledger := range j.blobs {
		if j.m[id].UserID != userID {
			continue
		}
		for _, e := range ledger {
			out[e.key] = max(out[e.key], e.bytes)
		}
	}
	return out
}

// Stats counts queued and running jobs.
func (j *Jobs) Stats(context.Context) (app.JobStats, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	var st app.JobStats
	for _, job := range j.m {
		switch job.Status {
		case domain.JobQueued:
			st.Queued++
		case domain.JobRunning:
			st.Running++
		case domain.JobDone, domain.JobError:
		}
	}
	return st, nil
}

// RecordBlobs sets the job's ledger entries if the job is the user's, and
// reports the keys the replaced entries had that nothing refers to any more.
func (j *Jobs) RecordBlobs(_ context.Context, userID, jobID string, blobs []app.JobBlob) ([]app.JobBlob, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	orphaned := []app.JobBlob{}
	if job, ok := j.m[jobID]; !ok || job.UserID != userID || len(blobs) == 0 {
		return orphaned, nil
	}
	ledger := j.blobs[jobID]
	if ledger == nil {
		ledger = map[string]ledgerEntry{}
		j.blobs[jobID] = ledger
	}
	replaced := map[string]int64{} // key → size
	for _, b := range blobs {
		if old, ok := ledger[b.Path]; ok && old.key != b.Key {
			replaced[old.key] = old.bytes
		}
		ledger[b.Path] = ledgerEntry{key: b.Key, bytes: b.Bytes}
	}
	if len(replaced) > 0 {
		inUse := j.referenced(userID, "")
		for k, size := range replaced {
			if !inUse[k] {
				orphaned = append(orphaned, app.JobBlob{Key: k, Bytes: size})
			}
		}
		sort.Slice(orphaned, func(a, b int) bool { return orphaned[a].Key < orphaned[b].Key })
	}
	for _, b := range orphaned {
		ledger[app.UndeletedPath(b.Key)] = ledgerEntry{key: b.Key, bytes: b.Bytes}
	}
	return orphaned, nil
}

// ForgetBlobs removes the entries of blobs that are deleted.
func (j *Jobs) ForgetBlobs(_ context.Context, userID, jobID string, keys []string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if job, ok := j.m[jobID]; !ok || job.UserID != userID {
		return nil
	}
	for _, k := range keys {
		delete(j.blobs[jobID], app.UndeletedPath(k))
	}
	return nil
}

// ReleaseLegacyMedia returns none: this store never held media stored by path.
func (j *Jobs) ReleaseLegacyMedia(context.Context, string, string) ([]string, error) {
	return []string{}, nil
}

// referenced are the keys the jobs of the user have, but for the job except
// ("" for none); j.mu must be held. A blob that is being deleted is not referred
// to.
func (j *Jobs) referenced(userID, except string) map[string]bool {
	keys := map[string]bool{}
	for id, ledger := range j.blobs {
		if id == except || j.m[id].UserID != userID {
			continue
		}
		for path, e := range ledger {
			if !strings.HasPrefix(path, app.UndeletedPrefix) {
				keys[e.key] = true
			}
		}
	}
	return keys
}

// takeMedia moves the job's entries of blobs no other job refers to under their
// UndeletedPath and returns their keys, sorted; j.mu must be held.
func (j *Jobs) takeMedia(userID, jobID string) []string {
	ledger, others, taken := j.blobs[jobID], j.referenced(userID, jobID), map[string]int64{}
	for path, e := range ledger {
		if !others[e.key] {
			taken[e.key] = max(taken[e.key], e.bytes)
			delete(ledger, path)
		}
	}
	for key, size := range taken {
		ledger[app.UndeletedPath(key)] = ledgerEntry{key: key, bytes: size}
	}
	return slices.Sorted(maps.Keys(taken))
}

// MediaKey looks the paths up in the job's ledger, then in the user's most
// recent job that recorded one.
func (j *Jobs) MediaKey(_ context.Context, userID, jobID string, paths ...string) (string, bool, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if job, ok := j.m[jobID]; ok && job.UserID == userID {
		if e, ok := firstEntry(j.blobs[jobID], paths); ok {
			return e.key, true, nil
		}
	}
	var best domain.ImportJob
	key, found := "", false
	for id, ledger := range j.blobs {
		job := j.m[id]
		e, ok := firstEntry(ledger, paths)
		if !ok || job.UserID != userID {
			continue
		}
		if !found || job.CreatedAt.After(best.CreatedAt) || job.CreatedAt.Equal(best.CreatedAt) && job.ID > best.ID {
			best, key, found = job, e.key, true
		}
	}
	return key, found, nil
}

func firstEntry(ledger map[string]ledgerEntry, paths []string) (ledgerEntry, bool) {
	for _, p := range paths {
		if e, ok := ledger[p]; ok {
			return e, true
		}
	}
	return ledgerEntry{}, false
}

func (j *Jobs) Claim(_ context.Context) (domain.ImportJob, bool, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	// before is the queue order: the user served least recently (never = 0)
	// first, then the older job; the id breaks ties so the order is total.
	before := func(a, b domain.ImportJob) bool {
		if sa, sb := j.served[a.UserID], j.served[b.UserID]; sa != sb {
			return sa < sb
		}
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c < 0
		}
		return a.ID < b.ID
	}
	var next *domain.ImportJob
	for _, job := range j.m {
		if job.Status == domain.JobQueued && (next == nil || before(job, *next)) {
			next = &job
		}
	}
	if next == nil {
		return domain.ImportJob{}, false, nil
	}
	j.claims++
	j.served[next.UserID] = j.claims
	next.Status = domain.JobRunning
	next.CancelRequested = false
	next.Attempts++
	next.Saved, next.BytesDone, next.BytesTotal = 0, 0, 0
	next.UpdatedAt = j.clock().UTC()
	j.m[next.ID] = *next
	return *next, true, nil
}

func (j *Jobs) Recover(_ context.Context, maxAttempts int) (requeued, failed int, err error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for id, job := range j.m {
		if job.Status != domain.JobRunning {
			continue
		}
		if job.CancelRequested {
			job.Status, job.Error, job.CancelRequested, job.Attempts = domain.JobError, domain.JobCancelledMessage, false, 0
			failed++
		} else if job.Exhausted(maxAttempts) {
			job.Status = domain.JobError
			job.Error = domain.JobGaveUpMessage
			failed++
		} else {
			job.Status = domain.JobQueued
			requeued++
		}
		job.UpdatedAt = j.clock().UTC()
		j.m[id] = job
	}
	return requeued, failed, nil
}

func (j *Jobs) Progress(_ context.Context, id string, saved int, bytesDone, bytesTotal int64) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	job, ok := j.m[id]
	if !ok || job.Status != domain.JobRunning {
		return nil
	}
	job.Saved, job.BytesDone, job.BytesTotal = saved, bytesDone, bytesTotal
	job.UpdatedAt = j.clock().UTC()
	j.m[id] = job
	return nil
}

func (j *Jobs) Requeue(_ context.Context, userID, id string) (domain.ImportJob, bool, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	job, ok := j.m[id]
	if !ok || job.UserID != userID {
		return domain.ImportJob{}, false, nil
	}
	if !job.CanRequeue() {
		return job, true, app.ErrJobBusy
	}
	// Attempts is deliberately kept: only a recorded outcome resets it.
	job.Status = domain.JobQueued
	job.Error = ""
	job.CancelRequested = false
	job.UpdatedAt = j.clock().UTC()
	j.m[id] = job
	return job, true, nil
}

// Delete removes the job unless it is running, changed or has media of its own.
func (j *Jobs) Delete(_ context.Context, userID, id string, seen time.Time) (app.JobDeletion, []string, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	job, ok := j.m[id]
	if !ok || job.UserID != userID {
		return app.JobNotFound, nil, nil
	}
	if !job.CanDelete() || !job.UpdatedAt.Equal(seen) {
		return app.JobBusy, nil, nil
	}
	if left := j.takeMedia(userID, id); len(left) > 0 {
		return app.JobHasMedia, left, nil
	}
	delete(j.m, id)
	delete(j.blobs, id)
	return app.JobDeleted, nil, nil
}

// RequestCancel fails a queued job as cancelled and flags a running one.
func (j *Jobs) RequestCancel(_ context.Context, userID, id string) (domain.ImportJob, bool, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	job, ok := j.m[id]
	if !ok || job.UserID != userID {
		return domain.ImportJob{}, false, nil
	}
	switch job.Status {
	case domain.JobQueued:
		job.Status, job.Error = domain.JobError, domain.JobCancelledMessage
	case domain.JobRunning:
		job.CancelRequested = true
	case domain.JobDone, domain.JobError:
		return job, true, app.ErrJobFinished
	}
	job.UpdatedAt = j.clock().UTC()
	j.m[id] = job
	return job, true, nil
}

func (j *Jobs) Complete(_ context.Context, id string, status domain.JobStatus, saved int, cov *domain.Coverage, errMsg string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	job, ok := j.m[id]
	if !ok {
		return nil
	}
	job.Status = status
	job.CancelRequested = false
	job.Attempts = 0 // an outcome was recorded: the run did not crash
	job.Saved = saved
	job.Coverage = cov
	job.Error = errMsg
	job.UpdatedAt = j.clock().UTC()
	j.m[id] = job
	return nil
}
