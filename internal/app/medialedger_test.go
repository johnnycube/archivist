package app_test

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/johnnycube/archivist/internal/app"
	"github.com/johnnycube/archivist/internal/domain"
)

func TestLedgerPath(t *testing.T) {
	long := strings.Repeat("x", 6000)
	for in, want := range map[string]string{
		"a/b.jpg":        "s/a/b.jpg",
		"a\x00b.jpg":     "s/ab.jpg",
		"caf\xe9\xe8.jp": "s/caf\uFFFD\uFFFD.jp",
		"café.jpg":       "s/café.jpg",
	} {
		if got := app.LedgerPath("s", in); got != want {
			t.Errorf("LedgerPath(%q) = %q, want %q", in, got, want)
		}
	}
	got := app.LedgerPath("s", long)
	if len(got) > 100 || got != app.LedgerPath("s", long) || got == app.LedgerPath("s", long+"y") {
		t.Errorf("LedgerPath of a long name = %q; want a short, stable, distinct one", got)
	}
}

// zipInOrder builds a ZIP whose members may share a name.
func zipInOrder(t *testing.T, members ...[2]string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, m := range members {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: m[0], NonUTF8: true})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(m[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "export.zip")
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// media lists the stored blobs that are not archives.
func (b *memBlobs) media() []string {
	var out []string
	for _, k := range b.keys() {
		if !strings.Contains(k, "/archives/") {
			out = append(out, k)
		}
	}
	return out
}

// runMedia imports the archive and returns its job, checking that what is
// stored is exactly what the ledger counts, and that deleting the import
// deletes it.
func runMedia(t *testing.T, a *app.App, blobs *memBlobs, archive string, wantBytes int64, wantBlobs int) domain.ImportJob {
	t.Helper()
	ctx := context.Background()
	job, err := a.Import.Enqueue(ctx, app.ImportSpec{UserID: "u1", Source: "reddit", Parts: stageZips(t, a, "u1", archive)})
	if err != nil {
		t.Fatal(err)
	}
	if did, err := a.Worker.ProcessNext(ctx); err != nil || !did {
		t.Fatal(did, err)
	}
	got, err := a.Import.GetJob(ctx, "u1", job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if use, err := a.Import.Jobs.Usage(ctx, "u1"); err != nil || use.BlobBytes != wantBytes {
		t.Errorf("BlobBytes = %d, %v; want %d", use.BlobBytes, err, wantBytes)
	}
	if m := blobs.media(); len(m) != wantBlobs {
		t.Errorf("stored %v, want %d", m, wantBlobs)
	}
	blobs.failDelete = nil
	if _, err := a.Import.DeleteJob(ctx, "u1", job.ID); err != nil {
		t.Fatal(err)
	}
	if left := blobs.keys(); len(left) != 0 {
		t.Errorf("%v survived the deletion of the import", left)
	}
	return got
}

// Two members of one name, or of names that are one in the ledger, leave no
// blob behind that no ledger has.
func TestMembersOfOneNameLeaveNothingUnrecorded(t *testing.T) {
	blobs := newMemBlobs()
	got := runMedia(t, newImportApp(t, blobs), blobs, zipInOrder(t,
		[2]string{"x.jpg", "1"}, [2]string{"x.jpg", "22"}, [2]string{"caf\xe9.jpg", "333"}, [2]string{"caf\xe8.jpg", "4444"},
		[2]string{strings.Repeat("n", 3000) + ".jpg", "55555"}), 2+3+5, 3)
	if got.Status != domain.JobDone {
		t.Errorf("job = %s %q", got.Status, got.Error)
	}
}

// A replaced blob that cannot be deleted still counts, and goes with the import.
func TestReplacedMediaThatCannotBeDeletedStaysRecorded(t *testing.T) {
	blobs := newMemBlobs()
	blobs.failDelete = errors.New("store down")
	got := runMedia(t, newImportApp(t, blobs), blobs, zipInOrder(t, [2]string{"x.jpg", "1"}, [2]string{"x.jpg", "22"}), 1+2, 2)
	if got.Status != domain.JobDone {
		t.Errorf("job = %s %q", got.Status, got.Error)
	}
}

// crashAfterMedia stores one file and panics.
type crashAfterMedia struct{}

func (crashAfterMedia) Import(_ context.Context, _ string, in app.ArchiveInput) (*domain.Coverage, error) {
	if err := in.PutBlob("x.jpg", "abc", 3, strings.NewReader("123")); err != nil {
		return nil, err
	}
	panic("provider bug on hostile input")
}

func TestMediaOfACrashedRunIsRecorded(t *testing.T) {
	blobs := newMemBlobs()
	a := newImportApp(t, blobs)
	a.Worker.Engine = crashAfterMedia{}
	got := runMedia(t, a, blobs, buildZip(t), 3, 1)
	if got.Status != domain.JobError || !strings.Contains(got.Error, "crashed") {
		t.Errorf("job = %s %q, want the crash", got.Status, got.Error)
	}
}

// Also when the two members are in different batches of the ledger: the size
// comes from the entry that was replaced.
func TestReplacedMediaOfAnEarlierBatchCounts(t *testing.T) {
	blobs := newMemBlobs()
	blobs.failDelete = errors.New("store down")
	var members [][2]string
	for i := range 999 {
		members = append(members, [2]string{fmt.Sprintf("a%04d.jpg", i), "s"})
	}
	members = append(members, [2]string{"b.jpg", strings.Repeat("B", 5000)}, [2]string{"b.jpg", "22"})
	runMedia(t, newImportApp(t, blobs), blobs, zipInOrder(t, members...), 1+5000+2, 3)
}

// Media recorded under its path (before content addressing) that cannot be
// deleted when a reprocess moves it does not push out its new entry.
func TestUndeletedMediaDoesNotReplaceItsSuccessor(t *testing.T) {
	ctx := context.Background()
	blobs := newMemBlobs()
	a := newImportApp(t, blobs)
	job, err := a.Import.Enqueue(ctx, app.ImportSpec{UserID: "u1", Source: "reddit", Parts: stageZips(t, a, "u1", zipInOrder(t, [2]string{"x.jpg", "22"}))})
	if err != nil {
		t.Fatal(err)
	}
	if err := blobs.Put(ctx, "u1", "reddit/x.jpg", strings.NewReader("old")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Import.Jobs.RecordBlobs(ctx, "u1", job.ID, []app.JobBlob{{Path: "reddit/x.jpg", Key: "reddit/x.jpg", Bytes: 3}}); err != nil {
		t.Fatal(err)
	}
	blobs.failDelete = errors.New("store down")
	runJob(t, a, "u1", job.ID)
	if key, ok, err := a.Import.Jobs.MediaKey(ctx, "u1", job.ID, "reddit/x.jpg"); err != nil || !ok || !strings.HasPrefix(key, "reddit/sha256/") {
		t.Errorf("MediaKey = %q, %v, %v; want the content key", key, ok, err)
	}
	if use, _ := a.Import.Jobs.Usage(ctx, "u1"); use.BlobBytes != 3+2 {
		t.Errorf("BlobBytes = %d, want 5", use.BlobBytes)
	}
	blobs.failDelete = nil
	if _, err := a.Import.DeleteJob(ctx, "u1", job.ID); err != nil {
		t.Fatal(err)
	}
	if left := blobs.keys(); len(left) != 0 {
		t.Errorf("%v survived the deletion of the import", left)
	}
}

// cancelAfterMedia stores two files of one name; the run is cancelled then.
type cancelAfterMedia struct{ cancel context.CancelFunc }

func (e cancelAfterMedia) Import(_ context.Context, _ string, in app.ArchiveInput) (*domain.Coverage, error) {
	for i, sum := range []string{"abc", "def"} {
		if err := in.PutBlob("x.jpg", sum, 3, strings.NewReader(fmt.Sprintf("12%d", i))); err != nil {
			return nil, err
		}
	}
	e.cancel()
	return nil, context.Canceled
}

// ctxJobs refuses to record for a cancelled run, as the database does.
type ctxJobs struct{ app.Jobs }

func (j ctxJobs) RecordBlobs(ctx context.Context, userID, jobID string, blobs []app.JobBlob) ([]app.JobBlob, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return j.Jobs.RecordBlobs(ctx, userID, jobID, blobs)
}

func TestMediaOfACancelledRunIsRecorded(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	blobs := newMemBlobs()
	a := newImportApp(t, blobs)
	a.Worker.Jobs, a.Worker.Engine = ctxJobs{a.Worker.Jobs}, cancelAfterMedia{cancel}
	if _, err := a.Import.Enqueue(ctx, app.ImportSpec{UserID: "u1", Source: "reddit", Parts: stageZips(t, a, "u1", buildZip(t))}); err != nil {
		t.Fatal(err)
	}
	_, _ = a.Worker.ProcessNext(ctx) // cancelled: what it returns is not the point
	if use, err := a.Import.Jobs.Usage(context.Background(), "u1"); err != nil || use.BlobBytes != 3 || len(blobs.media()) != 1 {
		t.Errorf("BlobBytes = %d, %v, stored %v; want the last file only", use.BlobBytes, err, blobs.media())
	}
}

// downBlobs counts the deletions a store that is down is asked for.
type downBlobs struct {
	*memBlobs
	asked     *int
	unbounded *bool
}

func (b downBlobs) Delete(ctx context.Context, _, _ string) error {
	*b.asked++
	if _, ok := ctx.Deadline(); !ok {
		*b.unbounded = true
	}
	return errors.New("store down")
}

// A store that is down is not asked for every replaced file in turn, and never
// without a time limit; all of them stay recorded. There are enough for the
// first of two records to be made during the run, whose context has no limit.
func TestReplacedMediaDoesNotWaitForAStoreThatIsDown(t *testing.T) {
	blobs := newMemBlobs()
	a := newImportApp(t, blobs)
	asked, unbounded := 0, false
	a.Worker.Blobs = downBlobs{blobs, &asked, &unbounded}
	members := make([][2]string, 1001)
	for i := range members {
		members[i] = [2]string{"x.jpg", fmt.Sprintf("%04d", i)}
	}
	runMedia(t, a, blobs, zipInOrder(t, members...), 4*1001, 1001)
	if asked != 2 || unbounded {
		t.Errorf("%d deletions asked for (one without a time limit: %v), want 1 per record", asked, unbounded)
	}
}

// Media is found by the path its event has, whatever the ledger made of it —
// also one an earlier version recorded as it is.
func TestMediaWithALongPathIsServed(t *testing.T) {
	ctx := context.Background()
	long := strings.Repeat("n", 3000) + ".jpg"
	for name, recorded := range map[string]string{"by LedgerPath": app.LedgerPath("reddit", long), "as it is": "reddit/" + long} {
		blobs := newMemBlobs()
		deps := importDeps(t, blobs)
		a := app.New(deps)
		job, err := a.Import.Enqueue(ctx, app.ImportSpec{UserID: "u1", Source: "reddit", Parts: stageZips(t, a, "u1", buildZip(t))})
		if err != nil {
			t.Fatal(err)
		}
		if err := blobs.Put(ctx, "u1", "reddit/sha256/abc", strings.NewReader("PIC")); err != nil {
			t.Fatal(err)
		}
		if _, err := deps.Jobs.RecordBlobs(ctx, "u1", job.ID, []app.JobBlob{{Path: recorded, Key: "reddit/sha256/abc", Bytes: 3}}); err != nil {
			t.Fatal(err)
		}
		se, _, err := deps.Events.Save(ctx, "u1", "acct", domain.Event{
			SourceID: "reddit", ExternalID: "post:1", Type: "reddit.post", Category: domain.CategoryContent, Media: []domain.Media{{BlobKey: long}},
		})
		if err != nil {
			t.Fatal(err)
		}
		rc, _, err := a.Timeline.Media(ctx, "u1", se.ID, 0)
		if err != nil {
			t.Errorf("recorded %s: %v", name, err)
			continue
		}
		if b, _ := io.ReadAll(rc); string(b) != "PIC" {
			t.Errorf("recorded %s: media = %q", name, b)
		}
		_ = rc.Close()
	}
}

// lostAnswer stores a file and fails: the answer of the store did not arrive.
type lostAnswer struct{ *memBlobs }

func (b lostAnswer) Put(ctx context.Context, userID, key string, r io.Reader) error {
	if err := b.memBlobs.Put(ctx, userID, key, r); err != nil {
		return err
	}
	if strings.Contains(key, "/sha256/") {
		return errors.New("connection reset")
	}
	return nil
}

func TestMediaTheStoreDidNotConfirmIsRecorded(t *testing.T) {
	blobs := newMemBlobs()
	a := newImportApp(t, blobs)
	a.Worker.Blobs = lostAnswer{blobs}
	if job := runMedia(t, a, blobs, zipInOrder(t, [2]string{"x.jpg", "123"}), 3, 1); job.Status != domain.JobError {
		t.Errorf("status = %s", job.Status)
	}
}

// flakyJobs fails to record a number of times.
type flakyJobs struct {
	app.Jobs
	fail *int
}

func (j flakyJobs) RecordBlobs(ctx context.Context, userID, jobID string, blobs []app.JobBlob) ([]app.JobBlob, error) {
	if *j.fail > 0 {
		*j.fail--
		return nil, errors.New("connection reset")
	}
	return j.Jobs.RecordBlobs(ctx, userID, jobID, blobs)
}

func TestMediaIsRecordedWhenTheDatabaseFailsForAMoment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		blobs := newMemBlobs()
		a := newImportApp(t, blobs)
		fail := 2
		a.Worker.Jobs = flakyJobs{a.Worker.Jobs, &fail}
		runMedia(t, a, blobs, zipInOrder(t, [2]string{"x.jpg", "123"}), 3, 1)
	})
}

