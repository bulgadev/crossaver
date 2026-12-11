package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/vfs/vfstest"
)

type foundSave struct{ game, profile, manifest string }

func listSaves(t *testing.T, em Emulator) []foundSave {
	t.Helper()
	saves, err := em.Saves()
	if err != nil {
		t.Fatal(err)
	}
	var out []foundSave
	for _, s := range saves {
		m, err := s.Save.Manifest()
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, foundSave{s.Game, s.Profile, m.Hash()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].game+out[i].profile < out[j].game+out[j].profile })
	return out
}

// On Android, Eden's and Dolphin's folders are reached through their
// DocumentsProviders and mounted under a virtual path. A layout must find
// the same saves there as on disk.
func TestLayoutsReadTheSameThroughAMount(t *testing.T) {
	eden := t.TempDir()
	nand := filepath.Join(eden, "nand")
	writeProfilesDat(t, nand, "bulga")
	save := filepath.Join(nand, "user/save/0000000000000000")
	mkfile(t, filepath.Join(save, edenUID, "0100F2C0115B6000", "progress.sav"), "zelda")
	mkfile(t, filepath.Join(save, zeroUID, "0100F2C0115B6000", "device.bin"), "shared")

	dolphin := t.TempDir()
	card := filepath.Join(dolphin, "GC", "USA", "Card A")
	mkfile(t, filepath.Join(card, "01-GALE-Melee.gci"), string(makeGCI("GALE01", []byte("melee"))))
	mkfile(t, filepath.Join(dolphin, "Wii", "title", "00010000", "524d4745", "data", "GameData.bin"), "galaxy")

	psp := t.TempDir()
	mkfile(t, filepath.Join(psp, "PSP", "SAVEDATA", "ULUS10041DATA00", "DATA.BIN"), "psp")

	for _, c := range []struct{ typ, dir string }{{"eden", eden}, {"dolphin", dolphin}, {"ppsspp", psp}} {
		root, _ := vfstest.Mount(t, c.dir)
		onDisk, _ := NewEmulator(c.typ, c.dir)
		mounted, _ := NewEmulator(c.typ, root)
		want, got := listSaves(t, onDisk), listSaves(t, mounted)
		if len(want) == 0 {
			t.Fatalf("%s: no saves in the fixture", c.typ)
		}
		if len(got) != len(want) {
			t.Fatalf("%s: through the mount %+v, on disk %+v", c.typ, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("%s: through the mount %+v, on disk %+v", c.typ, got[i], want[i])
			}
		}
	}
}

func TestPullANewGameThroughAMount(t *testing.T) {
	disk := t.TempDir()
	root, _ := vfstest.Mount(t, disk)
	em, _ := NewEmulator("eden", root)

	save, ok, err := em.SaveFor("switch:0100F2C0115B6000", edenUID)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	sum := sha256.Sum256([]byte("zelda"))
	m, _ := manifest.New([]manifest.Entry{{Path: "account/progress.sav", Size: 5, SHA256: hex.EncodeToString(sum[:])}})
	err = save.Replace(m, func(string) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("zelda")), nil })
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(disk, "nand/user/save/0000000000000000", edenUID, "0100F2C0115B6000", "progress.sav")
	if b, err := os.ReadFile(p); err != nil || string(b) != "zelda" {
		t.Fatalf("pulled save = %q, %v", b, err)
	}
}
