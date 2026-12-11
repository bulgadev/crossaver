package agent

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/syncer"
)

func buildTestSFO(title string) []byte {
	key := append([]byte("TITLE"), 0)
	val := append([]byte(title), 0)
	// Pad key table to 4-byte boundary.
	for len(key)%4 != 0 {
		key = append(key, 0)
	}
	keyOff := uint32(20 + 16)
	dataOff := keyOff + uint32(len(key))

	var buf bytes.Buffer
	buf.Write([]byte{0x00, 'P', 'S', 'F'})
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0x00000101))
	_ = binary.Write(&buf, binary.LittleEndian, keyOff)
	_ = binary.Write(&buf, binary.LittleEndian, dataOff)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(1))

	// Entry 0: TITLE
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))        // key offset
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0x0204))   // UTF-8 string
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(val))) // data len
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(val))) // max len
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))        // data offset

	buf.Write(key)
	buf.Write(val)
	return buf.Bytes()
}

func makeGCI(gameID string, payload []byte) []byte {
	var hdr [64]byte
	copy(hdr[:6], gameID)
	return append(hdr[:], payload...)
}

func TestPPSSPPLayout(t *testing.T) {
	root := t.TempDir()
	slot0 := filepath.Join(root, "PSP", "SAVEDATA", "ULUS10041DATA00")
	slot1 := filepath.Join(root, "PSP", "SAVEDATA", "ULUS10041DATA01")
	other := filepath.Join(root, "PSP", "SAVEDATA", "ULES001250000")
	for _, d := range []string{slot0, slot1, other} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(t, filepath.Join(slot0, "PARAM.SFO"), buildTestSFO("Monster Hunter Freedom"))
	mustWrite(t, filepath.Join(slot0, "DATA.BIN"), []byte("slot0-data"))
	mustWrite(t, filepath.Join(slot1, "DATA.BIN"), []byte("slot1-data"))
	mustWrite(t, filepath.Join(other, "SAVE.BIN"), []byte("other-game"))

	em := &PPSSPP{Dir: root}
	saves, err := em.Saves()
	if err != nil {
		t.Fatal(err)
	}
	if len(saves) != 2 {
		t.Fatalf("got %d saves, want 2: %+v", len(saves), saves)
	}

	// Sorted: psp:ULES00125, psp:ULUS10041
	if saves[0].Game != "psp:ULES00125" {
		t.Fatalf("saves[0].Game = %q", saves[0].Game)
	}
	if saves[1].Game != "psp:ULUS10041" || saves[1].Title != "Monster Hunter Freedom" {
		t.Fatalf("saves[1] = %+v", saves[1])
	}
	m, err := saves[1].Save.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Entries()) != 3 {
		t.Fatalf("ULUS10041 manifest entries = %d, want 3: %+v", len(m.Entries()), m.Entries())
	}

	// SaveFor works for a brand new PSP game on another device.
	dst := t.TempDir()
	em2 := &PPSSPP{Dir: dst}
	s, ok, err := em2.SaveFor("psp:ULUS10041", "default")
	if err != nil || !ok {
		t.Fatalf("SaveFor: ok=%v err=%v", ok, err)
	}
	if err := s.Replace(m, func(hash string) (io.ReadCloser, error) {
		for _, e := range m.Entries() {
			if e.SHA256 == hash {
				return saves[1].Save.Open(e.Path)
			}
		}
		return nil, os.ErrNotExist
	}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dst, "PSP", "SAVEDATA", "ULUS10041DATA01", "DATA.BIN"))
	if err != nil || string(got) != "slot1-data" {
		t.Fatalf("pulled file = %q, err = %v", got, err)
	}
}

