package savefs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/vfs/vfstest"
)

// The Android app reaches some emulator folders only through the Storage
// Access Framework, which renames within one folder and nothing else.
// These run Dir and Files through such a mount.

func TestDirReplaceThroughMount(t *testing.T) {
	disk := t.TempDir()
	write(t, filepath.Join(disk, "acc", "a.bin"), "old a")
	write(t, filepath.Join(disk, "acc", "stale.bin"), "remove me")
	root, mnt := vfstest.Mount(t, disk)
	d := Dir{Areas: map[string]string{"account": filepath.Join(root, "acc"), "device": filepath.Join(root, "dev")}, Cache: NewHashCache()}

	want, _ := manifest.New([]manifest.Entry{
		{Path: "account/a.bin", Size: 5, SHA256: hashOf("new a")},
		{Path: "account/dir/b.bin", Size: 1, SHA256: hashOf("b")},
		{Path: "device/c.bin", Size: 1, SHA256: hashOf("c")},
	})
	if err := d.Replace(want, fetchFrom("new a", "b", "c")); err != nil {
		t.Fatal(err)
	}
	if mnt.Renames == 0 {
		t.Fatal("Replace wrote in place instead of swapping")
	}
	got, err := d.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	if got.Hash() != want.Hash() {
		t.Fatalf("after replace:\n%s\nwant:\n%s", got.Canonical(), want.Canonical())
	}
	if b, _ := os.ReadFile(filepath.Join(disk, "acc", "dir", "b.bin")); string(b) != "b" {
		t.Fatalf("b.bin on disk = %q", b)
	}
	if _, err := os.Stat(filepath.Join(disk, "acc", "stale.bin")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("stale file survived")
	}
	entries, _ := os.ReadDir(disk)
	if len(entries) != 2 {
		t.Fatalf("leftovers next to the areas: %v", entries)
	}
}

func TestDirRecoverThroughMount(t *testing.T) {
	disk := t.TempDir()
	// A swap stopped after moving the old save aside.
	write(t, filepath.Join(disk, "acc"+oldSuffix, "a.bin"), "old")
	write(t, filepath.Join(disk, "acc"+newSuffix, "a.bin"), "half")
	root, _ := vfstest.Mount(t, disk)
	d := Dir{Areas: map[string]string{"account": filepath.Join(root, "acc")}}

	m, err := d.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	if e := m.Entries(); len(e) != 1 || e[0].SHA256 != hashOf("old") {
		t.Fatalf("entries = %+v", e)
	}
	entries, _ := os.ReadDir(disk)
	if len(entries) != 1 || entries[0].Name() != "acc" {
		t.Fatalf("after recovery: %v", entries)
	}
}

func TestFilesReplaceThroughMount(t *testing.T) {
	disk := t.TempDir()
	write(t, filepath.Join(disk, "mGBA", "Pokemon.srm"), "srm-v1")
	write(t, filepath.Join(disk, "mGBA", "Pokemon.rtc"), "rtc-v1")
	write(t, filepath.Join(disk, "mGBA", "Other.srm"), "untouched")
	root, _ := vfstest.Mount(t, disk)
	f := &Files{Root: root, Paths: []string{"account/mGBA/Pokemon.srm", "account/mGBA/Pokemon.rtc"}, Cache: NewHashCache()}

	next, _ := manifest.New([]manifest.Entry{
		{Path: "account/mGBA/Pokemon.srm", Size: 6, SHA256: hashOf("srm-v2")},
		{Path: "account/GBA/New.srm", Size: 3, SHA256: hashOf("new")},
	})
	if err := f.Replace(next, fetchFrom("srm-v2", "new")); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]string{"mGBA/Pokemon.srm": "srm-v2", "GBA/New.srm": "new", "mGBA/Other.srm": "untouched"} {
		if b, _ := os.ReadFile(filepath.Join(disk, p)); string(b) != want {
			t.Errorf("%s = %q, want %q", p, b, want)
		}
	}
	if _, err := os.Stat(filepath.Join(disk, "mGBA", "Pokemon.rtc")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("dropped companion file survived")
	}
	entries, _ := os.ReadDir(filepath.Join(disk, "mGBA"))
	if len(entries) != 2 {
		t.Fatalf("leftovers: %v", entries)
	}

	// An interrupted commit: the old file sits aside and the new one never
	// moved in.
	write(t, filepath.Join(disk, "mGBA", "Other.srm"+oldSuffix), "aside")
	os.Remove(filepath.Join(disk, "mGBA", "Other.srm"))
	write(t, filepath.Join(disk, "mGBA", "Other.srm"+newSuffix), "staged")
	if err := RecoverFiles(root); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(disk, "mGBA", "Other.srm")); string(b) != "aside" {
		t.Fatalf("recovered = %q", b)
	}
	if _, err := os.Stat(filepath.Join(disk, "mGBA", "Other.srm"+newSuffix)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("staging leftover survived")
	}
}