// lostCommit records what it is given, but says it failed the nth time.
type lostCommit struct {
	app.Jobs
	calls *int
	nth   int
}

func (j lostCommit) RecordBlobs(ctx context.Context, userID, jobID string, blobs []app.JobBlob) ([]app.JobBlob, error) {
	orphaned, err := j.Jobs.RecordBlobs(ctx, userID, jobID, blobs)
	if *j.calls++; err == nil && *j.calls == j.nth {
		return nil, errors.New("connection reset")
	}
	return orphaned, err
}

// The first of two files of one name is in an earlier batch than the second,
// and the database does not get to say that it was replaced.
func TestReplacedMediaIsNotForgottenWhenTheAnswerIsLost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		blobs := newMemBlobs()
		a := newImportApp(t, blobs)
		calls := 0
		a.Worker.Jobs = lostCommit{a.Worker.Jobs, &calls, 2}
		var members [][2]string
		for i := range 999 {
			members = append(members, [2]string{fmt.Sprintf("a%04d.jpg", i), "s"})
		}
		members = append(members, [2]string{"b.jpg", strings.Repeat("B", 5000)}, [2]string{"b.jpg", "22"})
		runMedia(t, a, blobs, zipInOrder(t, members...), 1+5000+2, 3)
		if calls != 3 {
			t.Errorf("%d calls, want 3: the test is not about what it says", calls)
		}
	})
}

