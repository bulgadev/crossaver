package savefs

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bulgadev/crossaver/internal/manifest"
)

func write(t *testing.T, p, content string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// fetchFrom serves blobs from a map of content by hash.
func fetchFrom(contents ...string) Fetcher {
	byHash := map[string]string{}
	for _, c := range contents {
		byHash[hashOf(c)] = c
	}
	return func(h string) (io.ReadCloser, error) {
		c, ok := byHash[h]
		if !ok {
			return nil, errors.New("no such blob")
		}
		return io.NopCloser(strings.NewReader(c)), nil
	}
}

func TestManifestAndReplace(t *testing.T) {
	root := t.TempDir()
	d := Dir{Areas: map[string]string{"account": filepath.Join(root, "acc"), "device": filepath.Join(root, "dev")}}
	write(t, filepath.Join(root, "acc", "a.bin"), "old a")
	write(t, filepath.Join(root, "acc", "stale.bin"), "remove me")

	m, err := d.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Entries()) != 2 {
		t.Fatalf("entries: %+v", m.Entries())
	}

	want, _ := manifest.New([]manifest.Entry{
		{Path: "account/a.bin", Size: 5, SHA256: hashOf("new a")},
		{Path: "account/dir/b.bin", Size: 1, SHA256: hashOf("b")},
		{Path: "device/c.bin", Size: 1, SHA256: hashOf("c")},
	})
	if err := d.Replace(want, fetchFrom("new a", "b", "c")); err != nil {
		t.Fatal(err)
	}
	got, err := d.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	if got.Hash() != want.Hash() {
		t.Fatalf("after replace:\n%s\nwant:\n%s", got.Canonical(), want.Canonical())
	}
	if _, err := os.Stat(filepath.Join(root, "acc", "stale.bin")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("stale file survived")
	}
}

func TestFailedFetchChangesNothing(t *testing.T) {
	root := t.TempDir()
	d := Dir{Areas: map[string]string{"account": filepath.Join(root, "acc")}}
	write(t, filepath.Join(root, "acc", "a.bin"), "keep me")
	before, _ := d.Manifest()

	want, _ := manifest.New([]manifest.Entry{{Path: "account/a.bin", Size: 3, SHA256: hashOf("new")}})
	if err := d.Replace(want, fetchFrom()); err == nil {
		t.Fatal("replace succeeded without blobs")
	}
	after, _ := d.Manifest()
	if after.Hash() != before.Hash() {
		t.Fatal("a failed replace changed the save")
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 1 {
		t.Fatalf("leftovers: %v", entries)
	}
}

func TestRecoverInterruptedSwap(t *testing.T) {
	root := t.TempDir()
	acc := filepath.Join(root, "acc")
	d := Dir{Areas: map[string]string{"account": acc}}

	// Crash after root -> root.old, before staged -> root.
	write(t, filepath.Join(acc+oldSuffix, "a.bin"), "old content")
	write(t, filepath.Join(acc+newSuffix, "a.bin"), "half staged")
	m, err := d.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Entries()) != 1 || m.Entries()[0].SHA256 != hashOf("old content") {
		t.Fatalf("old save not restored: %+v", m.Entries())
	}

	// Crash after staged -> root, before root.old was deleted.
	write(t, filepath.Join(acc+oldSuffix, "a.bin"), "older content")
	m, _ = d.Manifest()
	if m.Entries()[0].SHA256 != hashOf("old content") {
		t.Fatal("finished swap was undone")
	}
	if _, err := os.Stat(acc + oldSuffix); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("old folder left behind")
	}
}

func TestMissingAreaIsEmpty(t *testing.T) {
	d := Dir{Areas: map[string]string{"account": filepath.Join(t.TempDir(), "never-created")}}
	m, err := d.Manifest()
	if err != nil || !m.Empty() {
		t.Fatalf("%+v %v", m, err)
	}
}
