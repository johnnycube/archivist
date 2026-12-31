package postgres_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/adapters/postgres"
	"github.com/johnnycube/archivist/internal/app"
	"github.com/johnnycube/archivist/internal/domain"
)

// Imports from before content addressing stored media under its path.
// Migration 0025 flags every import that exists when it runs; new ones are
// not flagged.
func TestMigrationFlagsImportsThatStoredMediaByPath(t *testing.T) {
	db := scopedDB(t)
	migrateTo(t, db, 24)
	env := envOf(db)
	u := env.NewUser(t)
	before := env.NewJob(t, u)
	if _, err := postgres.Migrate(context.Background(), db, migrationsPath); err != nil {
		t.Fatal(err)
	}
	after := env.NewJob(t, u)
	for job, want := range map[string]string{before: "true", after: "false"} {
		if got := queryStrings(t, db, `SELECT media_by_path::text FROM import_jobs WHERE id = $1`, job); !slices.Equal(got, []string{want}) {
			t.Errorf("media_by_path of the job created %s the migration = %v; want %s",
				map[bool]string{true: "before", false: "after"}[job == before], got, want)
		}
	}
}

// After a completed run of a flagged import, the paths in its ledger whose
// path-keyed copy nothing shows any more are released, once. A copy stays
// while an event of an import without a ledger entry for it still resolves
// to it by path, or while a ledger entry uses the path as its key.
func TestReleaseLegacyMedia(t *testing.T) {
	db := emptyDB(t)
	ctx := context.Background()
	env := envOf(db)
	jobs, events := postgres.NewJobs(db), postgres.NewEvents(db)
	u, other := env.NewUser(t), env.NewUser(t)
	acct := env.NewAccount(t, u, "whatsapp")
	a, b, c := env.NewJob(t, u), env.NewJob(t, u), env.NewJob(t, u)
	exec(t, db, `UPDATE import_jobs SET media_by_path = true WHERE id IN ($1, $2)`, a, b)

	show := func(job, id string, names ...string) {
		t.Helper()
		ev := domain.Event{
			SourceID: "whatsapp", ExternalID: id, Type: "whatsapp.message", Category: domain.CategoryMessage,
			OccurredAt: time.Date(2022, 4, 15, 14, 3, 0, 0, time.UTC),
		}
		for _, n := range names {
			ev.Media = append(ev.Media, domain.Media{BlobKey: n})
		}
		if _, err := events.SaveBatch(ctx, u, acct, app.ImportRun{JobID: job, RunID: "run-" + id}, []domain.Event{ev}); err != nil {
			t.Fatal(err)
		}
	}
	record := func(job string, blobs ...app.JobBlob) {
		t.Helper()
		if _, err := jobs.RecordBlobs(ctx, u, job, blobs); err != nil {
			t.Fatal(err)
		}
	}
	release := func(user, job string) []string {
		t.Helper()
		got, err := jobs.ReleaseLegacyMedia(ctx, user, job)
		if err != nil || got == nil {
			t.Fatalf("ReleaseLegacyMedia = %#v, %v", got, err)
		}
		return got
	}

	show(a, "a1", "IMG-1.jpg", "IMG-2.jpg")
	show(b, "b1", "IMG-1.jpg") // b is not reprocessed yet: it has no ledger
	// c, from a development build, recorded IMG-4 under its path.
	record(c, app.JobBlob{Path: "whatsapp/IMG-4.jpg", Key: "whatsapp/IMG-4.jpg", Bytes: 1})
	// a's reprocess stored its files under content keys; no event shows IMG-3.
	record(a,
		app.JobBlob{Path: "whatsapp/IMG-1.jpg", Key: "whatsapp/sha256/1", Bytes: 1},
		app.JobBlob{Path: "whatsapp/IMG-2.jpg", Key: "whatsapp/sha256/2", Bytes: 1},
		app.JobBlob{Path: "whatsapp/IMG-3.jpg", Key: "whatsapp/sha256/3", Bytes: 1},
		app.JobBlob{Path: "whatsapp/IMG-4.jpg", Key: "whatsapp/sha256/4", Bytes: 1})

	if got := release(other, a); len(got) != 0 {
		t.Errorf("another user released %v", got)
	}
	// IMG-1 is still what b's event shows; IMG-4 is c's key.
	if got := release(u, a); !slices.Equal(got, []string{"whatsapp/IMG-2.jpg", "whatsapp/IMG-3.jpg"}) {
		t.Errorf("released %v; want IMG-2 and IMG-3", got)
	}
	if got := release(u, a); len(got) != 0 {
		t.Errorf("released again: %v", got)
	}
	if got := release(u, c); len(got) != 0 {
		t.Errorf("an import that is not flagged released %v", got)
	}
	// b's reprocess: now no event resolves IMG-1 by path.
	record(b, app.JobBlob{Path: "whatsapp/IMG-1.jpg", Key: "whatsapp/sha256/1b", Bytes: 1})
	if got := release(u, b); !slices.Equal(got, []string{"whatsapp/IMG-1.jpg"}) {
		t.Errorf("released %v; want IMG-1", got)
	}
}