func TestDolphinLayout(t *testing.T) {
	root := t.TempDir()
	// GameCube GCI folder saves (two files for GALE01, one for GMSE01)
	gcCard := filepath.Join(root, "GC", "USA", "Card A")
	if err := os.MkdirAll(gcCard, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(gcCard, "01-GALE-SuperSmashBros0110290334.gci"), makeGCI("GALE01", []byte("melee-1")))
	mustWrite(t, filepath.Join(gcCard, "01-GALE-Replay.gci"), makeGCI("GALE01", []byte("melee-2")))
	mustWrite(t, filepath.Join(gcCard, "01-GMSE-Sunshine.gci"), makeGCI("GMSE01", []byte("sunshine")))

	// Wii NAND save
	wiiData := filepath.Join(root, "Wii", "title", "00010000", "524d4745", "data")
	if err := os.MkdirAll(wiiData, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(wiiData, "GameData.bin"), []byte("galaxy-save"))

	em := &Dolphin{Dir: root}
	saves, err := em.Saves()
	if err != nil {
		t.Fatal(err)
	}
	if len(saves) != 3 {
		t.Fatalf("got %d saves, want 3: %+v", len(saves), saves)
	}
	byGame := map[string]LocalSave{}
	for _, s := range saves {
		byGame[s.Game] = s
	}
	if m, err := byGame["gc:GALE01"].Save.Manifest(); err != nil || len(m.Entries()) != 2 {
		t.Fatalf("gc:GALE01 manifest = %d, err = %v", len(m.Entries()), err)
	}
	if m, err := byGame["wii:00010000-524D4745"].Save.Manifest(); err != nil || len(m.Entries()) != 1 {
		t.Fatalf("wii manifest = %d, err = %v", len(m.Entries()), err)
	}

	// Verify SaveFor for both gc: and wii:
	for _, game := range []string{"gc:GALE01", "wii:00010000-524D4745"} {
		if !handlesGame(em, game) {
			t.Errorf("handlesGame(dolphin, %q) = false", game)
		}
		if _, ok, err := em.SaveFor(game, "default"); err != nil || !ok {
			t.Errorf("SaveFor(%q): ok=%v err=%v", game, ok, err)
		}
	}
	if handlesGame(em, "switch:0100F2C0115B6000") {
		t.Error("dolphin should not handle switch games")
	}
}

func TestAzaharLayout(t *testing.T) {
	root := t.TempDir()
	saveDir := filepath.Join(root, "sdmc", "Nintendo 3DS",
		"00000000000000000000000000000000", "00000000000000000000000000000000",
		"title", "00040000", "00055d00", "data", "00000001")
	if err := os.MkdirAll(saveDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(saveDir, "main"), []byte("pokemon-save"))

	em := &Azahar{Flavor: "azahar", Dir: root}
	saves, err := em.Saves()
	if err != nil {
		t.Fatal(err)
	}
	if len(saves) != 1 || saves[0].Game != "3ds:00040000-00055D00" {
		t.Fatalf("saves = %+v", saves)
	}
	m, err := saves[0].Save.Manifest()
	if err != nil || len(m.Entries()) != 1 || m.Entries()[0].Path != manifest.AreaAccount+"/main" {
		t.Fatalf("manifest = %+v, err = %v", m.Entries(), err)
	}

	// Pull onto a fresh empty Azahar folder.
	dst := t.TempDir()
	em2 := &Azahar{Flavor: "azahar", Dir: dst}
	s, ok, err := em2.SaveFor("3ds:00040000-00055D00", "default")
	if err != nil || !ok {
		t.Fatalf("SaveFor: ok=%v err=%v", ok, err)
	}
	if err := s.Replace(m, func(string) (io.ReadCloser, error) {
		return saves[0].Save.Open(manifest.AreaAccount + "/main")
	}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dst, "sdmc", "Nintendo 3DS",
		azaharZeroID, azaharZeroID, "title", "00040000", "00055d00", "data", "00000001", "main"))
	if err != nil || string(got) != "pokemon-save" {
		t.Fatalf("pulled 3ds save = %q, err = %v", got, err)
	}
}

