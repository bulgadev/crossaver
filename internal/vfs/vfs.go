// Package vfs is the file system crossaver reads and writes saves through.
//
// Paths are ordinary OS paths, and most calls go straight to the os package.
// A folder the process can't open as a path, such as one an Android app
// reaches through the Storage Access Framework, is mounted under a virtual
// path instead, and every call on a path at or below that root goes to the
// mount. The layouts and savefs build paths with filepath.Join as usual and
// never need to know which one they are on.
package vfs

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// FS is a mounted folder. Names are slash-separated and relative to the
// mount's root, which is ".".
type FS interface {
	Stat(name string) (fs.FileInfo, error)
	ReadDir(name string) ([]fs.DirEntry, error)
	Open(name string) (io.ReadCloser, error)
	// Create creates or truncates a file for writing. Its folder exists.
	Create(name string) (File, error)
	// Mkdir creates one folder. Its parent exists.
	Mkdir(name string) error
	// Remove deletes a file, or a folder with everything in it.
	Remove(name string) error
	// Rename moves oldname to newname, replacing a file at newname. Both
	// are in the same folder; that's the only kind of rename savefs needs.
	Rename(oldname, newname string) error
}

// File is a file open for writing.
type File interface {
	io.Writer
	Sync() error
	Close() error
}

var (
	mu     sync.RWMutex
	mounts = map[string]FS{}
)

// Mount serves every path at or below root from f. root is an absolute,
// clean path that doesn't exist on disk.
func Mount(root string, f FS) {
	mu.Lock()
	defer mu.Unlock()
	mounts[filepath.Clean(root)] = f
}

// Unmount removes the mount at root.
func Unmount(root string) {
	mu.Lock()
	defer mu.Unlock()
	delete(mounts, filepath.Clean(root))
}

// lookup returns the mount that serves name and name relative to it, or
// ok false for an OS path.
func lookup(name string) (f FS, rel, root string, ok bool) {
	mu.RLock()
	defer mu.RUnlock()
	if len(mounts) == 0 {
		return nil, "", "", false
	}
	name = filepath.Clean(name)
	for r, m := range mounts {
		if name == r {
			return m, ".", r, true
		}
		if rest, cut := strings.CutPrefix(name, r+string(filepath.Separator)); cut {
			return m, filepath.ToSlash(rest), r, true
		}
	}
	return nil, "", "", false
}

func pathErr(op, name string, err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return err
	}
	return &fs.PathError{Op: op, Path: name, Err: err}
}

// Stat describes a file or folder.
func Stat(name string) (fs.FileInfo, error) {
	if m, rel, _, ok := lookup(name); ok {
		st, err := m.Stat(rel)
		if err != nil {
			return nil, pathErr("stat", name, err)
		}
		return st, nil
	}
	return os.Stat(name)
}

// Lstat is Stat without following a symlink. Mounts have no symlinks.
func Lstat(name string) (fs.FileInfo, error) {
	if _, _, _, ok := lookup(name); ok {
		return Stat(name)
	}
	return os.Lstat(name)
}

// ReadDir lists a folder, sorted by name.
func ReadDir(name string) ([]fs.DirEntry, error) {
	if m, rel, _, ok := lookup(name); ok {
		des, err := m.ReadDir(rel)
		if err != nil {
			return nil, pathErr("readdir", name, err)
		}
		sort.Slice(des, func(i, j int) bool { return des[i].Name() < des[j].Name() })
		return des, nil
	}
	return os.ReadDir(name)
}

// Open opens a file for reading.
func Open(name string) (io.ReadCloser, error) {
	if m, rel, _, ok := lookup(name); ok {
		r, err := m.Open(rel)
		if err != nil {
			return nil, pathErr("open", name, err)
		}
		return r, nil
	}
	return os.Open(name)
}

// ReadFile reads a whole file.
func ReadFile(name string) ([]byte, error) {
	if _, _, _, ok := lookup(name); !ok {
		return os.ReadFile(name)
	}
	r, err := Open(name)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(r)
}

