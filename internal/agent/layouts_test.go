package agent

import (
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/bulgadev/crossaver/internal/savefs"
)

func mkfile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A user whose 128-bit id, as Eden's legacy folders print it, is
// EC573727F509799675F6E5112C581D7E. In memory (and in profiles.dat) the
// bytes are reversed.
const edenUID = "EC573727F509799675F6E5112C581D7E"

func edenRaw() []byte {
	b, _ := hex.DecodeString(edenUID)
	for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
		b[i], b[j] = b[j], b[i]
	}
	return b
}

func writeProfilesDat(t *testing.T, nand string, name string) {
	b := make([]byte, profilesHeader+maxProfiles*profileSize)
	u := b[profilesHeader:]
	copy(u[0:16], edenRaw())
	copy(u[40:72], name)
	mkfile(t, filepath.Join(nand, "system/save/8000000000000010/su/avators/profiles.dat"), string(b))
}

func TestUIDSpellings(t *testing.T) {
	if got := legacyUID(edenRaw()); got != edenUID {
		t.Fatalf("legacyUID = %s", got)
	}
	raw, err := rawUID(edenUID)
	if err != nil || raw != hex.EncodeToString(edenRaw()) {
		t.Fatalf("rawUID = %s, %v", raw, err)
	}
}

func TestYuzuLegacyLayout(t *testing.T) {
	dir := t.TempDir()
	nand := filepath.Join(dir, "nand")
	writeProfilesDat(t, nand, "bulga")
	save := filepath.Join(nand, "user/save/0000000000000000")
	mkfile(t, filepath.Join(save, edenUID, "0100F2C0115B6000", "progress.sav"), "zelda")
	mkfile(t, filepath.Join(save, zeroUID, "0100F2C0115B6000", "device.bin"), "shared")
	mkfile(t, filepath.Join(save, zeroUID, "01006F8002326000", "island.dat"), "device only")

	y := &Yuzu{Flavor: "eden", Dir: dir}
	profiles, err := y.Profiles()
	if err != nil || len(profiles) != 1 || profiles[0].ID != edenUID || profiles[0].Label != "bulga" {
		t.Fatalf("profiles = %+v, %v", profiles, err)
	}

	saves, err := y.Saves()
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(saves, func(i, j int) bool { return saves[i].Game < saves[j].Game })
	if len(saves) != 2 {
		t.Fatalf("saves = %+v", saves)
	}
	if saves[0].Game != "switch:01006F8002326000" || saves[1].Game != "switch:0100F2C0115B6000" {
		t.Fatalf("games: %s, %s", saves[0].Game, saves[1].Game)
	}

	m, err := saves[1].Save.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, e := range m.Entries() {
		paths = append(paths, e.Path)
	}
	if len(paths) != 2 || paths[0] != "account/progress.sav" || paths[1] != "device/device.bin" {
		t.Fatalf("paths = %v", paths)
	}
}

func TestYuzuPrefersNewerLayout(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "nand/user/save")
	raw, _ := rawUID(edenUID)
	// Title id with a non-zero low byte: the newer layout masks it off.
	mkfile(t, filepath.Join(root, "account", raw, "0100F2C0115B6000", "0", "new.sav"), "new")
	mkfile(t, filepath.Join(root, "0000000000000000", edenUID, "0100F2C0115B6001", "old.sav"), "old")

	y := &Yuzu{Flavor: "eden", Dir: dir}
	save, ok, err := y.SaveFor("switch:0100F2C0115B6001", edenUID)
	if err != nil || !ok {
		t.Fatal(err)
	}
	want := filepath.Join(root, "account", raw, "0100F2C0115B6000", "0")
	if d := save.(savefs.Dir); d.Areas["account"] != want {
		t.Fatalf("account area = %s, want %s", d.Areas["account"], want)
	}
}

func TestYuzuSaveForNewGameUsesLegacy(t *testing.T) {
	dir := t.TempDir()
	y := &Yuzu{Flavor: "eden", Dir: dir}
	save, ok, err := y.SaveFor("switch:0100F2C0115B6000", edenUID)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	want := filepath.Join(dir, "nand/user/save/0000000000000000", edenUID, "0100F2C0115B6000")
	if d := save.(savefs.Dir); d.Areas["account"] != want {
		t.Fatalf("account = %s", d.Areas["account"])
	}
}

// buildIndex writes an imkvdb.arc with the given entries.
type idxEntry struct {
	program uint64
	high    uint64
	low     uint64
	typ     byte
	saveID  uint64
	space   byte
	state   byte
}

