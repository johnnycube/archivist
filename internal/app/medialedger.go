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

// UndeletedPath is the ledger path of a blob no member of an archive refers to
// (any more), and that may still be stored. Where a LedgerPath has its source
// it has a word that is none, so no file has it.
func UndeletedPath(key string) string { return LedgerPath(undeletedSource, key) }

const undeletedSource = "undeleted"

// UndeletedPrefix is what every UndeletedPath begins with, and no other path.
const UndeletedPrefix = undeletedSource + "/"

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
// the same, when only its answer was lost. It counts then, and is deleted with
// the import.
func (l *mediaLedger) addUnsure(key string, size int64) {
	l.pending = append(l.pending, JobBlob{Path: UndeletedPath(key), Key: key, Bytes: size})
}

// record writes the pending entries and deletes the blobs nothing refers to
// after it.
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
	l.pending = l.pending[:0]
	l.remove(ctx, orphaned)
	return nil
}

// orphanTimeout bounds the deletions after one record: a store that hangs or
// retries must hold up neither the run's budget and its cancellation nor the
// imports that wait for the worker.
const orphanTimeout = 15 * time.Second

// remove deletes the blobs until one cannot be, and then their entries. What is
// left keeps its entry: it counts, and is deleted with the import.
func (l *mediaLedger) remove(ctx context.Context, orphaned []JobBlob) {
	var gone []string
	dctx, cancel := context.WithTimeout(ctx, orphanTimeout)
	defer cancel()
	for _, b := range orphaned {
		if err := l.blobs.Delete(dctx, l.job.UserID, b.Key); err != nil {
			break
		}
		gone = append(gone, b.Key)
	}
	if len(gone) == 0 {
		return
	}
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), orphanTimeout)
	defer cancel()
	// When this fails, blobs that are gone count until the import is deleted.
	_ = l.jobs.ForgetBlobs(fctx, l.job.UserID, l.job.ID, gone)
}

// settleWaits are the pauses before settle tries again, settleTimeout what one
// try may take.
var settleWaits = []time.Duration{time.Second, 5 * time.Second}

const settleTimeout = 30 * time.Second

// settle ends the run: it records what is pending, and tries again when the
// database fails for a moment. The end of the run's context does not stop it.
func (l *mediaLedger) settle(ctx context.Context) error {
	try := func() error {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleTimeout)
		defer cancel()
		return l.record(ctx)
	}
	err := try()
	for _, wait := range settleWaits {
		if err == nil {
			return nil
		}
		time.Sleep(wait)
		err = try()
	}
	return err
}
