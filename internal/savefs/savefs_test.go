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
	"time"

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

// FAT and exFAT keep mtimes in 2-second steps, so a quick second write of
// the same size looks unchanged. A hash taken that close to the mtime must
// not be trusted.
func TestHashCacheRacyWrite(t *testing.T) {
	p := filepath.Join(t.TempDir(), "game.srm")
	mtime := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	set := func(body string) {
		write(t, p, body)
		if err := os.Chtimes(p, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
	c := NewHashCache()
	clock := mtime.Add(time.Second)
	c.now = func() time.Time { return clock }

	set("save-1")
	if sum, _, _ := c.hash(p); sum != hashOf("save-1") {
		t.Fatal("first hash wrong")
	}
	set("save-2") // same size, same mtime, within the tick
	if sum, _, _ := c.hash(p); sum != hashOf("save-2") {
		t.Fatal("second write in the same mtime tick was missed")
	}

	// Once a hash was taken well after the mtime, the cache is trusted.
	clock = mtime.Add(10 * time.Second)
	c.hash(p)
	set("save-3")
	if sum, _, _ := c.hash(p); sum != hashOf("save-2") {
		t.Fatal("cache not used for a settled file")
	}
}

func TestDirRejectsCaseCollisions(t *testing.T) {
	acc := filepath.Join(t.TempDir(), "acc")
	write(t, filepath.Join(acc, "keep.bin"), "keep")
	d := Dir{Areas: map[string]string{"account": acc}}
	want, _ := manifest.New([]manifest.Entry{
		{Path: "account/Save.bin", Size: 1, SHA256: hashOf("x")},
		{Path: "account/save.bin", Size: 1, SHA256: hashOf("y")},
	})
	if err := d.Replace(want, fetchFrom("x", "y")); err == nil || !strings.Contains(err.Error(), "differ only in case") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(acc + newSuffix); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("staged before rejecting")
	}
}

func TestWindowsName(t *testing.T) {
	for rel, ok := range map[string]bool{
		"Snes9x/Super Mario World (USA).srm": true,
		"Card A/01-GALE-Replay.gci":          true,
		"Game (v1.1).srm":                    true,
		"CONSOLE.srm":                        true,
		"COM0.srm":                           true,
		"Re:Zero.srm":                        false,
		"game.srm:stream":                    false,
		"dir./game.srm":                      false,
		"game.srm ":                          false,
		"con":                                false,
		"saves/NUL.srm":                      false,
		"Aux .txt":                           false,
		"lpt9":                               false,
		"COM1.srm":                           false,
		"what?.srm":                          false,
	} {
		if err := windowsName(rel); (err == nil) != ok {
			t.Errorf("windowsName(%q) = %v, want ok=%v", rel, err, ok)
		}
	}
}