func TestPCSX2NetherSX2Layout(t *testing.T) {
	root := t.TempDir()
	card := filepath.Join(root, "memcards", "Mcd001.ps2")
	ffx1 := filepath.Join(card, "BASLUS-20312FFX00")
	ffx2 := filepath.Join(card, "BASLUS-20312FFX01")
	mgs := filepath.Join(card, "BESLES-53336MGS3")
	for _, d := range []string{ffx1, ffx2, mgs} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// A single-file card next to the folder card syncs as a whole card.
	mustWrite(t, filepath.Join(root, "memcards", "Mcd002.ps2"), []byte("legacy-image"))
	mustWrite(t, filepath.Join(ffx1, "BASLUS-20312FFX00"), []byte("ffx-slot1"))
	mustWrite(t, filepath.Join(ffx2, "BASLUS-20312FFX01"), []byte("ffx-slot2"))
	mustWrite(t, filepath.Join(mgs, "BESLES-53336MGS3"), []byte("mgs3-slot"))

	em := &PCSX2{Flavor: "nethersx2", Dir: root}
	saves, err := em.Saves()
	if err != nil {
		t.Fatal(err)
	}
	if len(saves) != 3 {
		t.Fatalf("got %d saves, want 3: %+v", len(saves), saves)
	}
	if saves[0].Game != "ps2:CARD-MCD002" || saves[1].Game != "ps2:SLES-53336" || saves[2].Game != "ps2:SLUS-20312" {
		t.Fatalf("games = %q, %q, %q", saves[0].Game, saves[1].Game, saves[2].Game)
	}
	if m, err := saves[0].Save.Manifest(); err != nil || len(m.Entries()) != 1 || m.Entries()[0].Path != "account/Mcd002.ps2" {
		t.Fatalf("card manifest = %+v, err = %v", m.Entries(), err)
	}
	m, err := saves[2].Save.Manifest()
	if err != nil || len(m.Entries()) != 2 {
		t.Fatalf("ps2:SLUS-20312 manifest = %+v, err = %v", m.Entries(), err)
	}
	if _, ok, err := em.SaveFor("ps2:SLUS-20312", "default"); err != nil || !ok {
		t.Fatalf("SaveFor: ok=%v err=%v", ok, err)
	}
}