// Paths that are the same only once stored (what is no UTF-8 is replaced) are
// one entry, not a statement the database refuses.
func TestRecordBlobsWithPathsThatAreNoUTF8(t *testing.T) {
	db := emptyDB(t)
	ctx := context.Background()
	env := envOf(db)
	jobs := postgres.NewJobs(db)
	u := env.NewUser(t)
	job := env.NewJob(t, u)
	orphaned, err := jobs.RecordBlobs(ctx, u, job, []app.JobBlob{
		{Path: "s/caf\xe9.jpg", Key: "s/sha256/1", Bytes: 1}, {Path: "s/caf\xe8.jpg", Key: "s/sha256/2", Bytes: 2}, {Path: "s/y.jpg", Key: "s/sha256/3", Bytes: 4},
	})
	if err != nil || len(orphaned) != 1 || orphaned[0] != (app.JobBlob{Key: "s/sha256/1", Bytes: 1}) {
		t.Fatalf("RecordBlobs = %v, %v; want [s/sha256/1]", orphaned, err)
	}
	if got, ok, err := jobs.MediaKey(ctx, u, job, app.LedgerPath("s", "caf\xe9.jpg")); err != nil || !ok || got != "s/sha256/2" {
		t.Errorf("MediaKey = %q, %v, %v; want the last entry's", got, ok, err)
	}
	// The longest path LedgerPath gives fits the index, whatever is in it.
	random := make([]byte, 4000)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	name := hex.EncodeToString(random)
	for !strings.HasSuffix(app.LedgerPath("whatsapp", name), name) {
		name = name[1:]
	}
	for _, name := range []string{name, strings.Repeat(name, 20)} {
		path := app.LedgerPath("whatsapp", name)
		if _, err := jobs.RecordBlobs(ctx, u, job, []app.JobBlob{{Path: path, Key: "s/sha256/9", Bytes: 9}}); err != nil {
			t.Errorf("a path of %d bytes (name of %d): %v", len(path), len(name), err)
		}
	}
}

// Both lock the user, the import and its ledger; in different orders one of them
// would be ended as a deadlock.
func TestAnImportAndItsUserDeletedAtOnce(t *testing.T) {
	db := emptyDB(t)
	ctx := context.Background()
	env := envOf(db)
	jobs, users := postgres.NewJobs(db), postgres.NewUsers(db)
	media := make([]app.JobBlob, 3000)
	for i := range media {
		n := strconv.Itoa(i)
		media[i] = app.JobBlob{Path: "s/" + n, Key: "s/sha256/" + n, Bytes: 1}
	}
	for round := range 8 {
		u := env.NewUser(t)
		id := env.NewJob(t, u)
		if _, err := jobs.RecordBlobs(ctx, u, id, media); err != nil {
			t.Fatal(err)
		}
		job, _, err := jobs.Get(ctx, u, id)
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		var jobErr, userErr error
		wg.Go(func() { _, _, jobErr = jobs.Delete(ctx, u, id, job.UpdatedAt) })
		wg.Go(func() {
			time.Sleep(time.Duration(round) * 3 * time.Millisecond) // into the other's transaction
			userErr = users.Delete(ctx, u)
		})
		wg.Wait()
		if jobErr != nil || userErr != nil {
			t.Fatalf("round %d: deleting the import: %v, the user: %v", round, jobErr, userErr)
		}
	}
}

