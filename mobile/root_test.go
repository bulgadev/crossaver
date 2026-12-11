package mobile

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/bulgadev/crossaver/internal/rootfs"
	"github.com/bulgadev/crossaver/internal/vfs"
)

type duplex struct {
	io.Reader
	io.WriteCloser
}

// useRoot runs the root helper in this process instead of through su.
func useRoot(t *testing.T) {
	t.Helper()
	useRootAt(t, "")
}

// useRootAt is useRoot with the helper reading paths under base.
func useRootAt(t *testing.T, base string) {
	t.Helper()
	newRootClient = func(string) *rootfs.Client {
		return &rootfs.Client{Dial: func() (io.ReadWriteCloser, error) {
			toSrv, fromCli := io.Pipe()
			toCli, fromSrv := io.Pipe()
			go func() { rootfs.Serve(duplex{toSrv, fromSrv}, base); fromSrv.Close() }()
			return duplex{toCli, fromCli}, nil
		}}
	}
	SetRootHelper("/test/libcrossaverroot.so")
	hasSU = func() bool { return true }
	t.Cleanup(func() {
		hasSU = func() bool { return rootfs.SU() != "" }
		rootMu.Lock()
		if rootClient != nil {
			rootClient.Close()
		}
		rootClient, rootHelper, newRootClient = nil, "", rootfs.NewClient
		rootMu.Unlock()
		vfs.Unmount(rootMount)
	})
}

func TestProbeARootFolder(t *testing.T) {
	if _, err := ProbeEmulator("nethersx2", "root:/data/x"); err == nil {
		t.Fatal("probed a root folder with no helper")
	}
	useRoot(t)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "memcards"), 0o755)
	os.WriteFile(filepath.Join(dir, "memcards", "Mcd001.ps2"), []byte("card"), 0o644)

	raw, err := ProbeEmulator("nethersx2", "root:"+dir)
	if err != nil {
		t.Fatal(err)
	}
	var res probeResult
	json.Unmarshal([]byte(raw), &res)
	if res.SavesCount != 1 || res.Games[0] != "ps2:CARD-MCD001" {
		t.Fatalf("probe = %+v", res)
	}
	if _, err := ProbeEmulator("nethersx2", "root:relative/path"); err == nil {
		t.Fatal("probed a relative root folder")
	}
}

// Root discovery finds app variants in private storage, as laid out on a
// phone under the helper's base.
func TestDiscoverRoot(t *testing.T) {
	base := t.TempDir()
	put := func(rel string) {
		p := filepath.Join(base, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("save"), 0o644)
	}
	put("data/media/0/Android/data/xyz.aethersx2.android/files/memcards/Mcd001.ps2")
	put("data/data/org.mupen64plusae.v3.fzurita.pro/files/GameData/SUPER MARIO 64 E 4AC5721683D8D5AE84F9C1F4AE31D2B0/SramData/SUPER MARIO 64.eep")
	os.MkdirAll(filepath.Join(base, "data/data/org.other.app/files"), 0o755)
	useRootAt(t, base)

	raw, err := DiscoverRootJSON()
	if err != nil {
		t.Fatal(err)
	}
	var found []discoveredEmulator
	json.Unmarshal([]byte(raw), &found)
	got := map[string]string{}
	for _, f := range found {
		got[f.Type] = f.Path
	}
	want := map[string]string{
		"nethersx2":     "root:/data/media/0/Android/data/xyz.aethersx2.android/files",
		"mupen64plusfz": "root:/data/data/org.mupen64plusae.v3.fzurita.pro/files",
	}
	if len(got) != len(want) {
		t.Fatalf("found %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("found %v, want %v", got, want)
		}
	}
}

// A helper that never answers, as when the root manager says no, is an
// error, not an empty result.
func TestDiscoverRootDenied(t *testing.T) {
	useRoot(t)
	newRootClient = func(string) *rootfs.Client {
		return &rootfs.Client{Dial: func() (io.ReadWriteCloser, error) {
			r, w := io.Pipe()
			w.Close()
			return duplex{r, nopCloser{io.Discard}}, nil
		}}
	}
	if _, err := DiscoverRootJSON(); err == nil {
		t.Fatal("no error when root was denied")
	}
}

type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }
