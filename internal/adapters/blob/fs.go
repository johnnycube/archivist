// Package blob implements app.Blobs on the local filesystem. Keys are hashed
// into per-user directories, so hostile archive member paths can never escape
// the store root. Single-node by design; an S3/MinIO adapter can replace it
// behind the same port for multi-node deploys.
package blob

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/johnnycube/archivist/internal/app"
	"github.com/johnnycube/archivist/internal/diskfree"
)

// DefaultMinFree is the free space Put insists on keeping on the store's
// filesystem.
const DefaultMinFree = 1 << 30

// FS is a filesystem-backed app.Blobs rooted at Dir.
type FS struct {
	Dir string
	// MinFree is the free space Put keeps on the filesystem, in bytes: a
	// write fails with app.ErrInsufficientStorage once less is free (0 =
	// no check). An import must not fill the disk the database and every
	// other user's imports live on. It is looked at before a write and
	// every spaceCheckEvery bytes, so a write can go that much below.
	// Platforms that cannot tell the free space skip the check.
	MinFree int64

	free func(dir string) (uint64, bool) // nil = diskfree.Bytes (tests)
}

// NewFS returns a blob store rooted at dir (created on demand) that keeps
// DefaultMinFree.
func NewFS(dir string) *FS { return &FS{Dir: dir, MinFree: DefaultMinFree} }

// spaceCheckEvery is how many bytes Put writes between two looks at the free
// space.
const spaceCheckEvery = 32 << 20

// checkSpace reports app.ErrInsufficientStorage when less than MinFree is
// free on the filesystem holding dir.
func (f *FS) checkSpace(dir string) error {
	if f.MinFree <= 0 {
		return nil
	}
	measure := f.free
	if measure == nil {
		measure = diskfree.Bytes
	}
	if free, ok := measure(dir); ok && free < uint64(f.MinFree) {
		return fmt.Errorf("blob store: %w (%d MiB free, %d MiB kept)", app.ErrInsufficientStorage, free>>20, f.MinFree>>20)
	}
	return nil
}

// spaceWriter looks at the free space every spaceCheckEvery bytes written.
type spaceWriter struct {
	w     io.Writer
	check func() error
	since int
}

func (s *spaceWriter) Write(p []byte) (int, error) {
	if s.since += len(p); s.since >= spaceCheckEvery {
		s.since = 0
		if err := s.check(); err != nil {
			return 0, err
		}
	}
	return s.w.Write(p)
}

var _ app.Blobs = (*FS)(nil)

// Protect creates the store's root and closes it to other users of the host.
// The root's mode alone does that for everything below it, so stores written
// by v0.1.0, which were readable by everybody, need no walk over their files.
func (f *FS) Protect() error {
	if err := os.MkdirAll(f.Dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(f.Dir, 0o700) //nolint:gosec // a directory: without the x bit its owner could not open it
}

func (f *FS) path(userID, key string) string {
	sum := sha256.Sum256([]byte(key))
	h := hex.EncodeToString(sum[:])
	// Shard by hash prefix to keep directories small at scale.
	return filepath.Join(f.Dir, sanitize(userID), h[:2], h)
}

// sanitize keeps user IDs path-safe (they are UUIDs, but never trust input).
func sanitize(s string) string {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-':
			out = append(out, r)
		default:
			out = append(out, '_')
		}
	}
	return string(out)
}

// Put stores the object once. If the key already exists the call is a no-op:
// ingested artifacts are immutable (see the app.Blobs contract).
func (f *FS) Put(ctx context.Context, userID, key string, r io.Reader) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dst := f.path(userID, key)
	if _, err := os.Stat(dst); err == nil {
		return nil // write-once: first import wins, re-imports never rewrite
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	check := func() error { return f.checkSpace(filepath.Dir(dst)) }
	if err := check(); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".blob-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(&spaceWriter{w: tmp, check: check}, r); err != nil {
		tmp.Close()
		return fmt.Errorf("write blob: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// Re-check to narrow the overwrite race, then make the object read-only,
	// for the owner alone: exports are private.
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	if err := os.Chmod(tmp.Name(), 0o400); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}

func (f *FS) Open(ctx context.Context, userID, key string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return os.Open(f.path(userID, key))
}

// Delete removes the object; a missing key is not an error.
func (f *FS) Delete(ctx context.Context, userID, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Remove(f.path(userID, key)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// DeleteUser removes everything stored for the user — their whole directory —
// and is a no-op when there is none.
func (f *FS) DeleteUser(ctx context.Context, userID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if userID == "" {
		return nil
	}
	return os.RemoveAll(filepath.Join(f.Dir, sanitize(userID)))
}
