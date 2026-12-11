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
	newRootClient = func(string) *rootfs.Client {
		return &rootfs.Client{Dial: func() (io.ReadWriteCloser, error) {
			toSrv, fromCli := io.Pipe()
			toCli, fromSrv := io.Pipe()
			go func() { rootfs.Serve(duplex{toSrv, fromSrv}); fromSrv.Close() }()
			return duplex{toCli, fromCli}, nil
		}}
	}
	SetRootHelper("/test/libcrossaverroot.so")
	t.Cleanup(func() {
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
