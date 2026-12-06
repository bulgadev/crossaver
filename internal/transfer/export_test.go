package transfer

import (
	"slices"
	"strings"
	"testing"
)

func TestFormats(t *testing.T) {
	profiles := []Profile{
		{"eden:" + user, "Ana"},
		{"eden:" + user, "Ana"}, // the same profile on a second PC
		{"ryujinx:" + strings.ToLower(user), "Ana"},
		{"cemu:80000002", "Ana"},
	}
	var keys []string
	for _, f := range Formats(zelda, profiles) {
		keys = append(keys, f.Key+"="+f.Name)
	}
	if want := []string{"jksv=JKSV or Checkpoint", "yuzu:" + user + "=Eden · Ana"}; !slices.Equal(keys, want) {
		t.Errorf("switch: %v", keys)
	}
	keys = nil
	for _, f := range Formats("wiiu:00050000-101C9500", nil) {
		keys = append(keys, f.Key)
	}
	if !slices.Equal(keys, []string{"cemu:80000001"}) {
		t.Errorf("wiiu without profiles: %v", keys)
	}
}

// Every format comes back in through Detect as the same save.
func TestExportRoundTrip(t *testing.T) {
	save := current("account/progress.sav", "account/slot/1.sav", "device/system.sav")
	for _, tc := range []struct {
		format, game string
		want         string
	}{
		{"", zelda, "account/progress.sav account/slot/1.sav device/system.sav"},
		{"jksv", zelda, "account/progress.sav account/slot/1.sav"},
		{"yuzu:" + user, "switch:0100F2C0115B6001", "account/progress.sav account/slot/1.sav device/system.sav"},
		{"cemu:80000001", "wiiu:00050000-101C9500", "account/progress.sav account/slot/1.sav device/system.sav"},
	} {
		layout, err := Export(tc.format, tc.game)
		if err != nil {
			t.Fatal(err)
		}
		var files []File
		for _, e := range save.Entries() {
			for _, p := range layout(e.Path) {
				files = append(files, File{Path: "download/" + p, SHA256: e.SHA256})
			}
		}
		// The current save matters only for plain folders, where it
		// shows how deep the save starts.
		got, err := Detect(tc.game, save, files)
		if err != nil {
			t.Fatalf("%s: %v", tc.format, err)
		}
		if p := paths(got.Manifest); p != tc.want {
			t.Errorf("%s: came back as %s", tc.format, p)
		}
	}
}

func TestExportPaths(t *testing.T) {
	layout, _ := Export("yuzu:"+user, "switch:0100F2C0115B6001")
	got := layout("account/a.sav")
	want := []string{
		"nand/user/save/0000000000000000/" + user + "/0100F2C0115B6001/a.sav",
		"nand/user/save/account/7e1d582c11e5f675967909f5273757ec/0100F2C0115B6000/0/a.sav",
	}
	if !slices.Equal(got, want) {
		t.Errorf("eden: %v", got)
	}
	for _, bad := range [][2]string{{"yuzu:nothex", zelda}, {"cemu:80000001", zelda}, {"jksv", "wiiu:00050000-101C9500"}, {"eden", zelda}} {
		if _, err := Export(bad[0], bad[1]); err == nil {
			t.Errorf("%s for %s: no error", bad[0], bad[1])
		}
	}
}