// The same for its events, which are not stored in the order they are locked in.
func TestTheEventsOfAnImportAndItsUserDeletedAtOnce(t *testing.T) {
	db := emptyDB(t)
	ctx := context.Background()
	env := envOf(db)
	events, users := postgres.NewEvents(db), postgres.NewUsers(db)
	batches := make([][]domain.Event, 12)
	for i := range 6000 {
		b := len(batches) - 1 - i/500
		batches[b] = append(batches[b], domain.Event{SourceID: "reddit", ExternalID: "post:" + strconv.Itoa(10_000+i), Type: "reddit.post", Category: domain.CategoryContent})
	}
	for round := range 8 {
		u := env.NewUser(t)
		account, job := env.NewAccount(t, u, "reddit"), env.NewJob(t, u)
		for _, batch := range batches {
			if _, err := events.SaveBatch(ctx, u, account, app.ImportRun{JobID: job}, batch); err != nil {
				t.Fatal(err)
			}
		}
		var wg sync.WaitGroup
		var eventsErr, userErr error
		wg.Go(func() { _, eventsErr = events.DeleteByImport(ctx, u, job) })
		wg.Go(func() {
			time.Sleep(time.Duration(round) * 3 * time.Millisecond) // into the other's transaction
			userErr = users.Delete(ctx, u)
		})
		wg.Wait()
		if eventsErr != nil || userErr != nil {
			t.Fatalf("round %d: deleting the events: %v, the user: %v", round, eventsErr, userErr)
		}
	}
}

// Two exports of one account hold the same events, in different orders.
func TestAnImportDeletedWhileAnotherWritesItsEvents(t *testing.T) {
	db := emptyDB(t)
	ctx := context.Background()
	env := envOf(db)
	events := postgres.NewEvents(db)
	u := env.NewUser(t)
	account := env.NewAccount(t, u, "reddit")
	batch := make([]domain.Event, 500)
	for i := range batch {
		batch[i] = domain.Event{SourceID: "reddit", ExternalID: "post:" + strconv.Itoa(1000+i), Type: "reddit.post", Category: domain.CategoryContent}
	}
	reversed := slices.Clone(batch)
	slices.Reverse(reversed)
	for round := range 20 {
		a, b := env.NewJob(t, u), env.NewJob(t, u)
		// The last ones first, so that they are not stored in the order of their ids.
		for _, part := range [][]domain.Event{batch[250:], batch[:250]} {
			if _, err := events.SaveBatch(ctx, u, account, app.ImportRun{JobID: a}, part); err != nil {
				t.Fatal(err)
			}
		}
		var wg sync.WaitGroup
		var saveErr, deleteErr error
		wg.Go(func() { _, saveErr = events.SaveBatch(ctx, u, account, app.ImportRun{JobID: b}, reversed) })
		wg.Go(func() {
			time.Sleep(time.Duration(round) * time.Millisecond)
			_, deleteErr = events.DeleteByImport(ctx, u, a)
		})
		wg.Wait()
		if saveErr != nil || deleteErr != nil {
			t.Fatalf("round %d: saving: %v, deleting: %v", round, saveErr, deleteErr)
		}
		if n, err := events.DeleteByImport(ctx, u, b); err != nil || n != len(batch) {
			t.Fatalf("round %d: the second import has %d events, %v; want %d", round, n, err, len(batch))
		}
	}
}

// waitForLocks returns once so many statements wait for a lock.
func waitForLocks(ctx context.Context, t *testing.T, db *sql.DB, want int) {
	t.Helper()
	for n := 0; n < want; time.Sleep(5 * time.Millisecond) {
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
	}
}

