package transfer

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/bulgadev/crossaver/internal/manifest"
)

const (
	zelda = "switch:0100F2C0115B6000"
	user  = "EC573727F509799675F6E5112C581D7E"
	hash  = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
)

func files(paths ...string) []File {
	out := make([]File, len(paths))
	for i, p := range paths {
		out[i] = File{Path: p, SHA256: hash}
	}
	return out
}

func paths(m manifest.Manifest) string {
	var out []string
	for _, e := range m.Entries() {
		out = append(out, e.Path)
	}
	return strings.Join(out, " ")
}

func current(paths ...string) manifest.Manifest {
	var entries []manifest.Entry
	for _, p := range paths {
		entries = append(entries, manifest.Entry{Path: p, SHA256: hash})
	}
	m, err := manifest.New(entries)
	if err != nil {
		panic(err)
	}
	return m
}

func TestDetect(t *testing.T) {
	for _, tc := range []struct {
		name    string
		game    string
		current manifest.Manifest
		files   []File
		layout  string
		want    string
		skipped []string
	}{
		{
			name:   "crossaver download, unzipped into a folder",
			game:   zelda,
			files:  files("zelda-v12/account/progress.sav", "zelda-v12/device/system.sav", ".DS_Store"),
			layout: "a zip downloaded from crossaver",
			want:   "account/progress.sav device/system.sav",
		},
		{
			name: "Eden, the whole user folder with both areas",
			game: zelda,
			files: files(
				"nand/user/save/0000000000000000/"+user+"/0100F2C0115B6000/slot1/progress.sav",
				"nand/user/save/0000000000000000/00000000000000000000000000000000/0100F2C0115B6000/system.sav",
				"nand/user/save/cache/0000000000000000/ignored.bin",
			),
			layout:  "an Eden or yuzu folder",
			want:    "account/slot1/progress.sav device/system.sav",
			skipped: []string{"nand/user/save/cache/0000000000000000/ignored.bin"},
		},
		{
			name: "Eden's newer folders, which drop the title id's last byte",
			game: "switch:0100F2C0115B6001",
			files: files(
				"account/7e1d582c11e5f67596790ff509727375/0100F2C0115B6000/0/progress.sav",
				"device/0100F2C0115B6000/0/system.sav",
			),
			layout: "an Eden or yuzu folder",
			want:   "account/progress.sav device/system.sav",
		},
		{
			name: "Cemu, a game's folder",
			game: "wiiu:00050000-101C9500",
			files: files(
				"101c9500/user/80000001/game.dat",
				"101c9500/user/common/settings.dat",
				"101c9500/meta/meta.xml",
			),
			layout:  "a Cemu folder",
			want:    "account/game.dat device/settings.dat",
			skipped: []string{"101c9500/meta/meta.xml"},
		},
		{
			name: "Ryujinx, a save id folder with both copies",
			game: zelda,
			files: files(
				"000000000000000a/0/progress.sav", "000000000000000a/0/slot/1.sav",
				"000000000000000a/1/progress.sav", "000000000000000a/1/slot/1.sav",
			),
			layout:  "a Ryujinx folder",
			want:    "account/progress.sav account/slot/1.sav",
			skipped: []string{"000000000000000a/1/progress.sav", "000000000000000a/1/slot/1.sav"},
		},
		{
			name:   "a save whose own folders are called 0 and 1 isn't Ryujinx",
			game:   zelda,
			files:  files("save/0/a.sav", "save/1/b.sav"),
			layout: "a save folder",
			want:   "account/0/a.sav account/1/b.sav",
		},
		{
			name:   "JKSV backup folder",
			game:   zelda,
			files:  files("Link - 2026-12-01 @ 18.42.10/progress.sav", "Link - 2026-12-01 @ 18.42.10/slot/1.sav"),
			layout: "a save folder",
			want:   "account/progress.sav account/slot/1.sav",
		},
		{
			name:   "files picked by hand",
			game:   zelda,
			files:  files("progress.sav", "option.sav"),
			layout: "a save folder",
			want:   "account/option.sav account/progress.sav",
		},
		{
			name:    "a save whose only content is one folder keeps it, going by the current save",
			game:    zelda,
			current: current("account/slot1/progress.sav", "account/slot1/option.sav"),
			files:   files("backup/slot1/progress.sav", "backup/slot1/option.sav"),
			layout:  "a save folder",
			want:    "account/slot1/option.sav account/slot1/progress.sav",
		},
		{
			name:   "Windows paths",
			game:   zelda,
			files:  files(`Save\progress.sav`, `Save\slot\1.sav`),
			layout: "a save folder",
			want:   "account/progress.sav account/slot/1.sav",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Detect(tc.game, tc.current, tc.files)
			if err != nil {
				t.Fatal(err)
			}
			if got.Layout != tc.layout || paths(got.Manifest) != tc.want {
				t.Errorf("got %s: %s\nwant %s: %s", got.Layout, paths(got.Manifest), tc.layout, tc.want)
			}
			slices.Sort(got.Skipped)
			if !slices.Equal(got.Skipped, tc.skipped) {
				t.Errorf("skipped %v, want %v", got.Skipped, tc.skipped)
			}
		})
	}
}

