package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bulgadev/crossaver/internal/manifest"
)

const (
	marioMD5 = "20B854B239203BAF6C961B850A4A51A2"
	zeldaMD5 = "5BD1FE107BF8106B2AB6650ABECD54D6"
)

func TestMupen64PlusFZLayout(t *testing.T) {
	dir := t.TempDir()
	gd := filepath.Join(dir, "GameData")
	mkfile(t, filepath.Join(gd, "SUPER MARIO 64 U "+marioMD5, "SramData", "SUPER MARIO 64.eep"), "stars")
	mkfile(t, filepath.Join(gd, "SUPER MARIO 64 U "+marioMD5, "SlotSaves", "state.st0"), "not a save")
	mkfile(t, filepath.Join(gd, zeldaMD5, "SramData", "ZELDA.sra"), "hearts")
	mkfile(t, filepath.Join(gd, "Not a game", "SramData", "x"), "x")
	mkfile(t, filepath.Join(gd, "SUPER MARIO 64.eep"), "flat file")

	em, err := NewEmulator("mupen64plusfz", dir)
	if err != nil {
		t.Fatal(err)
	}
	saves, err := em.Saves()
	if err != nil {
		t.Fatal(err)
	}
	if len(saves) != 2 || saves[0].Game != "n64:"+marioMD5 || saves[0].Title != "SUPER MARIO 64" || saves[1].Game != "n64:"+zeldaMD5 || saves[1].Title != "" {
		t.Fatalf("saves = %+v", saves)
	}
	m, err := saves[0].Save.Manifest()
	if err != nil || len(m.Entries()) != 1 || m.Entries()[0].Path != "account/SUPER MARIO 64.eep" {
		t.Fatalf("manifest = %+v, %v", m.Entries(), err)
	}
	if !handlesGame(em, "n64:"+marioMD5) || handlesGame(em, "ps2:SLUS-20312") {
		t.Fatal("handlesGame")
	}

	if _, ok, err := em.SaveFor("n64:0123456789ABCDEF0123456789ABCDEF", "default"); ok || err != nil {
		t.Fatalf("a game never started here took a save: ok=%v err=%v", ok, err)
	}
	save, ok, err := em.SaveFor("n64:"+zeldaMD5, "default")
	if err != nil || !ok {
		t.Fatalf("SaveFor: ok=%v err=%v", ok, err)
	}
	body := "more hearts"
	sum := sha256.Sum256([]byte(body))
	next, _ := manifest.New([]manifest.Entry{{Path: "account/ZELDA.sra", Size: int64(len(body)), SHA256: hex.EncodeToString(sum[:])}})
	err = save.Replace(next, func(string) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(body)), nil })
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(gd, zeldaMD5, "SramData", "ZELDA.sra")); string(got) != body {
		t.Fatalf("pulled = %q", got)
	}
}
