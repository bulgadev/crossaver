package mobile

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// fakeStorage is the app's Storage over real folders, one per tree URI,
// with the same contract as the Kotlin one.
type fakeStorage struct {
	trees map[string]string

	mu      sync.Mutex
	next    int64
	handles map[int64]*os.File
}

func newFakeStorage(trees map[string]string) *fakeStorage {
	return &fakeStorage{trees: trees, handles: map[int64]*os.File{}}
}

var errENOENT = errors.New("ENOENT")

func (f *fakeStorage) full(tree, p string) (string, error) {
	root, ok := f.trees[tree]
	if !ok {
		return "", errors.New("no permission for this tree")
	}
	if p != "" && !fs.ValidPath(p) {
		return "", errors.New("bad path " + p)
	}
	return filepath.Join(root, filepath.FromSlash(p)), nil
}

func notExist(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return errENOENT
	}
	return err
}

func info(st fs.FileInfo) docInfo {
	return docInfo{NameV: st.Name(), Dir: st.IsDir(), SizeV: st.Size(), MTime: st.ModTime().UnixMilli()}
}

func (f *fakeStorage) Stat(tree, p string) (string, error) {
	full, err := f.full(tree, p)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(full)
	if err != nil {
		return "", notExist(err)
	}
	b, _ := json.Marshal(info(st))
	return string(b), nil
}

func (f *fakeStorage) List(tree, p string) (string, error) {
	full, err := f.full(tree, p)
	if err != nil {
		return "", err
	}
	des, err := os.ReadDir(full)
	if err != nil {
		return "", notExist(err)
	}
	out := []docInfo{}
	for _, de := range des {
		st, err := de.Info()
		if err != nil {
			return "", err
		}
		out = append(out, info(st))
	}
	b, _ := json.Marshal(out)
	return string(b), nil
}

func (f *fakeStorage) open(tree, p string, flag int) (int64, error) {
	full, err := f.full(tree, p)
	if err != nil {
		return 0, err
	}
	if flag != os.O_RDONLY {
		if _, err := os.Stat(filepath.Dir(full)); err != nil {
			return 0, notExist(err)
		}
	}
	file, err := os.OpenFile(full, flag, 0o644)
	if err != nil {
		return 0, notExist(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next++
	f.handles[f.next] = file
	return f.next, nil
}

func (f *fakeStorage) file(h int64) (*os.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	file, ok := f.handles[h]
	if !ok {
		return nil, errors.New("bad handle")
	}
	return file, nil
}

func (f *fakeStorage) OpenRead(tree, p string) (int64, error) { return f.open(tree, p, os.O_RDONLY) }

func (f *fakeStorage) Create(tree, p string) (int64, error) {
	return f.open(tree, p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
}

func (f *fakeStorage) Read(h, max int64) ([]byte, error) {
	file, err := f.file(h)
	if err != nil {
		return nil, err
	}
	b := make([]byte, max)
	n, err := file.Read(b)
	if err == io.EOF {
		return []byte{}, nil
	}
	return b[:n], err
}

func (f *fakeStorage) Write(h int64, data []byte) error {
	file, err := f.file(h)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	return err
}

func (f *fakeStorage) Sync(h int64) error {
	file, err := f.file(h)
	if err != nil {
		return err
	}
	return file.Sync()
}

func (f *fakeStorage) Close(h int64) error {
	file, err := f.file(h)
	if err != nil {
		return err
	}
	f.mu.Lock()
	delete(f.handles, h)
	f.mu.Unlock()
	return file.Close()
}

func (f *fakeStorage) Mkdir(tree, p string) error {
	full, err := f.full(tree, p)
	if err != nil {
		return err
	}
	return notExist(os.Mkdir(full, 0o755))
}

func (f *fakeStorage) Delete(tree, p string) error {
	full, err := f.full(tree, p)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(full); err != nil {
		return notExist(err)
	}
	return os.RemoveAll(full)
}

func (f *fakeStorage) Rename(tree, p, newName string) error {
	if strings.ContainsRune(newName, '/') {
		return errors.New("bad name")
	}
	from, err := f.full(tree, p)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(from); err != nil {
		return notExist(err)
	}
	to := filepath.Join(filepath.Dir(from), newName)
	if err := os.RemoveAll(to); err != nil {
		return err
	}
	return os.Rename(from, to)
}

func useStorage(t *testing.T, s Storage) {
	t.Helper()
	SetStorage(s)
	t.Cleanup(func() { SetStorage(nil) })
}

func TestProbeATree(t *testing.T) {
	dir := t.TempDir()
	slot := filepath.Join(dir, "PSP", "SAVEDATA", "ULUS10041DATA00")
	os.MkdirAll(slot, 0o755)
	os.WriteFile(filepath.Join(slot, "DATA.BIN"), []byte("save"), 0o644)
	const tree = "content://org.ppsspp.ppsspp.provider/tree/root"

	if _, err := ProbeEmulator("ppsspp", tree); err == nil {
		t.Fatal("probed a tree with no storage set")
	}
	useStorage(t, newFakeStorage(map[string]string{tree: dir}))

	raw, err := ProbeEmulator("ppsspp", tree)
	if err != nil {
		t.Fatal(err)
	}
	var res probeResult
	json.Unmarshal([]byte(raw), &res)
	if res.Path != tree || res.SavesCount != 1 || len(res.Games) != 1 || res.Games[0] != "psp:ULUS10041" {
		t.Fatalf("probe = %+v", res)
	}

	os.RemoveAll(dir)
	if _, err := ProbeEmulator("ppsspp", tree); err == nil || err.Error() != "folder not found" {
		t.Fatalf("probe of a deleted folder: %v", err)
	}
}

func TestTreeReadsAndWritesInChunks(t *testing.T) {
	dir := t.TempDir()
	const tree = "content://test/tree/big"
	useStorage(t, newFakeStorage(map[string]string{tree: dir}))
	root, err := resolve(tree)
	if err != nil {
		t.Fatal(err)
	}
	fsys := &treeFS{s: storage, tree: tree}
	big := strings.Repeat("0123456789abcdef", maxRead/8+3)

	w, err := fsys.Create("big.bin")
	if err != nil {
		t.Fatal(err)
	}
	if n, err := io.WriteString(w, big); err != nil || n != len(big) {
		t.Fatalf("write = %d, %v", n, err)
	}
	w.Close()
	r, err := fsys.Open("big.bin")
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(r)
	r.Close()
	if err != nil || string(got) != big {
		t.Fatalf("read back %d bytes, %v", len(got), err)
	}
	if _, err := fsys.Stat(path.Join("nope", "x")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("stat of a missing file: %v", err)
	}
	if !strings.HasPrefix(root, treeRoot+"/") {
		t.Fatalf("mounted at %s", root)
	}
}
