// Package rootfs reaches folders the Android app can't open itself, such as
// another app's private storage, through a small helper run with su.
//
// The helper (cmd/crossaver-root) serves file calls, gob-encoded, on its
// stdin and stdout. The app mounts a Client with vfs, so layouts and savefs
// work on /data/data/<app>/... like on any folder. Root writes into another
// app's folder, so everything the helper creates takes the owner, group and
// SELinux label of the folder it's created in; without that the emulator
// couldn't read its own save.
package rootfs

import (
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// errNotFound crosses the pipe as this text.
const errNotFound = "ENOENT"

// Info describes one file or folder.
type Info struct {
	Name  string
	Dir   bool
	Size  int64
	MTime int64 // nanoseconds since the epoch
}

// request is one call. Op names a Files method; the other fields are its
// arguments.
type request struct {
	Op     string
	Path   string
	To     string
	Handle int64
	N      int
	Data   []byte
}

type response struct {
	Err    string
	Info   Info
	List   []Info
	Handle int64
	Data   []byte
}

// Files is the helper's side. Its methods take absolute paths, read under
// Base.
type Files struct {
	// Base is prefixed to every path. The helper sets it to /proc/1/root so
	// it sees the device's full storage: su may start it inside the app's
	// mount namespace, where Android hides other apps' /data/data folders.
	Base string

	mu      sync.Mutex
	next    int64
	handles map[int64]*os.File
}

// Serve answers calls on conn until it closes, reading paths under base.
// Calls are answered in order.
func Serve(conn io.ReadWriter, base string) {
	f := &Files{Base: base, handles: map[int64]*os.File{}}
	dec, enc := gob.NewDecoder(conn), gob.NewEncoder(conn)
	for {
		var req request
		if err := dec.Decode(&req); err != nil {
			return
		}
		res := f.do(req)
		if err := enc.Encode(&res); err != nil {
			return
		}
	}
}

func (f *Files) do(r request) (res response) {
	var err error
	switch r.Op {
	case "Stat":
		res.Info, err = f.Stat(r.Path)
	case "ReadDir":
		res.List, err = f.ReadDir(r.Path)
	case "Open":
		res.Handle, err = f.Open(r.Path)
	case "Create":
		res.Handle, err = f.Create(r.Path)
	case "Read":
		res.Data, err = f.Read(r.Handle, r.N)
	case "Write":
		err = f.Write(r.Handle, r.Data)
	case "Sync":
		err = f.Sync(r.Handle)
	case "Close":
		err = f.Close(r.Handle)
	case "Mkdir":
		err = f.Mkdir(r.Path)
	case "Remove":
		err = f.Remove(r.Path)
	case "Rename":
		err = f.Rename(r.Path, r.To)
	default:
		err = fmt.Errorf("rootfs: unknown call %q", r.Op)
	}
	if err != nil {
		res.Err = err.Error()
	}
	return res
}

func wrap(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return errors.New(errNotFound)
	}
	return err
}

func (f *Files) clean(p string) (string, error) {
	if !filepath.IsAbs(p) {
		return "", errors.New("rootfs: path must be absolute")
	}
	return f.Base + filepath.Clean(p), nil
}

func info(st fs.FileInfo) Info {
	return Info{Name: st.Name(), Dir: st.IsDir(), Size: st.Size(), MTime: st.ModTime().UnixNano()}
}

func (f *Files) Stat(p string) (Info, error) {
	p, err := f.clean(p)
	if err != nil {
		return Info{}, err
	}
	st, err := os.Stat(p)
	if err != nil {
		return Info{}, wrap(err)
	}
	return info(st), nil
}

func (f *Files) ReadDir(p string) ([]Info, error) {
	p, err := f.clean(p)
	if err != nil {
		return nil, err
	}
	des, err := os.ReadDir(p)
	if err != nil {
		return nil, wrap(err)
	}
	list := make([]Info, 0, len(des))
	for _, de := range des {
		st, err := de.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue // deleted while listing
		}
		if err != nil {
			return nil, err
		}
		list = append(list, info(st))
	}
	return list, nil
}

// open opens p. A file it creates takes its folder's owner and label.
func (f *Files) open(p string, flag int) (int64, error) {
	p, err := f.clean(p)
	if err != nil {
		return 0, err
	}
	fresh := false
	if flag&os.O_CREATE != 0 {
		_, statErr := os.Lstat(p)
		fresh = errors.Is(statErr, fs.ErrNotExist)
	}
	file, err := os.OpenFile(p, flag, 0o600)
	if err != nil {
		return 0, wrap(err)
	}
	if fresh {
		if err := inherit(p, false); err != nil {
			file.Close()
			return 0, err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next++
	f.handles[f.next] = file
	return f.next, nil
}

func (f *Files) Open(p string) (int64, error) {
	return f.open(p, os.O_RDONLY)
}

// Create creates or truncates a file. A new one takes its folder's owner
// and label.
func (f *Files) Create(p string) (int64, error) {
	return f.open(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
}

func (f *Files) file(h int64) (*os.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	file, ok := f.handles[h]
	if !ok {
		return nil, errors.New("rootfs: file is closed")
	}
	return file, nil
}

// Read returns up to n bytes, and none at the end of the file.
func (f *Files) Read(h int64, n int) ([]byte, error) {
	file, err := f.file(h)
	if err != nil {
		return nil, err
	}
	buf := make([]byte, min(n, maxChunk))
	n, err = file.Read(buf)
	if err == io.EOF {
		err = nil
	}
	return buf[:n], err
}

func (f *Files) Write(h int64, data []byte) error {
	file, err := f.file(h)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	return err
}

func (f *Files) Sync(h int64) error {
	file, err := f.file(h)
	if err != nil {
		return err
	}
	return file.Sync()
}

func (f *Files) Close(h int64) error {
	file, err := f.file(h)
	if err != nil {
		return err
	}
	f.mu.Lock()
	delete(f.handles, h)
	f.mu.Unlock()
	return file.Close()
}

func (f *Files) Mkdir(p string) error {
	p, err := f.clean(p)
	if err != nil {
		return err
	}
	if err := os.Mkdir(p, 0o700); err != nil {
		return wrap(err)
	}
	return inherit(p, true)
}

// Remove deletes a file, or a folder with everything in it.
func (f *Files) Remove(p string) error {
	p, err := f.clean(p)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(p); err != nil {
		return wrap(err)
	}
	return os.RemoveAll(p)
}

// Rename replaces what's at to, a folder included, as vfs mounts do.
func (f *Files) Rename(from, to string) error {
	from, err := f.clean(from)
	if err != nil {
		return err
	}
	to, err = f.clean(to)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(from); err != nil {
		return wrap(err)
	}
	if st, err := os.Lstat(to); err == nil && st.IsDir() {
		if err := os.RemoveAll(to); err != nil {
			return err
		}
	}
	return os.Rename(from, to)
}

func (i Info) modTime() time.Time { return time.Unix(0, i.MTime) }
