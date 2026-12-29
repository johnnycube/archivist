package blob

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/johnnycube/archivist/internal/app"
)

func TestFSWriteOnce(t *testing.T) {
	ctx := context.Background()
	f := NewFS(t.TempDir())

	if err := f.Put(ctx, "user-1", "media/a.jpg", bytes.NewReader([]byte("original"))); err != nil {
		t.Fatal(err)
	}
	if err := f.Put(ctx, "user-1", "media/a.jpg", bytes.NewReader([]byte("MUTATED"))); err != nil {
		t.Fatal(err)
	}
	rc, err := f.Open(ctx, "user-1", "media/a.jpg")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	rc.Close()
	if string(got) != "original" {
		t.Errorf("content = %q, want the original (immutable)", got)
	}
	if _, err := f.Open(ctx, "user-1", "missing"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing blob err = %v, want fs.ErrNotExist", err)
	}
}

// Exports are private: other users of the host must not be able to read a
// store that sits in a mounted directory, one written by v0.1.0 included.
func TestFSIsPrivate(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "blobs")
	old := filepath.Join(dir, "user-1", "00")
	if err := os.MkdirAll(old, 0o755); err != nil {
		t.Fatal(err)
	}
	f := NewFS(dir)
	if err := f.Protect(); err != nil {
		t.Fatal(err)
	}
	if err := f.Put(ctx, "user-1", "archives/j1.zip", bytes.NewReader([]byte("data"))); err != nil {
		t.Fatal(err)
	}
	stored := f.path("user-1", "archives/j1.zip")
	for path, want := range map[string]fs.FileMode{
		dir:                  0o700,
		filepath.Dir(stored): 0o700,
		stored:               0o400,
	} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s: mode %o, want %o", path, got, want)
		}
	}
}

// Account deletion: every blob of the user goes, nobody else's does, and a
// second call (the retry after a partial failure) is a no-op.
func TestFSDeleteUser(t *testing.T) {
	ctx := context.Background()
	f := NewFS(t.TempDir())
	for _, user := range []string{"user-1", "user-2"} {
		for _, key := range []string{"archives/j1.zip", "reddit/media/a.jpg"} {
			if err := f.Put(ctx, user, key, bytes.NewReader([]byte("data"))); err != nil {
				t.Fatal(err)
			}
		}
	}
	for i := 0; i < 2; i++ {
		if err := f.DeleteUser(ctx, "user-1"); err != nil {
			t.Fatalf("DeleteUser (call %d): %v", i+1, err)
		}
	}
	if _, err := f.Open(ctx, "user-1", "archives/j1.zip"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("deleted user's blob err = %v, want fs.ErrNotExist", err)
	}
	rc, err := f.Open(ctx, "user-2", "archives/j1.zip")
	if err != nil {
		t.Fatalf("another user's blob was deleted: %v", err)
	}
	rc.Close()
	if err := f.DeleteUser(ctx, ""); err != nil {
		t.Errorf("DeleteUser(\"\") = %v, want a no-op", err)
	}
	if rc, err := f.Open(ctx, "user-2", "reddit/media/a.jpg"); err != nil {
		t.Errorf("DeleteUser(\"\") removed other users' blobs: %v", err)
	} else {
		rc.Close()
	}
}

// A Put to an existing key must not read: the import worker counts what a
// Put reads as written (the storage quota).
func TestFSPutToAnExistingKeyDoesNotRead(t *testing.T) {
	ctx := context.Background()
	s := NewFS(t.TempDir())
	if err := s.Put(ctx, "u1", "k", strings.NewReader("first")); err != nil {
		t.Fatal(err)
	}
	r := strings.NewReader("second")
	if err := s.Put(ctx, "u1", "k", r); err != nil {
		t.Fatal(err)
	}
	if r.Len() != len("second") {
		t.Errorf("Put to an existing key read %d bytes", len("second")-r.Len())
	}
}

// A nearly full disk refuses writes — before the first byte and while a large
// blob is written — and leaves nothing behind.
func TestFSKeepsMinFree(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	free := uint64(10 << 30)
	s := &FS{Dir: dir, MinFree: 1 << 30, free: func(string) (uint64, bool) { return free, true }}
	if err := s.Put(ctx, "u1", "fits", strings.NewReader("data")); err != nil {
		t.Fatal(err)
	}

	free = 1<<30 - 1
	if err := s.Put(ctx, "u1", "refused", strings.NewReader("data")); !errors.Is(err, app.ErrInsufficientStorage) {
		t.Errorf("Put on a full disk = %v; want ErrInsufficientStorage", err)
	}
	// What is there already needs no space.
	if err := s.Put(ctx, "u1", "fits", strings.NewReader("data")); err != nil {
		t.Errorf("Put to an existing key on a full disk = %v", err)
	}

	// The disk fills up while a blob is written.
	free = 10 << 30
	big := &fillingReader{left: 3 * spaceCheckEvery, onRead: func(read int) {
		if read > spaceCheckEvery {
			free = 0
		}
	}}
	if err := s.Put(ctx, "u1", "big", big); !errors.Is(err, app.ErrInsufficientStorage) {
		t.Errorf("Put while the disk fills up = %v; want ErrInsufficientStorage", err)
	}
	if big.left == 0 {
		t.Error("the whole blob was written although the disk was full")
	}
	free = 10 << 30
	for _, key := range []string{"refused", "big"} {
		if _, err := s.Open(ctx, "u1", key); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Open(%q) after a refused Put = %v; want not exist", key, err)
		}
	}
	var leftovers []string
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, _ error) error {
		if d != nil && !d.IsDir() && strings.HasPrefix(d.Name(), ".blob-") {
			leftovers = append(leftovers, p)
		}
		return nil
	})
	if len(leftovers) != 0 {
		t.Errorf("temporary files left behind: %v", leftovers)
	}

	// Unknown free space and MinFree 0 skip the check.
	s.free = func(string) (uint64, bool) { return 0, false }
	if err := s.Put(ctx, "u1", "unknown", strings.NewReader("data")); err != nil {
		t.Errorf("Put with unknown free space = %v", err)
	}
	off := &FS{Dir: dir, free: func(string) (uint64, bool) { return 0, true }}
	if err := off.Put(ctx, "u1", "off", strings.NewReader("data")); err != nil {
		t.Errorf("Put with MinFree 0 = %v", err)
	}
}

// fillingReader yields left zero bytes and reports how many were read so far.
type fillingReader struct {
	left, read int
	onRead     func(read int)
}

func (f *fillingReader) Read(p []byte) (int, error) {
	if f.left == 0 {
		return 0, io.EOF
	}
	n := min(len(p), f.left)
	clear(p[:n])
	f.left -= n
	f.read += n
	f.onRead(f.read)
	return n, nil
}
