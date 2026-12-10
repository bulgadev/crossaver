// Package blobstore keeps file contents on disk, addressed by SHA-256.
//
// A blob is written to a temporary file, hashed on the way in, and renamed
// into place only if the hash matches the one the client claimed. A blob
// that exists is therefore always intact, and writing the same blob twice is
// harmless.
package blobstore

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/bulgadev/crossaver/internal/manifest"
)

// ErrHashMismatch means the uploaded bytes do not hash to the claimed value.
var ErrHashMismatch = errors.New("blobstore: content does not match its hash")

// ErrTooLarge means the upload exceeded the size limit.
var ErrTooLarge = errors.New("blobstore: blob too large")

// ErrNotFound means there is no blob with that hash.
var ErrNotFound = errors.New("blobstore: not found")

// Store is a directory of blobs laid out as ab/cd/<hash>.
type Store struct {
	root string

	// mu orders GC's removals against uploads: an upload either finds the
	// blob gone and writes it again, or refreshes its time first, so GC
	// leaves it alone.
	mu sync.RWMutex
}

// Open creates the directory if needed.
func Open(root string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(root, "tmp"), 0o750); err != nil {
		return nil, err
	}
	return &Store{root: root}, nil
}

func (s *Store) path(hash string) string {
	return filepath.Join(s.root, hash[0:2], hash[2:4], hash)
}

// Has reports whether the blob exists.
func (s *Store) Has(hash string) bool {
	if !manifest.IsHash(hash) {
		return false
	}
	_, err := os.Stat(s.path(hash))
	return err == nil
}

// Put stores the content of r under hash and returns its size. It reads
// at most limit bytes.
func (s *Store) Put(hash string, r io.Reader, limit int64) (int64, error) {
	if !manifest.IsHash(hash) {
		return 0, fmt.Errorf("blobstore: bad hash %q", hash)
	}
	if s.touch(hash) {
		// The stored blob is already these bytes, but the upload is still
		// read and checked: the server uses a correct upload as proof that
		// the uploader has the content, not just its hash.
		return check(hash, r, limit)
	}

	tmp, err := os.CreateTemp(filepath.Join(s.root, "tmp"), "put-*")
	if err != nil {
		return 0, err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename

	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(r, limit+1))
	if err != nil {
		tmp.Close()
		return 0, err
	}
	if n > limit {
		tmp.Close()
		return 0, ErrTooLarge
	}
	if hex.EncodeToString(h.Sum(nil)) != hash {
		tmp.Close()
		return 0, ErrHashMismatch
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return 0, err
	}
	if err := tmp.Close(); err != nil {
		return 0, err
	}
	return n, s.place(tmp.Name(), hash)
}

// touch reports whether the blob exists, and if it does, marks it as just
// used, so GC gives it its full grace period again.
func (s *Store) touch(hash string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := time.Now()
	return os.Chtimes(s.path(hash), now, now) == nil
}

// place moves a finished temporary file into place as hash.
func (s *Store) place(tmp, hash string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	dst := s.path(hash)
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

// TempFile creates a scratch file next to the blobs, for content that
// has to be kept whole for a moment, such as a zip being unpacked. The
// caller removes it.
func (s *Store) TempFile() (*os.File, error) {
	return os.CreateTemp(filepath.Join(s.root, "tmp"), "scratch-*")
}

// Add stores the content of r, whatever it hashes to, and returns the
// hash and size. It reads at most limit bytes. It is for content the
// server receives without a manifest, such as an upload in the panel.
func (s *Store) Add(r io.Reader, limit int64) (string, int64, error) {
	tmp, err := os.CreateTemp(filepath.Join(s.root, "tmp"), "add-*")
	if err != nil {
		return "", 0, err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename

	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(r, limit+1))
	if err == nil && n > limit {
		err = ErrTooLarge
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", 0, err
	}
	hash := hex.EncodeToString(h.Sum(nil))
	if s.touch(hash) {
		return hash, n, nil
	}
	return hash, n, s.place(tmp.Name(), hash)
}

// check hashes r without storing it.
func check(hash string, r io.Reader, limit int64) (int64, error) {
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(r, limit+1))
	if err != nil {
		return 0, err
	}
	if n > limit {
		return 0, ErrTooLarge
	}
	if hex.EncodeToString(h.Sum(nil)) != hash {
		return 0, ErrHashMismatch
	}
	return n, nil
}

// Open returns the blob's content and size.
func (s *Store) Open(hash string) (io.ReadSeekCloser, int64, error) {
	if !manifest.IsHash(hash) {
		return nil, 0, ErrNotFound
	}
	f, err := os.Open(s.path(hash))
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, st.Size(), nil
}

// GC removes the blobs not in keep and the temporary files, but only those
// untouched for olderThan: an upload in progress, or one whose commit is
// still to come, is newer than that. It returns how many files it removed.
func (s *Store) GC(keep map[string]bool, olderThan time.Duration) (int, error) {
	cutoff := time.Now().Add(-olderThan)
	removed := 0
	tmp := filepath.Join(s.root, "tmp")
	err := filepath.WalkDir(s.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if filepath.Dir(path) != tmp && (!manifest.IsHash(d.Name()) || keep[d.Name()]) {
			return nil
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) || (err == nil && info.ModTime().After(cutoff)) {
			return nil
		}
		if err == nil {
			err = os.Remove(path)
		}
		if err != nil {
			return err
		}
		removed++
		return nil
	})
	return removed, err
}
