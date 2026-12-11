package agent

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/savefs"
	"github.com/bulgadev/crossaver/internal/syncer"
	"github.com/bulgadev/crossaver/internal/vfs"
)

// Dolphin is the layout of the Dolphin GameCube and Wii emulator on PC and
// Android (Source/Core/Core/HW/EXI/EXI_DeviceMemoryCard.cpp and
// Source/Core/Common/NandPaths.cpp).
//
// It handles two save systems under Dolphin's user folder:
//
//   - GameCube GCI folders: GC/<Region>/Card A/*.gci (and Card B). Each .gci
//     header starts with the 4-byte ASCII Game Code and 2-byte Maker Code
//     (6 chars, e.g. GALE01). Files sharing a Game ID map to "gc:<GAMEID>"
//     with manifest paths "account/<Region>/Card A/<file>.gci".
//   - Wii NAND saves: Wii/title/<high8>/<low8>/data/, where <high8> is
//     00010000 (disc), 00010001 (channels/WiiWare/VC) or 00010004 (disc
//     channels). Each maps to "wii:<HIGH8>-<LOW8>" with area account/.
type Dolphin struct {
	Dir string // Dolphin user directory holding GC/ and Wii/
}

const dolphinDefaultProfile = "default"

var wiiSaveCategories = []string{"00010000", "00010001", "00010004"}

// Name implements Emulator.
func (d *Dolphin) Name() string { return "dolphin" }

// Root implements Emulator.
func (d *Dolphin) Root() string { return d.Dir }

// Processes implements Emulator.
func (d *Dolphin) Processes() []string {
	return []string{"dolphin-emu", "dolphin-emu-qt2", "Dolphin", "Dolphin.exe"}
}

// Profiles implements Emulator.
func (d *Dolphin) Profiles() ([]Profile, error) {
	return []Profile{{ID: dolphinDefaultProfile, Label: "Saves"}}, nil
}

func (d *Dolphin) gcDir() string  { return filepath.Join(d.Dir, "GC") }
func (d *Dolphin) wiiDir() string { return filepath.Join(d.Dir, "Wii", "title") }

// Saves implements Emulator.
func (d *Dolphin) Saves() ([]LocalSave, error) {
	gcSaves, err := d.gcSaves()
	if err != nil {
		return nil, err
	}
	wiiSaves, err := d.wiiSaves()
	if err != nil {
		return nil, err
	}
	return append(gcSaves, wiiSaves...), nil
}

func (d *Dolphin) gcSaves() ([]LocalSave, error) {
	root := d.gcDir()
	if err := savefs.RecoverFiles(root); err != nil {
		return nil, err
	}
	byGame := map[string][]string{}
	err := vfs.WalkDir(root, func(path string, de fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && path == root {
			return fs.SkipAll
		}
		if err != nil {
			return err
		}
		if de.IsDir() {
			if path != root && strings.HasPrefix(de.Name(), ".") {
				return fs.SkipDir
			}
			return nil
		}
		if !de.Type().IsRegular() || !strings.EqualFold(filepath.Ext(de.Name()), ".gci") {
			return nil
		}
		gid, ok := readGCIGameID(path)
		if !ok {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		game := "gc:" + gid
		byGame[game] = append(byGame[game], manifest.AreaAccount+"/"+filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}

	keys := make([]string, 0, len(byGame))
	for k := range byGame {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make([]LocalSave, 0, len(keys))
	for _, k := range keys {
		paths := byGame[k]
		sort.Strings(paths)
		out = append(out, LocalSave{
			Game:    k,
			Profile: dolphinDefaultProfile,
			Save:    gcFiles(root, strings.TrimPrefix(k, "gc:"), paths),
		})
	}
	return out, nil
}

func (d *Dolphin) wiiSaves() ([]LocalSave, error) {
	var out []LocalSave
	for _, high := range wiiSaveCategories {
		base := filepath.Join(d.wiiDir(), high)
		lows, err := readDirNames(base)
		if err != nil {
			return nil, err
		}
		sort.Strings(lows)
		for _, low := range lows {
			if !isHex(low, 8) {
				continue
			}
			dataDir := filepath.Join(base, low, "data")
			if !dirExists(dataDir) {
				continue
			}
			game := "wii:" + strings.ToUpper(high) + "-" + strings.ToUpper(low)
			out = append(out, LocalSave{
				Game:    game,
				Profile: dolphinDefaultProfile,
				Save: savefs.Dir{Areas: map[string]string{
					manifest.AreaAccount: dataDir,
				}},
			})
		}
	}
	return out, nil
}

// SaveFor implements Emulator.
func (d *Dolphin) SaveFor(game, profile string) (syncer.Save, bool, error) {
	if profile != dolphinDefaultProfile {
		return nil, false, nil
	}
	if gid, ok := strings.CutPrefix(game, "gc:"); ok {
		if !isGCGameID(gid) {
			return nil, false, nil
		}
		return gcFiles(d.gcDir(), gid, nil), true, nil
	}
	if wid, ok := strings.CutPrefix(game, "wii:"); ok {
		high, low, ok := strings.Cut(wid, "-")
		if !ok || !isHex(high, 8) || !isHex(low, 8) {
			return nil, false, nil
		}
		dataDir := filepath.Join(d.wiiDir(), strings.ToLower(high), strings.ToLower(low), "data")
		return savefs.Dir{Areas: map[string]string{
			manifest.AreaAccount: dataDir,
		}}, true, nil
	}
	return nil, false, nil
}

// gcFiles is one GameCube game's .gci files on the shared memory card
// folders. A pull may only write .gci files whose header names this game,
// and only over a file that already belongs to it, so a manifest with a
// spoofed file name can't overwrite another game's save.
func gcFiles(root, gid string, paths []string) *savefs.Files {
	return &savefs.Files{
		Root:  root,
		Paths: paths,
		Allow: func(mp string) error {
			if !strings.EqualFold(filepath.Ext(mp), ".gci") {
				return fmt.Errorf("dolphin: %s is not a .gci file", mp)
			}
			return nil
		},
		Verify: func(staged, dst string) error {
			if id, _ := readGCIGameID(staged); id != gid {
				return fmt.Errorf("dolphin: %s is not a save of gc:%s", filepath.Base(dst), gid)
			}
			if _, err := vfs.Lstat(dst); !errors.Is(err, fs.ErrNotExist) {
				if id, _ := readGCIGameID(dst); id != gid {
					return fmt.Errorf("dolphin: %s belongs to another game", dst)
				}
			}
			return nil
		},
	}
}

// readGCIGameID reads the 6-byte GameCube GameID (4-byte game code + 2-byte
// maker code) from the start of a .gci file header.
func readGCIGameID(path string) (string, bool) {
	f, err := vfs.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	var hdr [64]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return "", false
	}
	gid := strings.ToUpper(string(hdr[:6]))
	if !isGCGameID(gid) {
		return "", false
	}
	return gid, true
}

func isGCGameID(s string) bool {
	if len(s) != 6 {
		return false
	}
	for i := 0; i < 6; i++ {
		c := s[i]
		if !((c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}