func TestDetectRefuses(t *testing.T) {
	for _, tc := range []struct {
		name  string
		game  string
		files []File
		want  Problem
	}{
		{"nothing but junk", zelda, files("__MACOSX/._a", ".DS_Store", "Thumbs.db"), ErrEmpty},
		{"another game's Eden folder", zelda, files("save/0000000000000000/" + user + "/01007EF00011E000/a.sav"), ErrOtherGame},
		{"two users in an Eden folder", zelda, files(
			"save/0000000000000000/"+user+"/0100F2C0115B6000/a.sav",
			"save/0000000000000000/00000000000000000000000000000002/0100F2C0115B6000/a.sav",
		), ErrSeveral},
		{"two Cemu users", "wiiu:00050000-101C9500", files("user/80000001/a.dat", "user/80000002/a.dat"), ErrSeveral},
		{"another Wii U game", "wiiu:00050000-101C9500", files("10143500/user/80000001/a.dat"), ErrOtherGame},
		{"two Ryujinx saves", zelda, files(
			"000000000000000a/0/a.sav", "000000000000000a/1/a.sav",
			"000000000000000b/0/a.sav", "000000000000000b/1/a.sav",
		), ErrSeveral},
		{"a folder of JKSV backups", zelda, files(
			"Link - 2026-12-01 @ 18.42.10/a.sav", "Link - 2026-11-20 @ 09.00.00/a.sav",
		), ErrBackups},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Detect(tc.game, manifest.Manifest{}, tc.files); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestCheckName(t *testing.T) {
	for name, ok := range map[string]bool{
		"switch-0100F2C0115B6000-Link-12.zip":           true,
		"Downloads/switch-0100f2c0115b6000-Link-12.zip": true,
		"switch-0100B7D0022EE000-Link-3.zip":            false,
		"wiiu-00050000-101C9500-Link-3.zip":             false,
		"my zelda save.zip":                             true,
		"switch-0100B7D0022EE000-Link-3 (renamed).zip":  false,
	} {
		if err := CheckName(name, zelda); (err == nil) != ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestOtherGameMatches(t *testing.T) {
	for _, tc := range []struct {
		o    OtherGame
		game string
		want bool
	}{
		{OtherGame{"switch", "0100F2C0115B6000"}, zelda, true},
		{OtherGame{"switch", "0100F2C0115B6000"}, "switch:0100F2C0115B6001", true}, // Eden's newer folders
		{OtherGame{"switch", "0100B7D0022EE000"}, zelda, false},
		{OtherGame{"wiiu", "101C9500"}, "wiiu:00050000-101C9500", true},
		{OtherGame{"wiiu", "101C9500"}, "switch:00050000101C9500", false},
	} {
		if got := tc.o.Matches(tc.game); got != tc.want {
			t.Errorf("%+v matches %s: %v", tc.o, tc.game, got)
		}
	}
	var other OtherGame
	if err := CheckName("wiiu-00050000-101C9500-Me-1.zip", zelda); !errors.As(err, &other) || !other.Matches("wiiu:00050000-101C9500") {
		t.Errorf("CheckName: %v", err)
	}
}
