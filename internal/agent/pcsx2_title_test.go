package agent

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/ps2mc/ps2mctest"
)

func TestPS2CardTitles(t *testing.T) {
	dir := t.TempDir()
	cards := filepath.Join(dir, "memcards")
	os.MkdirAll(cards, 0o755)
	write := func(name string, saves []ps2mctest.Save) {
		if err := os.WriteFile(filepath.Join(cards, name), ps2mctest.Card(saves, true), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("Mcd001.ps2", []ps2mctest.Save{
		{Dir: "BADATA-SYSTEM", Title: "Your System Configuration"},
		{Dir: "BASCUS-97472SOTC", Title: "ＳＨＡＤＯＷ　ＯＦ　ＴＨＥＣＯＬＯＳＳＵＳ", Break: 26},
		{Dir: "BASLUS-21050", Title: "Persona 3 FES"},
		{Dir: "BASLUS-21050SYS", Title: "Persona 3 FES"}, // a second folder for the same game
		{Dir: "BESLES-53540"}, // no icon.sys: its serial
		{Dir: "BASLUS-21000", Title: "Fourth Game"},
		{Dir: "BASLUS-21001", Title: "Fifth Game"},
	})
	write("Mcd002.ps2", []ps2mctest.Save{{Dir: "BADATA-SYSTEM", Title: "Your System Configuration"}})
	os.WriteFile(filepath.Join(cards, "Mcd003.ps2"), []byte("not a card"), 0o644)

	saves, err := (&PCSX2{Flavor: "nethersx2", Dir: dir}).Saves()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, s := range saves {
		got[s.Game] = s.Title
	}
	want := map[string]string{
		"ps2:CARD-MCD001": "Mcd001 · SHADOW OF THE COLOSSUS, Persona 3 FES, SLES-53540 and 2 more",
		"ps2:CARD-MCD002": "Memory card Mcd002",
		"ps2:CARD-MCD003": "Memory card Mcd003",
	}
	for game, title := range want {
		if got[game] != title {
			t.Errorf("%s: title %q, want %q", game, got[game], title)
		}
	}
}

func TestPS2FolderCardTitle(t *testing.T) {
	dir := t.TempDir()
	save := filepath.Join(dir, "memcards", "Mcd001.ps2", "BASLUS-21050")
	os.MkdirAll(save, 0o755)
	icon := make([]byte, 964)
	copy(icon, "PS2D")
	copy(icon[0xC0:], "Persona 3 FES")
	os.WriteFile(filepath.Join(save, "icon.sys"), icon, 0o644)
	os.WriteFile(filepath.Join(save, "data"), []byte("save"), 0o644)

	saves, err := (&PCSX2{Dir: dir}).Saves()
	if err != nil {
		t.Fatal(err)
	}
	if len(saves) != 1 || saves[0].Game != "ps2:SLUS-21050" || saves[0].Title != "Persona 3 FES" {
		t.Fatalf("saves = %+v", saves)
	}
}

// A card never formatted holds no save: it isn't listed, and the server's
// card is pulled over it instead of conflicting with it.
func TestPS2BlankCard(t *testing.T) {
	dir := t.TempDir()
	cards := filepath.Join(dir, "memcards")
	os.MkdirAll(cards, 0o755)
	blank := bytes.Repeat([]byte{0xFF}, 8650752)
	os.WriteFile(filepath.Join(cards, "Mcd001.ps2"), blank, 0o644)
	em := &PCSX2{Flavor: "nethersx2", Dir: dir}

	saves, err := em.Saves()
	if err != nil || len(saves) != 0 {
		t.Fatalf("saves = %+v, %v", saves, err)
	}
	found, ok, err := em.SaveFor("ps2:CARD-MCD001", "default")
	if err != nil || !ok {
		t.Fatalf("SaveFor: ok=%v err=%v", ok, err)
	}
	p, ok := found.(Placeholder)
	if !ok {
		t.Fatalf("a blank card isn't a placeholder: %T", found)
	}
	if m, err := p.Manifest(); err != nil || len(m.Entries()) != 1 {
		t.Fatalf("a blank card as it is = %+v, %v", m, err)
	}
	save := p.Empty()
	if m, err := save.Manifest(); err != nil || len(m.Entries()) != 0 {
		t.Fatalf("a blank card emptied = %+v, %v", m, err)
	}

	card := ps2mctest.Card([]ps2mctest.Save{{Dir: "BASLUS-21050", Title: "Persona 3 FES"}}, true)
	sum := sha256.Sum256(card)
	m, _ := manifest.New([]manifest.Entry{{Path: "account/Mcd001.ps2", Size: int64(len(card)), SHA256: hex.EncodeToString(sum[:])}})
	fetch := func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(card)), nil }
	if err := save.Replace(m, fetch); err != nil {
		t.Fatal(err)
	}
	saves, err = em.Saves()
	if err != nil || len(saves) != 1 || saves[0].Title != "Mcd001 · Persona 3 FES" {
		t.Fatalf("after the pull: %+v, %v", saves, err)
	}
}