// An import is reprocessed, and a worker looks for work, while the deletion of
// its user has found nothing to do and is at work: the import is not queued
// any more, and neither waits for the other for good.
func TestAnImportReprocessedWhileItsUserIsDeleted(t *testing.T) {
	db := emptyDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	env := envOf(db)
	jobs, users := postgres.NewJobs(db), postgres.NewUsers(db)
	u := env.NewUser(t)
	account, id := env.NewAccount(t, u, "reddit"), env.NewJob(t, u)
	if err := jobs.Complete(ctx, id, domain.JobDone, 0, nil, ""); err != nil {
		t.Fatal(err)
	}
	last, err := jobs.LastClaim(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	hold, err := db.BeginTx(ctx, nil) // stops the deletion half-way
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback() }()
	if _, err := hold.ExecContext(ctx, `SELECT 1 FROM accounts WHERE id=$1 FOR UPDATE`, account); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var requeued, claimed bool
	var deleteErr, requeueErr, claimErr error
	wg.Go(func() { deleteErr = users.DeleteIdle(ctx, u, last) })
	waitForLocks(ctx, t, db, 1)
	wg.Go(func() {
		if _, requeued, requeueErr = jobs.Requeue(ctx, u, id); requeueErr == nil {
			_, claimed, claimErr = jobs.Claim(ctx)
		}
	})
	waitForLocks(ctx, t, db, 2)
	if err := hold.Rollback(); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if err := errors.Join(deleteErr, requeueErr, claimErr); err != nil || requeued || claimed {
		t.Fatalf("requeued %v, claimed %v, %v; want neither and no error", requeued, claimed, err)
	}
}

// The deletion of a user waits for a reprocess that is about to be committed,
// and finds it.
func TestAUserDeletedWhileAnImportIsReprocessed(t *testing.T) {
	db := emptyDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	env := envOf(db)
	users := postgres.NewUsers(db)
	u := env.NewUser(t)
	id := env.NewJob(t, u)
	requeue, err := db.BeginTx(ctx, nil) // as Jobs.Requeue does it
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = requeue.Rollback() }()
	for _, q := range []string{`SELECT 1 FROM users WHERE id=$1 AND $2<>'' FOR KEY SHARE`, `UPDATE import_jobs SET status='queued' WHERE user_id=$1 AND id=$2::uuid`} {
		if _, err := requeue.ExecContext(ctx, q, u, id); err != nil {
			t.Fatal(err)
		}
	}
	deleted := make(chan error, 1)
	go func() { deleted <- users.DeleteIdle(ctx, u, 0) }()
	waitForLocks(ctx, t, db, 1)
	if err := requeue.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-deleted; !errors.Is(err, app.ErrJobBusy) {
		t.Fatalf("DeleteIdle = %v; want ErrJobBusy", err)
	}
}

// An import that is being deleted is run: it adds an event, and then writes it
// again together with one that the deletion has locked.
func TestAnImportDeletedWhileItRuns(t *testing.T) {
	db := emptyDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	env := envOf(db)
	events := postgres.NewEvents(db)
	u := env.NewUser(t)
	account, job := env.NewAccount(t, u, "reddit"), env.NewJob(t, u)
	save := func(run string, ids ...string) error {
		var batch []domain.Event
		for _, id := range ids {
			batch = append(batch, domain.Event{SourceID: "reddit", ExternalID: id, Type: "reddit.post", Category: domain.CategoryContent})
		}
		_, err := events.SaveBatch(ctx, u, account, app.ImportRun{JobID: job, RunID: run}, batch)
		return err
	}
	waiting := func(want int) { t.Helper(); waitForLocks(ctx, t, db, want) }
	if err := save("1", "b"); err != nil {
		t.Fatal(err)
	}
	hold, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback() }()
	if _, err := hold.ExecContext(ctx, `SELECT 1 FROM events WHERE user_id=$1 FOR UPDATE`, u); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var deleted int
	var deleteErr, saveErr error
	wg.Go(func() { deleted, deleteErr = events.DeleteByImport(ctx, u, job) })
	waiting(1) // for b
	if err := save("2", "a"); err != nil {
		t.Fatal(err)
	}
	wg.Go(func() { saveErr = save("2", "a", "b") })
	waiting(2) // for b too, with a locked
	if err := hold.Rollback(); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if deleteErr != nil || saveErr != nil || deleted != 1 {
		t.Fatalf("deleting: %d, %v; saving: %v; want b deleted and no error", deleted, deleteErr, saveErr)
	}
	if n, err := events.DeleteByImport(ctx, u, job); err != nil || n != 2 {
		t.Errorf("the run left %d events, %v; want a and b", n, err)
	}
}

