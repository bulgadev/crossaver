package vfs_test

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/bulgadev/crossaver/internal/vfs"
	"github.com/bulgadev/crossaver/internal/vfs/vfstest"
)

func mkfile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func walk(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := vfs.WalkDir(root, func(p string, de fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if de.Name() == "skip" {
			return filepath.SkipDir
		}
		if de.IsDir() {
			rel += "/"
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestMountedCallsReachTheFolder(t *testing.T) {
	disk := t.TempDir()
	mkfile(t, filepath.Join(disk, "a", "b.txt"), "hello")
	mkfile(t, filepath.Join(disk, "a", "skip", "hidden.txt"), "x")
	mkfile(t, filepath.Join(disk, "c.txt"), "c")
	root, _ := vfstest.Mount(t, disk)

	st, err := vfs.Stat(filepath.Join(root, "a", "b.txt"))
	if err != nil || st.Size() != 5 {
		t.Fatalf("stat = %v, %v", st, err)
	}
	if _, err := vfs.Stat(filepath.Join(root, "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing: %v", err)
	}
	b, err := vfs.ReadFile(filepath.Join(root, "a", "b.txt"))
	if err != nil || string(b) != "hello" {
		t.Fatalf("read = %q, %v", b, err)
	}

	if got, want := walk(t, root), walk(t, disk); !slices.Equal(got, want) {
		t.Fatalf("walk through mount = %v, on disk = %v", got, want)
	}

	if err := vfs.MkdirAll(filepath.Join(root, "x", "y", "z")); err != nil {
		t.Fatal(err)
	}
	f, err := vfs.Create(filepath.Join(root, "x", "y", "z", "new.bin"))
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(f, "new")
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(disk, "x", "y", "z", "new.bin")); string(b) != "new" {
		t.Fatalf("on disk = %q", b)
	}

	if err := vfs.RemoveAll(filepath.Join(root, "x")); err != nil {
		t.Fatal(err)
	}
	if err := vfs.RemoveAll(filepath.Join(root, "x")); err != nil {
		t.Fatalf("removing a missing folder: %v", err)
	}
	if _, err := os.Stat(filepath.Join(disk, "x")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("x survived")
	}
}

func TestMountedRenameStaysInOneFolder(t *testing.T) {
	disk := t.TempDir()
	mkfile(t, filepath.Join(disk, "a", "f"), "f")
	mkfile(t, filepath.Join(disk, "a", "g"), "g")
	root, _ := vfstest.Mount(t, disk)

	if err := vfs.Rename(filepath.Join(root, "a", "f"), filepath.Join(root, "f")); err == nil {
		t.Fatal("rename across folders worked")
	}
	if err := vfs.Rename(filepath.Join(root, "a", "f"), filepath.Join(t.TempDir(), "f")); err == nil {
		t.Fatal("rename out of the mount worked")
	}
	if err := vfs.Rename(filepath.Join(root, "a", "f"), filepath.Join(root, "a", "g")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(disk, "a", "g")); string(b) != "f" {
		t.Fatalf("g = %q", b)
	}
}

func TestSameFile(t *testing.T) {
	disk := t.TempDir()
	mkfile(t, filepath.Join(disk, "f"), "f")
	root, _ := vfstest.Mount(t, disk)

	if !vfs.SameFile(filepath.Join(root, "f"), filepath.Join(root, ".", "f")) {
		t.Fatal("same mounted path differs")
	}
	if vfs.SameFile(filepath.Join(root, "f"), filepath.Join(disk, "f")) {
		t.Fatal("a mounted path and an OS path matched")
	}
	if !vfs.SameFile(filepath.Join(disk, "f"), filepath.Join(disk, ".", "f")) {
		t.Fatal("same OS path differs")
	}
}
