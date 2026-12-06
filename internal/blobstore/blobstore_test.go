package blobstore

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"testing"
)

func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestPutAndOpen(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := hashOf("hello save")
	if s.Has(h) {
		t.Fatal("empty store has blob")
	}
	if err := s.Put(h, strings.NewReader("hello save"), 1<<20); err != nil {
		t.Fatal(err)
	}
	// Idempotent.
	if err := s.Put(h, strings.NewReader("hello save"), 1<<20); err != nil {
		t.Fatal(err)
	}
	f, size, err := s.Open(h)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b, _ := io.ReadAll(f)
	if string(b) != "hello save" || size != int64(len(b)) {
		t.Fatalf("got %q (%d)", b, size)
	}
}

func TestPutRejectsWrongContent(t *testing.T) {
	s, _ := Open(t.TempDir())
	h := hashOf("expected")
	if err := s.Put(h, strings.NewReader("something else"), 1<<20); !errors.Is(err, ErrHashMismatch) {
		t.Fatalf("err = %v", err)
	}
	if s.Has(h) {
		t.Fatal("mismatched blob was stored")
	}
}

// A second upload of a stored blob must still carry the right bytes: the
// server treats a correct upload as proof of having the content.
func TestPutOfStoredBlobIsChecked(t *testing.T) {
	s, _ := Open(t.TempDir())
	h := hashOf("stored")
	if err := s.Put(h, strings.NewReader("stored"), 1<<20); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(h, strings.NewReader(""), 1<<20); !errors.Is(err, ErrHashMismatch) {
		t.Fatalf("empty re-upload: %v", err)
	}
	if err := s.Put(h, strings.NewReader("stored and more"), 6); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized re-upload: %v", err)
	}
}

func TestPutLimit(t *testing.T) {
	s, _ := Open(t.TempDir())
	body := strings.Repeat("x", 100)
	if err := s.Put(hashOf(body), strings.NewReader(body), 99); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v", err)
	}
	if err := s.Put(hashOf(body), strings.NewReader(body), 100); err != nil {
		t.Fatalf("exact limit: %v", err)
	}
}

func TestOpenMissing(t *testing.T) {
	s, _ := Open(t.TempDir())
	if _, _, err := s.Open(hashOf("nope")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	if _, _, err := s.Open("../../etc/passwd"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("path escape: err = %v", err)
	}
}