// The deletion of a large import holds the user's ledgers for a moment only,
// also when the database knows nothing yet of the size of the import.
func TestALargeImportIsDeletedQuickly(t *testing.T) {
	for name, key := range map[string]func(i int) string{
		"many files":                func(i int) string { return "s/sha256/" + strconv.Itoa(i) },
		"one file under many names": func(int) string { return "s/sha256/same" },
	} {
		t.Run(name, func(t *testing.T) {
			db := emptyDB(t)
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			env := envOf(db)
			jobs := postgres.NewJobs(db)
			exec := func(sql string) {
				t.Helper()
				if _, err := db.ExecContext(ctx, sql); err != nil {
					t.Fatal(err)
				}
			}
			exec(`ALTER TABLE import_job_blobs SET (autovacuum_enabled=false)`)
			defer exec(`ALTER TABLE import_job_blobs RESET (autovacuum_enabled)`)
			other := env.NewUser(t)
			if _, err := jobs.RecordBlobs(ctx, other, env.NewJob(t, other), []app.JobBlob{{Path: "s/x", Key: "s/sha256/x", Bytes: 1}}); err != nil {
				t.Fatal(err)
			}
			exec(`ANALYZE import_job_blobs`)

			u := env.NewUser(t)
			id := env.NewJob(t, u)
			media := make([]app.JobBlob, 40_000)
			keys := map[string]bool{}
			for i := range media {
				media[i] = app.JobBlob{Path: "s/" + strconv.Itoa(i), Key: key(i), Bytes: 1}
				keys[media[i].Key] = true
			}
			if _, err := jobs.RecordBlobs(ctx, u, id, media); err != nil {
				t.Fatal(err)
			}
			job, _, err := jobs.Get(ctx, u, id)
			if err != nil {
				t.Fatal(err)
			}
			quick, cancel := context.WithTimeout(ctx, 5*time.Second) // it takes some 100 ms
			defer cancel()
			outcome, left, err := jobs.Delete(quick, u, id, job.UpdatedAt)
			if want := min(len(keys), 10_000); err != nil || outcome != app.JobHasMedia || len(left) != want {
				t.Fatalf("Delete = %v with %d keys, %v; want %d", outcome, len(left), err, want)
			}
		})
	}
}

// More files than one step takes.
func TestAnImportWithManyFilesIsDeletedInSteps(t *testing.T) {
	db := emptyDB(t)
	ctx := context.Background()
	env := envOf(db)
	jobs := postgres.NewJobs(db)
	u := env.NewUser(t)
	id := env.NewJob(t, u)
	media := make([]app.JobBlob, 10_001)
	for i := range media {
		n := strconv.Itoa(i)
		media[i] = app.JobBlob{Path: "s/" + n, Key: "s/sha256/" + n, Bytes: 1}
	}
	if _, err := jobs.RecordBlobs(ctx, u, id, media); err != nil {
		t.Fatal(err)
	}
	job, _, err := jobs.Get(ctx, u, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []int{10_000, 1, 0} {
		outcome, left, err := jobs.Delete(ctx, u, id, job.UpdatedAt)
		if err != nil || len(left) != want || (outcome == app.JobDeleted) != (want == 0) {
			t.Fatalf("Delete = %v with %d keys, %v; want %d", outcome, len(left), err, want)
		}
		if err := jobs.ForgetBlobs(ctx, u, id, left); err != nil {
			t.Fatal(err)
		}
	}
}
