package ps2mc_test

import (
	"compress/gzip"
	"io"
	"os"
	"reflect"
	"testing"

	"github.com/bulgadev/crossaver/internal/ps2mc"
	"github.com/bulgadev/crossaver/internal/ps2mc/ps2mctest"
)

func TestRead(t *testing.T) {
	// Titles as games store them: full-width Shift-JIS over two lines.
	sotc := "ＳＨＡＤＯＷ　ＯＦ　ＴＨＥ" // 26 bytes in Shift-JIS
	saves := []ps2mctest.Save{
		{Dir: "BADATA-SYSTEM", Title: "Your System Configuration"},
		{Dir: "BASCUS-97472", Title: sotc + "ＣＯＬＯＳＳＵＳ", Break: 26},
		{Dir: "BISLPM-66745P4", Title: "ペルソナ４"},
		{Dir: "BESLES-12345"}, // no icon.sys
	}
	want := []ps2mc.Save{
		{Dir: "BASCUS-97472", Title: "SHADOW OF THE COLOSSUS"},
		{Dir: "BISLPM-66745P4", Title: "ペルソナ4"},
		{Dir: "BESLES-12345"},
	}
	for _, ecc := range []bool{true, false} {
		got, err := ps2mc.Read(ps2mctest.Card(saves, ecc))
		if err != nil {
			t.Fatalf("ecc=%v: %v", ecc, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ecc=%v:\n got %+v\nwant %+v", ecc, got, want)
		}
	}
}

func TestReadSpansClusters(t *testing.T) {
	// Enough saves that the root folder takes several clusters.
	var saves []ps2mctest.Save
	for i := 0; i < 9; i++ {
		saves = append(saves, ps2mctest.Save{Dir: "BASLUS-2000" + string(rune('0'+i)), Title: "Game " + string(rune('A'+i))})
	}
	got, err := ps2mc.Read(ps2mctest.Card(saves, true))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 9 || got[8].Title != "Game I" {
		t.Fatalf("got %+v", got)
	}
}

func TestReadRejectsOtherFiles(t *testing.T) {
	card := ps2mctest.Card(nil, true)
	for name, b := range map[string][]byte{
		"empty":      nil,
		"truncated":  card[:len(card)-1],
		"not a card": append([]byte("PS1 card"), make([]byte, 1000)...),
	} {
		if _, err := ps2mc.Read(b); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// A damaged card gives an error or fewer titles, never a panic.
func FuzzRead(f *testing.F) {
	f.Add(uint32(0x3c), uint32(5))
	f.Add(uint32(8*1056), uint32(0xFFFFFFFF))
	f.Add(uint32(9*1056), uint32(0x80000000))
	card := ps2mctest.Card([]ps2mctest.Save{{Dir: "BASLUS-20000", Title: "Game"}}, true)
	f.Fuzz(func(t *testing.T, off, v uint32) {
		b := append([]byte(nil), card...)
		o := int(off) % (len(b) - 4)
		b[o], b[o+1], b[o+2], b[o+3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
		ps2mc.Read(b)
	})
}

// testdata/mymcplus.ps2.gz is a card made by another tool, mymcplus: it
// formatted the card and added two save folders, one with a two-line
// full-width title and one with a Japanese title.
func TestReadMymcplusCard(t *testing.T) {
	f, err := os.Open("testdata/mymcplus.ps2.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ps2mc.Read(b)
	if err != nil {
		t.Fatal(err)
	}
	want := []ps2mc.Save{
		{Dir: "BASCUS-97472SOTC", Title: "SHADOW OF THE COLOSSUS"},
		{Dir: "BISLPM-66745P4", Title: "ペルソナ4"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}