// Create creates or truncates a file for writing.
func Create(name string) (File, error) {
	if m, rel, _, ok := lookup(name); ok {
		f, err := m.Create(rel)
		if err != nil {
			return nil, pathErr("create", name, err)
		}
		return f, nil
	}
	return os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
}

// MkdirAll creates a folder and any parents it needs.
func MkdirAll(name string) error {
	m, rel, _, ok := lookup(name)
	if !ok {
		return os.MkdirAll(name, 0o755)
	}
	if rel == "." {
		return nil
	}
	if st, err := m.Stat(rel); err == nil {
		if st.IsDir() {
			return nil
		}
		return pathErr("mkdir", name, errors.New("not a folder"))
	} else if !errors.Is(err, fs.ErrNotExist) {
		return pathErr("mkdir", name, err)
	}
	if err := MkdirAll(filepath.Dir(name)); err != nil {
		return err
	}
	if err := m.Mkdir(rel); err != nil {
		return pathErr("mkdir", name, err)
	}
	return nil
}

// Remove deletes a file or an empty folder.
func Remove(name string) error {
	if m, rel, _, ok := lookup(name); ok {
		if err := m.Remove(rel); err != nil {
			return pathErr("remove", name, err)
		}
		return nil
	}
	return os.Remove(name)
}

// RemoveAll deletes a file or a folder with everything in it. A missing
// name is not an error.
func RemoveAll(name string) error {
	m, rel, _, ok := lookup(name)
	if !ok {
		return os.RemoveAll(name)
	}
	if _, err := m.Stat(rel); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return pathErr("remove", name, err)
	}
	if err := m.Remove(rel); err != nil {
		return pathErr("remove", name, err)
	}
	return nil
}

// Rename moves oldname to newname. On a mount both must be in the same
// folder.
func Rename(oldname, newname string) error {
	m, oldRel, root, ok := lookup(oldname)
	if !ok {
		if _, _, _, ok := lookup(newname); ok {
			return &os.LinkError{Op: "rename", Old: oldname, New: newname, Err: errors.New("across mounts")}
		}
		return os.Rename(oldname, newname)
	}
	_, newRel, newRoot, ok := lookup(newname)
	if !ok || newRoot != root || path.Dir(oldRel) != path.Dir(newRel) || oldRel == "." {
		return &os.LinkError{Op: "rename", Old: oldname, New: newname, Err: errors.New("only renames within one folder are supported here")}
	}
	if err := m.Rename(oldRel, newRel); err != nil {
		return &os.LinkError{Op: "rename", Old: oldname, New: newname, Err: err}
	}
	return nil
}

// SameFile reports whether two paths name the same file. On a mount that
// means the same path: names are compared exactly.
func SameFile(a, b string) bool {
	_, ra, rootA, okA := lookup(a)
	_, rb, rootB, okB := lookup(b)
	if okA || okB {
		return okA && okB && rootA == rootB && ra == rb
	}
	sa, err := os.Stat(a)
	if err != nil {
		return false
	}
	sb, err := os.Stat(b)
	return err == nil && os.SameFile(sa, sb)
}

// WalkDir is filepath.WalkDir over vfs paths.
func WalkDir(root string, fn fs.WalkDirFunc) error {
	if _, _, _, ok := lookup(root); !ok {
		return filepath.WalkDir(root, fn)
	}
	st, err := Stat(root)
	if err != nil {
		err = fn(root, nil, err)
	} else {
		err = walk(root, fs.FileInfoToDirEntry(st), fn)
	}
	if err == filepath.SkipDir || err == filepath.SkipAll {
		return nil
	}
	return err
}

func walk(p string, de fs.DirEntry, fn fs.WalkDirFunc) error {
	if err := fn(p, de, nil); err != nil || !de.IsDir() {
		if err == filepath.SkipDir && de.IsDir() {
			err = nil
		}
		return err
	}
	des, err := ReadDir(p)
	if err != nil {
		if err = fn(p, de, err); err != nil {
			if err == filepath.SkipDir && de.IsDir() {
				err = nil
			}
			return err
		}
	}
	for _, d := range des {
		if err := walk(filepath.Join(p, d.Name()), d, fn); err != nil {
			if err == filepath.SkipDir {
				break
			}
			return err
		}
	}
	return nil
}
