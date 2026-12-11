package rootfs

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bulgadev/crossaver/internal/vfs"
)

type duplex struct {
	io.Reader
	io.WriteCloser
}

// inProcess starts a helper in this process, joined by pipes, and counts
// how many times one started.
func inProcess(starts *int) func() (io.ReadWriteCloser, error) {
	return inProcessAt(starts, "")
}

func inProcessAt(starts *int, base string) func() (io.ReadWriteCloser, error) {
	return func() (io.ReadWriteCloser, error) {
		*starts++
		toSrv, fromCli := io.Pipe()
		toCli, fromSrv := io.Pipe()
		go func() {
			Serve(duplex{toSrv, fromSrv}, base)
			fromSrv.Close()
		}()
		return duplex{toCli, fromCli}, nil
	}
}

func mount(t *testing.T) (string, *Client, *int) {
	t.Helper()
	starts := 0
	c := &Client{Dial: inProcess(&starts)}
	root := "/crossaver-root-test"
	vfs.Mount(root, c)
	t.Cleanup(func() { vfs.Unmount(root); c.Close() })
	return root, c, &starts
}

func TestFileCallsThroughTheHelper(t *testing.T) {
	disk := t.TempDir()
	root, _, _ := mount(t)
	at := func(p ...string) string { return filepath.Join(append([]string{root, disk}, p...)...) }

	if _, err := vfs.Stat(at("missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("stat of a missing file: %v", err)
	}
	if err := vfs.MkdirAll(at("a", "b")); err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("crossaver", maxChunk/4)
	w, err := vfs.Create(at("a", "b", "save.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, big); err != nil {
		t.Fatal(err)
	}
	if err := w.Sync(); err != nil {
		t.Fatal(err)
	}
	w.Close()
	got, err := vfs.ReadFile(at("a", "b", "save.bin"))
	if err != nil || string(got) != big {
		t.Fatalf("read back %d bytes, %v", len(got), err)
	}
	if b, _ := os.ReadFile(filepath.Join(disk, "a", "b", "save.bin")); string(b) != big {
		t.Fatal("not on disk")
	}

	// A rename replaces a folder at the target, as on other mounts.
	if err := vfs.MkdirAll(at("a", "old", "x")); err != nil {
		t.Fatal(err)
	}
	if err := vfs.Rename(at("a", "b"), at("a", "old")); err != nil {
		t.Fatal(err)
	}
	des, err := vfs.ReadDir(at("a"))
	if err != nil || len(des) != 1 || des[0].Name() != "old" {
		t.Fatalf("after rename: %v, %v", des, err)
	}
	if err := vfs.RemoveAll(at("a")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(disk, "a")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("a survived")
	}
}

func TestHelperStartsAgainAfterItStops(t *testing.T) {
	disk := t.TempDir()
	root, c, starts := mount(t)
	if _, err := vfs.Stat(filepath.Join(root, disk)); err != nil {
		t.Fatal(err)
	}
	stop := func() {
		c.mu.Lock()
		c.conn.Close() // the session ended under the client
		c.mu.Unlock()
	}

	// A call that changes nothing goes to a new helper.
	stop()
	if _, err := vfs.Stat(filepath.Join(root, disk)); err != nil {
		t.Fatalf("stat after the helper stopped: %v", err)
	}
	if *starts != 2 {
		t.Fatalf("started %d times", *starts)
	}

	// One that changes something isn't repeated; the next call starts it.
	stop()
	if err := c.Mkdir(filepath.Join(disk, "new")); !errors.Is(err, errStopped) {
		t.Fatalf("mkdir on a stopped helper: %v", err)
	}
	if err := c.Mkdir(filepath.Join(disk, "new")); err != nil {
		t.Fatalf("after restart: %v", err)
	}
	if *starts != 3 {
		t.Fatalf("started %d times", *starts)
	}
}

func TestNewFilesTakeTheFoldersPermissions(t *testing.T) {
	disk := t.TempDir()
	os.Chmod(disk, 0o771)
	f := &Files{handles: map[int64]*os.File{}}
	h, err := f.Create(filepath.Join(disk, "new.sav"))
	if err != nil {
		t.Fatal(err)
	}
	f.Close(h)
	if err := f.Mkdir(filepath.Join(disk, "dir")); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(filepath.Join(disk, "new.sav")); st.Mode().Perm() != 0o660 {
		t.Fatalf("file mode %v", st.Mode())
	}
	if st, _ := os.Stat(filepath.Join(disk, "dir")); st.Mode().Perm() != 0o771 {
		t.Fatalf("folder mode %v", st.Mode())
	}
}

// The helper reads every path under its base, as it does under /proc/1/root
// on a phone.
func TestBase(t *testing.T) {
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "data", "data", "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	starts := 0
	c := &Client{Dial: inProcessAt(&starts, base)}
	root := "/crossaver-root-base-test"
	vfs.Mount(root, c)
	t.Cleanup(func() { vfs.Unmount(root); c.Close() })

	w, err := vfs.Create(root + "/data/data/app/save.bin")
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(w, "save")
	w.Close()
	if b, err := os.ReadFile(filepath.Join(base, "data", "data", "app", "save.bin")); err != nil || string(b) != "save" {
		t.Fatalf("got %q, %v", b, err)
	}
	// ".." stops at the base.
	if _, err := c.Stat("/../../data"); err != nil {
		t.Fatalf("stat above the base: %v", err)
	}
}
