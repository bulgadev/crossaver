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
	"os"
	"path/filepath"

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

// Put stores the content of r under hash. It reads at most limit bytes.
func (s *Store) Put(hash string, r io.Reader, limit int64) error {
	if !manifest.IsHash(hash) {
		return fmt.Errorf("blobstore: bad hash %q", hash)
	}
	if s.Has(hash) {
		// The stored blob is already these bytes, but the upload is still
		// read and checked: the server uses a correct upload as proof that
		// the uploader has the content, not just its hash.
		return check(hash, r, limit)
	}

	tmp, err := os.CreateTemp(filepath.Join(s.root, "tmp"), "put-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename

	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(r, limit+1))
	if err != nil {
		tmp.Close()
		return err
	}
	if n > limit {
		tmp.Close()
		return ErrTooLarge
	}
	if hex.EncodeToString(h.Sum(nil)) != hash {
		tmp.Close()
		return ErrHashMismatch
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	dst := s.path(hash)
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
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
	if s.Has(hash) {
		return hash, n, nil
	}
	dst := s.path(hash)
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return "", 0, err
	}
	return hash, n, os.Rename(tmp.Name(), dst)
}

// check hashes r without storing it.
func check(hash string, r io.Reader, limit int64) error {
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(r, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return ErrTooLarge
	}
	if hex.EncodeToString(h.Sum(nil)) != hash {
		return ErrHashMismatch
	}
	return nil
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
