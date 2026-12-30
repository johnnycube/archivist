package app_test

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
		[2]string{strings.Repeat("n", 6000) + ".jpg", "55555"}), 2+3+5, 3)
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