func mustWrite(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// A pull for one GameCube game only writes .gci files of that game, and
// never over another game's .gci, even under a spoofed file name.
func TestDolphinPullStaysInItsGame(t *testing.T) {
	root := t.TempDir()
	card := filepath.Join(root, "GC", "USA", "Card A")
	mkfile(t, filepath.Join(card, "01-GALE-Melee.gci"), string(makeGCI("GALE01", []byte("melee"))))
	mkfile(t, filepath.Join(card, "01-GMSE-Sunshine.gci"), string(makeGCI("GMSE01", []byte("sunshine"))))
	em := &Dolphin{Dir: root}

	saves, err := em.Saves()
	if err != nil {
		t.Fatal(err)
	}
	var onDisk syncer.Save
	for _, s := range saves {
		if s.Game == "gc:GALE01" {
			onDisk = s.Save
		}
	}
	fresh, _, _ := em.SaveFor("gc:GALE01", "default")
	melee := string(makeGCI("GALE01", []byte("melee-2")))
	for name, s := range map[string]syncer.Save{"Saves": onDisk, "SaveFor": fresh} {
		for desc, files := range map[string]map[string]string{
			"non-.gci file":          {"account/USA/Card A/notes.txt": melee},
			"other game's header":    {"account/USA/Card A/01-GALE-New.gci": string(makeGCI("GMSE01", []byte("x")))},
			"spoofed name over GMSE": {"account/USA/Card A/01-GMSE-Sunshine.gci": melee},
		} {
			if err := replaceWith(s, files); err == nil {
				t.Errorf("%s: accepted %s", name, desc)
			}
		}
	}
	if got := read(t, filepath.Join(card, "01-GMSE-Sunshine.gci")); got != string(makeGCI("GMSE01", []byte("sunshine"))) {
		t.Fatal("another game's save was overwritten")
	}
	if err := replaceWith(onDisk, map[string]string{"account/USA/Card A/01-GALE-Melee.gci": melee}); err != nil {
		t.Fatalf("pull over the game's own file: %v", err)
	}
	if got := read(t, filepath.Join(card, "01-GALE-Melee.gci")); got != melee {
		t.Fatal("own save not updated")
	}
}

func TestPPSSPPAndPCSX2PullsStayInTheirGame(t *testing.T) {
	pspRoot := t.TempDir()
	mkfile(t, filepath.Join(pspRoot, "PSP", "SAVEDATA", "ULUS10041DATA00", "DATA.BIN"), "mine")
	mkfile(t, filepath.Join(pspRoot, "PSP", "SAVEDATA", "ULES001250000", "DATA.BIN"), "other")
	psp := &PPSSPP{Dir: pspRoot}
	pspSaves, err := psp.Saves()
	if err != nil {
		t.Fatal(err)
	}
	var pspDisk syncer.Save
	for _, s := range pspSaves {
		if s.Game == "psp:ULUS10041" {
			pspDisk = s.Save
		}
	}
	pspFresh, _, _ := psp.SaveFor("psp:ULUS10041", "default")
	for name, s := range map[string]syncer.Save{"Saves": pspDisk, "SaveFor": pspFresh} {
		for desc, files := range map[string]map[string]string{
			"other game's slot": {"account/ULES001250000/DATA.BIN": "bad"},
			"top-level file":    {"account/stray.bin": "bad"},
		} {
			if err := replaceWith(s, files); err == nil {
				t.Errorf("psp %s: accepted %s", name, desc)
			}
		}
	}
	if err := replaceWith(pspDisk, map[string]string{"account/ULUS10041DATA00/DATA.BIN": "mine-2"}); err != nil {
		t.Fatalf("psp own file: %v", err)
	}
	if got := read(t, filepath.Join(pspRoot, "PSP", "SAVEDATA", "ULES001250000", "DATA.BIN")); got != "other" {
		t.Fatal("other PSP game's save was touched")
	}

	ps2Root := t.TempDir()
	mkfile(t, filepath.Join(ps2Root, "memcards", "Mcd001.ps2", "BASLUS-20312FFX", "save"), "mine")
	mkfile(t, filepath.Join(ps2Root, "memcards", "Mcd001.ps2", "BESLES-53336MGS3", "save"), "other")
	ps2 := &PCSX2{Dir: ps2Root}
	ps2Saves, err := ps2.Saves()
	if err != nil {
		t.Fatal(err)
	}
	var ps2Disk syncer.Save
	for _, s := range ps2Saves {
		if s.Game == "ps2:SLUS-20312" {
			ps2Disk = s.Save
		}
	}
	ps2Fresh, _, _ := ps2.SaveFor("ps2:SLUS-20312", "default")
	for name, s := range map[string]syncer.Save{"Saves": ps2Disk, "SaveFor": ps2Fresh} {
		for desc, files := range map[string]map[string]string{
			"other game's dir": {"account/Mcd001.ps2/BESLES-53336MGS3/save": "bad"},
			"card-level file":  {"account/Mcd001.ps2/stray": "bad"},
		} {
			if err := replaceWith(s, files); err == nil {
				t.Errorf("ps2 %s: accepted %s", name, desc)
			}
		}
	}
	if err := replaceWith(ps2Disk, map[string]string{"account/Mcd001.ps2/BASLUS-20312FFX/save": "mine-2"}); err != nil {
		t.Fatalf("ps2 own file: %v", err)
	}
	if got := read(t, filepath.Join(ps2Root, "memcards", "Mcd001.ps2", "BESLES-53336MGS3", "save")); got != "other" {
		t.Fatal("other PS2 game's save was touched")
	}
}

// A single-file memory card pulls whole onto a device that doesn't have it,
// and only under a name with the same card id.
func TestPS2CardPull(t *testing.T) {
	root := t.TempDir()
	em := &PCSX2{Flavor: "nethersx2", Dir: root}
	os.MkdirAll(filepath.Join(root, "memcards"), 0o755)

	save, ok, err := em.SaveFor("ps2:CARD-MCD001", "default")
	if err != nil || !ok {
		t.Fatalf("SaveFor: ok=%v err=%v", ok, err)
	}
	body := "whole-card"
	sum := sha256.Sum256([]byte(body))
	fetch := func(string) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(body)), nil }
	for _, bad := range []string{"account/Mcd002.ps2", "account/sub/Mcd001.ps2", "account/Mcd001.bin"} {
		m, _ := manifest.New([]manifest.Entry{{Path: bad, Size: int64(len(body)), SHA256: hex.EncodeToString(sum[:])}})
		if err := save.Replace(m, fetch); err == nil {
			t.Errorf("pulled %s into ps2:CARD-MCD001", bad)
		}
	}
	m, _ := manifest.New([]manifest.Entry{{Path: "account/Mcd001.ps2", Size: int64(len(body)), SHA256: hex.EncodeToString(sum[:])}})
	if err := save.Replace(m, fetch); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "memcards", "Mcd001.ps2")); string(got) != body {
		t.Fatalf("card = %q", got)
	}
}
