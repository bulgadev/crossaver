package blobstore

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"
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
	if _, err := s.Put(h, strings.NewReader("hello save"), 1<<20); err != nil {
		t.Fatal(err)
	}
	// Idempotent.
	if _, err := s.Put(h, strings.NewReader("hello save"), 1<<20); err != nil {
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
	if _, err := s.Put(h, strings.NewReader("something else"), 1<<20); !errors.Is(err, ErrHashMismatch) {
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
	if _, err := s.Put(h, strings.NewReader("stored"), 1<<20); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(h, strings.NewReader(""), 1<<20); !errors.Is(err, ErrHashMismatch) {
		t.Fatalf("empty re-upload: %v", err)
	}
	if _, err := s.Put(h, strings.NewReader("stored and more"), 6); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized re-upload: %v", err)
	}
}

func TestPutLimit(t *testing.T) {
	s, _ := Open(t.TempDir())
	body := strings.Repeat("x", 100)
	if _, err := s.Put(hashOf(body), strings.NewReader(body), 99); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v", err)
	}
	if _, err := s.Put(hashOf(body), strings.NewReader(body), 100); err != nil {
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

func TestAdd(t *testing.T) {
	s, _ := Open(t.TempDir())
	for range 2 { // the second time it's already there
		h, n, err := s.Add(strings.NewReader("from the panel"), 100)
		if err != nil || h != hashOf("from the panel") || n != 14 || !s.Has(h) {
			t.Fatalf("Add: %s %d %v", h, n, err)
		}
	}
	if _, _, err := s.Add(strings.NewReader("too long"), 3); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("over the limit: %v", err)
	}
}

func TestGC(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	add := func(content string, at time.Time) string {
		t.Helper()
		h, _, err := s.Add(strings.NewReader(content), 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(s.path(h), at, at); err != nil {
			t.Fatal(err)
		}
		return h
	}
	kept, unused, recent := add("kept", old), add("unused", old), add("recent", time.Now())
	stale, _ := s.TempFile()
	stale.Close()
	os.Chtimes(stale.Name(), old, old)
	fresh, _ := s.TempFile()
	fresh.Close()

	n, err := s.GC(map[string]bool{kept: true}, time.Hour)
	if err != nil || n != 2 {
		t.Fatalf("GC removed %d, %v; want the unused blob and the stale temp file", n, err)
	}
	for h, want := range map[string]bool{kept: true, unused: false, recent: true} {
		if s.Has(h) != want {
			t.Errorf("Has(%s) = %v, want %v", h[:8], !want, want)
		}
	}
	if _, err := os.Stat(fresh.Name()); err != nil {
		t.Errorf("fresh temp file: %v", err)
	}

	// Uploading a blob again gives it a new grace period.
	unused = add("unused", old)
	if _, err := s.Put(unused, strings.NewReader("unused"), 1<<20); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.GC(map[string]bool{kept: true}, time.Hour); n != 0 || !s.Has(unused) {
		t.Fatalf("GC after a fresh upload removed %d, blob there: %v", n, s.Has(unused))
	}
}
