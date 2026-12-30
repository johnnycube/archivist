package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/johnnycube/archivist/internal/domain"
)

// maxLedgerPathBytes keeps a ledger path inside what an index entry of the
// store can hold (PostgreSQL: about 2.7 KB); a ZIP member's name can have 64.
const maxLedgerPathBytes = 2600

// LedgerPath is the path a job's ledger knows a member of its archive by:
// "<source>/<member path>", as the store can hold it and as the event that
// refers to it comes back from there — without NUL, each byte that is no UTF-8
// replaced. A path too long for the ledger becomes a digest. Members whose
// paths come out the same are one entry: the last one counts.
func LedgerPath(source, member string) string {
	path := strings.ReplaceAll(source+"/"+member, "\x00", "")
	if !utf8.ValidString(path) {
		path = string([]rune(path)) // one U+FFFD per invalid byte, like encoding/json
	}
	if len(path) > maxLedgerPathBytes {
		sum := sha256.Sum256([]byte(path))
		return source + "/sha256-path/" + hex.EncodeToString(sum[:])
	}
	return path
}

// mediaLedger records what a run stores (Jobs.RecordBlobs) — what the storage
// quota counts and DeleteJob cleans up after — in batches as the run goes, so
// a crash of the server loses at most one, and deletes the blobs that entries
// replaced in it leave unreferenced.
type mediaLedger struct {
	jobs  Jobs
	blobs Blobs
	job   domain.ImportJob

	pending []JobBlob
	// undeleted are replaced blobs whose deletion failed: key → size, as far
	// as this run knows it.
	undeleted map[string]int64
}

// add notes a stored blob.
func (l *mediaLedger) add(ctx context.Context, b JobBlob) error {
	delete(l.undeleted, b.Key) // wanted again
	l.pending = append(l.pending, b)
	if len(l.pending) >= ledgerBatch {
		return l.record(ctx)
	}
	return nil
}

// record writes the pending entries. A replaced blob that cannot be deleted
// now is left to settle.
func (l *mediaLedger) record(ctx context.Context) error {
	if len(l.pending) == 0 {
		return nil
	}
	orphaned, err := l.jobs.RecordBlobs(ctx, l.job.UserID, l.job.ID, l.pending)
	if err != nil {
		// The entries stay: settle (which a cancellation does not stop)
		// tries again. A blob in no ledger would be counted nowhere and
		// deleted with nothing.
		return serverFault{err}
	}
	size := make(map[string]int64, len(l.pending))
	for _, b := range l.pending {
		size[b.Key] = b.Bytes
	}
	l.pending = l.pending[:0]
	for _, key := range orphaned {
		if err := l.blobs.Delete(ctx, l.job.UserID, key); err != nil {
			if l.undeleted == nil {
				l.undeleted = map[string]int64{}
			}
			l.undeleted[key] = size[key]
		}
	}
	return nil
}

// settle ends the run: it records what is pending and deletes what record
// could not. A blob that still cannot be deleted goes back into the ledger,
// under its key, so that it counts and is deleted with the import. ctx must
// not end with the run's.
func (l *mediaLedger) settle(ctx context.Context) error {
	if err := l.record(ctx); err != nil {
		return err
	}
	var kept []JobBlob
	var cause error
	for key, size := range l.undeleted {
		if err := l.blobs.Delete(ctx, l.job.UserID, key); err != nil {
			kept = append(kept, JobBlob{Path: key, Key: key, Bytes: size})
			cause = err
		}
	}
	l.undeleted = nil
	if len(kept) == 0 {
		return nil
	}
	if _, err := l.jobs.RecordBlobs(ctx, l.job.UserID, l.job.ID, kept); err != nil {
		return serverFault{fmt.Errorf("delete superseded media: %w", errors.Join(cause, err))}
	}
	return nil
}
