// Package vfstest is a vfs.FS over a real folder that keeps the rules of
// Android's Storage Access Framework, so tests can run layouts and savefs
// through a mount the way the Android app does.
package vfstest

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"testing"

	"github.com/bulgadev/crossaver/internal/vfs"
)

// Dir serves the folder at Root.
type Dir struct {
	Root string
	// Renames counts calls to Rename, so tests can check a swap happened.
	Renames int
}

// Mount mounts a Dir for dir at a virtual path for the length of the test
// and returns that path.
func Mount(t testing.TB, dir string) (string, *Dir) {
	t.Helper()
	root := filepath.Join(string(filepath.Separator), "vfstest", filepath.Base(t.TempDir()))
	d := &Dir{Root: dir}
	vfs.Mount(root, d)
	t.Cleanup(func() { vfs.Unmount(root) })
	return root, d
}

func (d *Dir) full(name string) (string, error) {
	if !fs.ValidPath(name) {
		return "", fs.ErrInvalid
	}
	return filepath.Join(d.Root, filepath.FromSlash(name)), nil
}

func (d *Dir) Stat(name string) (fs.FileInfo, error) {
	p, err := d.full(name)
	if err != nil {
		return nil, err
	}
	return os.Stat(p)
}

func (d *Dir) ReadDir(name string) ([]fs.DirEntry, error) {
	p, err := d.full(name)
	if err != nil {
		return nil, err
	}
	return os.ReadDir(p)
}

func (d *Dir) Open(name string) (io.ReadCloser, error) {
	p, err := d.full(name)
	if err != nil {
		return nil, err
	}
	return os.Open(p)
}

func (d *Dir) Create(name string) (vfs.File, error) {
	p, err := d.full(name)
	if err != nil {
		return nil, err
	}
	return os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
}

func (d *Dir) Mkdir(name string) error {
	p, err := d.full(name)
	if err != nil {
		return err
	}
	return os.Mkdir(p, 0o755)
}

func (d *Dir) Remove(name string) error {
	p, err := d.full(name)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(p); err != nil {
		return err
	}
	return os.RemoveAll(p)
}

func (d *Dir) Rename(oldname, newname string) error {
	if path.Dir(oldname) != path.Dir(newname) {
		return errors.New("vfstest: rename across folders")
	}
	from, err := d.full(oldname)
	if err != nil {
		return err
	}
	to, err := d.full(newname)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(from); err != nil {
		return err
	}
	d.Renames++
	// SAF has no rename onto an existing name, so the app deletes the
	// target first. Do the same, so a folder at newname is replaced too.
	if err := os.RemoveAll(to); err != nil {
		return err
	}
	return os.Rename(from, to)
}