func buildIndex(entries []idxEntry) []byte {
	le := binary.LittleEndian
	b := make([]byte, 12)
	le.PutUint32(b, kvdbMagic)
	le.PutUint32(b[8:], uint32(len(entries)))
	for _, e := range entries {
		hdr := make([]byte, 12)
		le.PutUint32(hdr, kvdbEntryMagic)
		le.PutUint32(hdr[4:], 0x40)
		le.PutUint32(hdr[8:], 0x40)
		key, val := make([]byte, 0x40), make([]byte, 0x40)
		le.PutUint64(key, e.program)
		le.PutUint64(key[0x08:], e.high)
		le.PutUint64(key[0x10:], e.low)
		key[0x20] = e.typ
		le.PutUint64(val, e.saveID)
		val[0x18] = e.space
		val[0x19] = e.state
		b = append(b, hdr...)
		b = append(b, key...)
		b = append(b, val...)
	}
	return b
}

func TestRyujinxIndex(t *testing.T) {
	dir := t.TempDir()
	const zelda = 0x0100F2C0115B6000
	idx := buildIndex([]idxEntry{
		{program: zelda, high: 1, low: 0, typ: saveTypeAcct, saveID: 0x5, space: spaceUser},
		{program: zelda, typ: saveTypeDevice, saveID: 0x6, space: spaceUser},
		{program: 0x01006F8002326000, high: 1, low: 0, typ: saveTypeAcct, saveID: 0x7, space: spaceUser, state: stateDeleted},
		{program: 0x0100000000001000, typ: 0, saveID: 0x8, space: 0}, // system save, ignored
	})
	mkfile(t, filepath.Join(dir, "bis/system/save/8000000000000000/0/imkvdb.arc"), string(idx))
	mkfile(t, filepath.Join(dir, "bis/user/save/0000000000000005/0/progress.sav"), "zelda")
	mkfile(t, filepath.Join(dir, "bis/user/save/0000000000000005/1/progress.sav"), "working copy, not read")
	mkfile(t, filepath.Join(dir, "system/Profiles.json"),
		`{"profiles":[{"user_id":"00000000000000010000000000000000","name":"RyuPlayer"}],"last_opened":"00000000000000010000000000000000"}`)

	r := &Ryujinx{Dir: dir}
	profiles, err := r.Profiles()
	if err != nil || len(profiles) != 1 || profiles[0].Label != "RyuPlayer" {
		t.Fatalf("profiles = %+v, %v", profiles, err)
	}
	saves, err := r.Saves()
	if err != nil || len(saves) != 1 {
		t.Fatalf("saves = %+v, %v", saves, err)
	}
	s := saves[0]
	if s.Game != "switch:0100F2C0115B6000" || s.Profile != profiles[0].ID {
		t.Fatalf("save = %+v", s)
	}
	m, _ := s.Save.Manifest()
	if len(m.Entries()) != 1 || m.Entries()[0].Path != "account/progress.sav" {
		t.Fatalf("manifest = %+v", m.Entries())
	}
	if d := s.Save.(savefs.Dir); d.Areas["device"] != filepath.Join(dir, "bis/user/save/0000000000000006/0") {
		t.Fatalf("device area = %s", d.Areas["device"])
	}

	if _, ok, _ := r.SaveFor("switch:01006F8002326000", profiles[0].ID); ok {
		t.Fatal("a deleted index entry was offered as a save")
	}
}

func TestRyujinxRejectsCorruptIndex(t *testing.T) {
	idx := buildIndex([]idxEntry{{program: 1, typ: saveTypeAcct, space: spaceUser}})
	if _, err := parseSaveIndex(idx[:len(idx)-10]); err == nil {
		t.Fatal("truncated index parsed")
	}
	if _, err := parseSaveIndex([]byte("nope")); err == nil {
		t.Fatal("garbage parsed")
	}
}

func TestCemu(t *testing.T) {
	dir := t.TempDir()
	mlc := filepath.Join(dir, "mlc01")
	// "Bulga" in UTF-16BE, hex, NUL padded.
	mkfile(t, filepath.Join(mlc, "usr/save/system/act/80000001/account.dat"),
		"AccountInstance_20120705\nPersistentId=80000001\nMiiName=00420075006c0067006100000000\n")
	mkfile(t, filepath.Join(mlc, "usr/save/00050000/101c9500/user/80000001/game.sav"), "botw")
	mkfile(t, filepath.Join(mlc, "usr/save/00050000/101c9500/user/common/shared.dat"), "common")
	mkfile(t, filepath.Join(mlc, "usr/save/00050000/101c9500/meta/meta.xml"), "<meta/>")

	c := &Cemu{Dir: dir}
	profiles, err := c.Profiles()
	if err != nil || len(profiles) != 1 || profiles[0].Label != "Bulga" || profiles[0].ID != "80000001" {
		t.Fatalf("profiles = %+v, %v", profiles, err)
	}
	saves, err := c.Saves()
	if err != nil || len(saves) != 1 || saves[0].Game != "wiiu:00050000-101C9500" {
		t.Fatalf("saves = %+v, %v", saves, err)
	}
	m, _ := saves[0].Save.Manifest()
	var paths []string
	for _, e := range m.Entries() {
		paths = append(paths, e.Path)
	}
	if len(paths) != 2 || paths[0] != "account/game.sav" || paths[1] != "device/shared.dat" {
		t.Fatalf("paths = %v (meta/ must not be synced)", paths)
	}
}
