package agent

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/savefs"
	"github.com/bulgadev/crossaver/internal/syncer"
)

// Azahar is the layout of the Nintendo 3DS emulators Azahar, Citra and Lime3DS
// on PC and Android (src/core/file_sys/archive_sdmc.cpp).
//
// Saves live under the emulated SD card's standard 3DS title tree:
//
//	sdmc/Nintendo 3DS/<id0>/<id1>/title/<high8>/<low8>/data/00000001/
//
// where <high8> is 00040000 (games/applications) or 00040002 (demos), and
// <id0>/<id1> default to 32 zeros. Each maps to "3ds:<HIGH8>-<LOW8>" with
// area account/.
type Azahar struct {
	Flavor string // "azahar", "citra" or "lime3ds"
	Dir    string // emulator user folder holding sdmc/ (or sdmc/ directly)
}

const (
	azaharDefaultProfile = "default"
	azaharZeroID         = "00000000000000000000000000000000"
)

var ctrSaveCategories = []string{"00040000", "00040002"}

// Name implements Emulator.
func (a *Azahar) Name() string {
	if a.Flavor != "" {
		return a.Flavor
	}
	return "azahar"
}

// Root implements Emulator.
func (a *Azahar) Root() string { return a.Dir }

// Processes implements Emulator.
func (a *Azahar) Processes() []string {
	f := a.Name()
	return []string{f, f + ".exe", f + "-qt", f + "-qt.exe", f + ".AppImage"}
}

// Profiles implements Emulator.
func (a *Azahar) Profiles() ([]Profile, error) {
	return []Profile{{ID: azaharDefaultProfile, Label: "Saves"}}, nil
}

// titleRoot locates the "title" directory inside sdmc/Nintendo 3DS/<id0>/<id1>/title.
// When none exists yet, it returns the standard all-zero id0/id1 path so new
// saves can be pulled before a game has ever run.
func (a *Azahar) titleRoot() string {
	n3ds := filepath.Join(a.Dir, "sdmc", "Nintendo 3DS")
	if !dirExists(n3ds) && dirExists(filepath.Join(a.Dir, "Nintendo 3DS")) {
		n3ds = filepath.Join(a.Dir, "Nintendo 3DS")
	}
	if id0s, err := readDirNames(n3ds); err == nil {
		sort.Strings(id0s)
		for _, id0 := range id0s {
			if !isHex(id0, 32) {
				continue
			}
			id1s, err := readDirNames(filepath.Join(n3ds, id0))
			if err != nil {
				continue
			}
			sort.Strings(id1s)
			for _, id1 := range id1s {
				if !isHex(id1, 32) {
					continue
				}
				return filepath.Join(n3ds, id0, id1, "title")
			}
		}
	}
	return filepath.Join(n3ds, azaharZeroID, azaharZeroID, "title")
}

// Saves implements Emulator.
func (a *Azahar) Saves() ([]LocalSave, error) {
	root := a.titleRoot()
	var out []LocalSave
	for _, high := range ctrSaveCategories {
		base := filepath.Join(root, high)
		lows, err := readDirNames(base)
		if err != nil {
			return nil, err
		}
		sort.Strings(lows)
		for _, low := range lows {
			if !isHex(low, 8) {
				continue
			}
			dataDir := filepath.Join(base, low, "data", "00000001")
			if !dirExists(dataDir) {
				continue
			}
			game := "3ds:" + strings.ToUpper(high) + "-" + strings.ToUpper(low)
			out = append(out, LocalSave{
				Game:    game,
				Profile: azaharDefaultProfile,
				Save: savefs.Dir{Areas: map[string]string{
					manifest.AreaAccount: dataDir,
				}},
			})
		}
	}
	return out, nil
}

// SaveFor implements Emulator.
func (a *Azahar) SaveFor(game, profile string) (syncer.Save, bool, error) {
	if profile != azaharDefaultProfile {
		return nil, false, nil
	}
	id, ok := strings.CutPrefix(game, "3ds:")
	if !ok {
		return nil, false, nil
	}
	high, low, ok := strings.Cut(id, "-")
	if !ok || !isHex(high, 8) || !isHex(low, 8) {
		return nil, false, nil
	}
	dataDir := filepath.Join(a.titleRoot(), strings.ToLower(high), strings.ToLower(low), "data", "00000001")
	return savefs.Dir{Areas: map[string]string{
		manifest.AreaAccount: dataDir,
	}}, true, nil
}