// refusingBlobs takes no media, and reads nothing of it.
type refusingBlobs struct{ *memBlobs }

func (b refusingBlobs) Put(ctx context.Context, userID, key string, r io.Reader) error {
	if strings.Contains(key, "/sha256/") {
		return errors.New("store down")
	}
	return b.memBlobs.Put(ctx, userID, key, r)
}

// Media that may be stored keeps its size when a second run fails before it
// reads any of it.
func TestUnconfirmedMediaKeepsItsSize(t *testing.T) {
	ctx := context.Background()
	blobs := newMemBlobs()
	a := newImportApp(t, blobs)
	job, err := a.Import.Enqueue(ctx, app.ImportSpec{UserID: "u1", Source: "reddit", Parts: stageZips(t, a, "u1", zipInOrder(t, [2]string{"x.jpg", "12345"}))})
	if err != nil {
		t.Fatal(err)
	}
	for i, store := range []app.Blobs{lostAnswer{blobs}, refusingBlobs{blobs}} {
		if i > 0 {
			if _, err := a.Import.ReprocessJob(ctx, "u1", job.ID); err != nil {
				t.Fatal(err)
			}
		}
		a.Worker.Blobs = store
		if did, err := a.Worker.ProcessNext(ctx); err != nil || !did {
			t.Fatal(did, err)
		}
		if use, err := a.Import.Jobs.Usage(ctx, "u1"); err != nil || use.BlobBytes != 5 {
			t.Errorf("run %d: BlobBytes = %d, %v; want 5", i+1, use.BlobBytes, err)
		}
	}
}

