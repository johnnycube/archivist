package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"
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

// undeletedSource stands where a ledger path has its source, for blobs no
// member of an archive refers to any more: no source has this id.
const undeletedSource = "undeleted"

// mediaLedger records what a run stores (Jobs.RecordBlobs) — what the storage
// quota counts and DeleteJob cleans up after — in batches as the run goes, and
// deletes the blobs that entries replaced in it leave unreferenced. A batch is
// lost only when the server crashes, or the database is still down when the run
// has ended (settle); reprocessing the import records it then.
type mediaLedger struct {
	jobs    Jobs
	blobs   Blobs
	job     domain.ImportJob
	pending []JobBlob
}

// add notes a stored blob.
func (l *mediaLedger) add(ctx context.Context, b JobBlob) error {
	l.pending = append(l.pending, b)
	if len(l.pending) >= ledgerBatch {
		return l.record(ctx)
	}
	return nil
}

// addUnsure notes a blob the store said it could not take: it may have it all
// the same, when only its answer was lost. No file refers to the entry; it is
// there so that the blob counts, and is deleted with the import.
func (l *mediaLedger) addUnsure(b JobBlob) {
	b.Path = LedgerPath(undeletedSource, b.Key)
	l.pending = append(l.pending, b)
}

// record writes the pending entries and deletes the blobs nothing refers to
// after it. One that cannot be deleted goes back into the ledger: it counts,
// and is deleted with the import.
func (l *mediaLedger) record(ctx context.Context) error {
	for len(l.pending) > 0 { // at most twice: an entry put back replaces none
		orphaned, err := l.jobs.RecordBlobs(ctx, l.job.UserID, l.job.ID, l.pending)
		if err != nil {
			// The entries stay: settle (which a cancellation does not stop)
			// tries again. A blob in no ledger would be counted nowhere and
			// deleted with nothing.
			return serverFault{err}
		}
		l.pending = append(l.pending[:0], l.remove(ctx, orphaned)...)
	}
	return nil
}

// orphanTimeout bounds the deletions after one record: a store that hangs or
// retries must hold up neither the run's budget and its cancellation nor the
// imports that wait for the worker.
const orphanTimeout = 15 * time.Second

// remove deletes the blobs until one cannot be, and returns the entries for
// that one and the rest.
func (l *mediaLedger) remove(ctx context.Context, orphaned []JobBlob) (kept []JobBlob) {
	ctx, cancel := context.WithTimeout(ctx, orphanTimeout)
	defer cancel()
	for i, b := range orphaned {
		if err := l.blobs.Delete(ctx, l.job.UserID, b.Key); err != nil {
			for _, b := range orphaned[i:] {
				kept = append(kept, JobBlob{Path: LedgerPath(undeletedSource, b.Key), Key: b.Key, Bytes: b.Bytes})
			}
			return kept
		}
	}
	return nil
}

// settleWaits are the pauses before settle tries again.
var settleWaits = []time.Duration{time.Second, 5 * time.Second}

// settle ends the run: it records what is pending, and tries again when the
// database fails for a moment. ctx must not end with the run's.
func (l *mediaLedger) settle(ctx context.Context) error {
	err := l.record(ctx)
	for _, wait := range settleWaits {
		if err == nil {
			return nil
		}
		time.Sleep(wait)
		err = l.record(ctx)
	}
	return err
}
