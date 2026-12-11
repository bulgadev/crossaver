package mobile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/bulgadev/crossaver/internal/vfs"
)

// Storage is implemented by the app on top of Android's Storage Access
// Framework, for emulator folders picked as a document tree rather than a
// path: those an emulator shares through its own DocumentsProvider (Eden,
// Dolphin), which no path can reach.
//
// tree is the tree URI the user picked. path is slash-separated and
// relative to it, "" for the tree itself. A method that can't find path
// throws an exception whose message is exactly "ENOENT".
type Storage interface {
	// Stat returns {"name","dir","size","mtime"} for path, mtime in
	// milliseconds since the epoch.
	Stat(tree, path string) (string, error)
	// List returns a JSON array of Stat objects for a folder's children.
	List(tree, path string) (string, error)
	OpenRead(tree, path string) (int64, error)
	// Read returns up to max bytes, and no bytes at the end of the file.
	Read(handle, max int64) ([]byte, error)
	// Create creates or truncates a file in an existing folder and opens
	// it for writing.
	Create(tree, path string) (int64, error)
	Write(handle int64, data []byte) error
	// Sync flushes a file opened by Create to the device.
	Sync(handle int64) error
	Close(handle int64) error
	// Mkdir creates one folder in an existing one.
	Mkdir(tree, path string) error
	// Delete deletes a file, or a folder with everything in it.
	Delete(tree, path string) error
	// Rename gives path a new name in the same folder, replacing what has
	// that name.
	Rename(tree, path, newName string) error
}

var (
	storageMu sync.Mutex
	storage   Storage
)

// SetStorage registers the app's Storage. Call it once at startup.
func SetStorage(s Storage) {
	storageMu.Lock()
	defer storageMu.Unlock()
	storage = s
}

const treePrefix = "content://"

// treeRoot is where a document tree is mounted: a path no real folder has.
const treeRoot = "/crossaver-tree"

// resolve turns an emulator folder from the app's config into a path the
// layouts can read. A tree URI or a root: folder is mounted first.
func resolve(folder string) (string, error) {
	if p, ok := strings.CutPrefix(folder, rootPrefix); ok {
		return resolveRoot(p)
	}
	if !strings.HasPrefix(folder, treePrefix) {
		return folder, nil
	}
	storageMu.Lock()
	s := storage
	storageMu.Unlock()
	if s == nil {
		return "", errors.New("this folder needs the app's storage access, which isn't set up")
	}
	sum := sha256.Sum256([]byte(folder))
	root := path.Join(treeRoot, hex.EncodeToString(sum[:8]))
	vfs.Mount(root, &treeFS{s: s, tree: folder})
	return root, nil
}

// treeFS serves a document tree to vfs through the app's Storage.
type treeFS struct {
	s    Storage
	tree string
}

func (t *treeFS) rel(name string) string {
	if name == "." {
		return ""
	}
	return name
}

func storageErr(err error) error {
	if err != nil && err.Error() == "ENOENT" {
		return fs.ErrNotExist
	}
	return err
}

type docInfo struct {
	NameV string `json:"name"`
	Dir   bool   `json:"dir"`
	SizeV int64  `json:"size"`
	MTime int64  `json:"mtime"`
}

func (d *docInfo) Name() string { return d.NameV }
func (d *docInfo) Size() int64  { return d.SizeV }
func (d *docInfo) Mode() fs.FileMode {
	if d.Dir {
		return fs.ModeDir | 0o755
	}
	return 0o644
}
func (d *docInfo) ModTime() time.Time { return time.UnixMilli(d.MTime) }
func (d *docInfo) IsDir() bool        { return d.Dir }
func (d *docInfo) Sys() any           { return nil }

func (t *treeFS) Stat(name string) (fs.FileInfo, error) {
	raw, err := t.s.Stat(t.tree, t.rel(name))
	if err != nil {
		return nil, storageErr(err)
	}
	var d docInfo
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		return nil, fmt.Errorf("storage: bad stat: %w", err)
	}
	if name != "." {
		d.NameV = path.Base(name)
	}
	return &d, nil
}

func (t *treeFS) ReadDir(name string) ([]fs.DirEntry, error) {
	raw, err := t.s.List(t.tree, t.rel(name))
	if err != nil {
		return nil, storageErr(err)
	}
	var docs []*docInfo
	if err := json.Unmarshal([]byte(raw), &docs); err != nil {
		return nil, fmt.Errorf("storage: bad listing: %w", err)
	}
	out := make([]fs.DirEntry, 0, len(docs))
	for _, d := range docs {
		// A name the provider made up can't be addressed by path.
		if d.NameV == "" || strings.ContainsRune(d.NameV, '/') || d.NameV == "." || d.NameV == ".." {
			continue
		}
		out = append(out, fs.FileInfoToDirEntry(d))
	}
	return out, nil
}

func (t *treeFS) Open(name string) (io.ReadCloser, error) {
	h, err := t.s.OpenRead(t.tree, t.rel(name))
	if err != nil {
		return nil, storageErr(err)
	}
	return &treeReader{s: t.s, h: h}, nil
}

func (t *treeFS) Create(name string) (vfs.File, error) {
	h, err := t.s.Create(t.tree, t.rel(name))
	if err != nil {
		return nil, storageErr(err)
	}
	return &treeWriter{s: t.s, h: h}, nil
}

func (t *treeFS) Mkdir(name string) error  { return storageErr(t.s.Mkdir(t.tree, t.rel(name))) }
func (t *treeFS) Remove(name string) error { return storageErr(t.s.Delete(t.tree, t.rel(name))) }

func (t *treeFS) Rename(oldname, newname string) error {
	return storageErr(t.s.Rename(t.tree, t.rel(oldname), path.Base(newname)))
}

// maxRead caps one call across the language bridge.
const maxRead = 1 << 20

type treeReader struct {
	s      Storage
	h      int64
	eof    bool
	closed bool
}

func (r *treeReader) Read(p []byte) (int, error) {
	if r.eof {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}
	b, err := r.s.Read(r.h, int64(min(len(p), maxRead)))
	if err != nil {
		return 0, err
	}
	if len(b) == 0 {
		r.eof = true
		return 0, io.EOF
	}
	return copy(p, b), nil
}

func (r *treeReader) Close() error {
	if r.closed {
		return nil
	}
	r.closed = true
	return r.s.Close(r.h)
}

type treeWriter struct {
	s      Storage
	h      int64
	closed bool
}

func (w *treeWriter) Write(p []byte) (int, error) {
	done := 0
	for done < len(p) {
		n := min(len(p)-done, maxRead)
		if err := w.s.Write(w.h, p[done:done+n]); err != nil {
			return done, err
		}
		done += n
	}
	return done, nil
}

func (w *treeWriter) Sync() error { return w.s.Sync(w.h) }

func (w *treeWriter) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
	return w.s.Close(w.h)
}