// meanwhileBlobs calls after the first deletion of a file that is not an archive.
type meanwhileBlobs struct {
	*memBlobs
	once      *sync.Once
	meanwhile func()
}

func (b meanwhileBlobs) Delete(ctx context.Context, userID, key string) error {
	if strings.Contains(key, "/sha256/") {
		defer b.once.Do(b.meanwhile)
	}
	return b.memBlobs.Delete(ctx, userID, key)
}

// Whatever happens to another import while one is being deleted, no file is left
// once all imports are deleted.
func TestDeletingAnImportWhileOthersChangeLeavesNothing(t *testing.T) {
	ctx := context.Background()
	for name, meanwhile := range map[string]func(t *testing.T, a *app.App, imports app.ImportService, first, second string){
		"the other import is deleted": func(t *testing.T, _ *app.App, imports app.ImportService, _, second string) {
			if _, err := imports.DeleteJob(ctx, "u1", second); err != nil {
				t.Error(err)
			}
		},
		"the other import runs again and is deleted": func(t *testing.T, a *app.App, imports app.ImportService, _, second string) {
			run(t, a, second)
			if _, err := imports.DeleteJob(ctx, "u1", second); err != nil {
				t.Error(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			blobs := newMemBlobs()
			a := newImportApp(t, blobs)
			enqueue := func(file string) string {
				job, err := a.Import.Enqueue(ctx, app.ImportSpec{UserID: "u1", Source: "reddit", Parts: stageZips(t, a, "u1", zipInOrder(t, [2]string{"x.jpg", "123"}, [2]string{file, file}))})
				if err != nil {
					t.Fatal(err)
				}
				return job.ID
			}
			first, second := enqueue("1.jpg"), enqueue("2.jpg")
			for range 2 {
				if did, err := a.Worker.ProcessNext(ctx); err != nil || !did {
					t.Fatal(did, err)
				}
			}
			imports := a.Import
			imports.Blobs = meanwhileBlobs{blobs, &sync.Once{}, func() { meanwhile(t, a, a.Import, first, second) }}
			if _, err := imports.DeleteJob(ctx, "u1", first); err != nil {
				t.Fatal(err)
			}
			for _, id := range []string{first, second} { // what the user still sees
				if _, err := a.Import.DeleteJob(ctx, "u1", id); err != nil && !errors.Is(err, app.ErrNotFound) {
					t.Fatal(err)
				}
			}
			if left := blobs.keys(); len(left) != 0 {
				t.Errorf("%v survived the deletion of every import", left)
			}
		})
	}
}

// A queued import that a worker ran while it was being deleted is still listed,
// with all the run stored, and goes with the next deletion.
func TestAnImportThatRanWhileItWasDeletedStays(t *testing.T) {
	ctx := context.Background()
	blobs := newMemBlobs()
	a := newImportApp(t, blobs)
	job, err := a.Import.Enqueue(ctx, app.ImportSpec{UserID: "u1", Source: "reddit", Parts: stageZips(t, a, "u1", zipInOrder(t, [2]string{"x.jpg", "123"}))})
	if err != nil {
		t.Fatal(err)
	}
	imports := a.Import
	// Its events are gone by then, the archive and the media are not.
	imports.Events = deletedEvents{a.Import.Events, func() {
		if did, err := a.Worker.ProcessNext(ctx); err != nil || !did {
			t.Error(did, err)
		}
	}}
	if _, err := imports.DeleteJob(ctx, "u1", job.ID); !errors.Is(err, app.ErrJobBusy) {
		t.Errorf("DeleteJob = %v; want ErrJobBusy", err)
	}
	if got, err := a.Import.GetJob(ctx, "u1", job.ID); err != nil || got.Status != domain.JobDone {
		t.Fatalf("the import is %q, %v; want done", got.Status, err)
	}
	if _, err := a.Import.DeleteJob(ctx, "u1", job.ID); err != nil {
		t.Fatal(err)
	}
	if left := blobs.keys(); len(left) != 0 {
		t.Errorf("%v survived the deletion", left)
	}
}

// deletedEvents calls after the deletion of an import's events.
type deletedEvents struct {
	app.EventRepository
	then func()
}

func (e deletedEvents) DeleteByImport(ctx context.Context, userID, jobID string) (int, error) {
	n, err := e.EventRepository.DeleteByImport(ctx, userID, jobID)
	e.then()
	return n, err
}

// stuckMedia cannot delete media.
type stuckMedia struct{ *memBlobs }

func (b stuckMedia) Delete(ctx context.Context, userID, key string) error {
	if strings.Contains(key, "/sha256/") {
		return errors.New("object store down")
	}
	return b.memBlobs.Delete(ctx, userID, key)
}

func TestMediaThatCouldNotBeDeletedStillCounts(t *testing.T) {
	ctx := context.Background()
	blobs := newMemBlobs()
	a := newImportApp(t, blobs)
	job, err := a.Import.Enqueue(ctx, app.ImportSpec{UserID: "u1", Source: "reddit", Parts: stageZips(t, a, "u1", zipInOrder(t, [2]string{"x.jpg", "123"}))})
	if err != nil {
		t.Fatal(err)
	}
	if did, err := a.Worker.ProcessNext(ctx); err != nil || !did {
		t.Fatal(did, err)
	}
	imports := a.Import
	imports.Blobs = stuckMedia{blobs}
	if _, err := imports.DeleteJob(ctx, "u1", job.ID); err == nil {
		t.Error("DeleteJob succeeded with a file still stored")
	}
	if use, err := a.Import.Jobs.Usage(ctx, "u1"); err != nil || use.BlobBytes != 3 {
		t.Errorf("BlobBytes = %d, %v; want 3", use.BlobBytes, err)
	}
	if _, err := a.Import.DeleteJob(ctx, "u1", job.ID); err != nil {
		t.Fatal(err)
	}
	if left := blobs.keys(); len(left) != 0 {
		t.Errorf("%v survived the second deletion", left)
	}
}

func run(t *testing.T, a *app.App, id string) {
	t.Helper()
	if _, err := a.Import.ReprocessJob(context.Background(), "u1", id); err != nil {
		t.Error(err)
	}
	if did, err := a.Worker.ProcessNext(context.Background()); err != nil || !did {
		t.Error(did, err)
	}
}
