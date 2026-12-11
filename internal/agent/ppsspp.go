package agent

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/savefs"
	"github.com/bulgadev/crossaver/internal/syncer"
	"github.com/bulgadev/crossaver/internal/vfs"
)

// PPSSPP is the layout of the PPSSPP PlayStation Portable emulator on PC and
// Android (Core/HLE/sceUtility.cpp, memstick/PSP/SAVEDATA/).
//
// Saves live in subdirectories of PSP/SAVEDATA/, named "<GameID><SlotSuffix>"
// where GameID is the 9-character PSP product code (4 letters + 5 digits, e.g.
// ULUS10041DATA00, ULES001250000). All slots sharing one GameID are grouped
// onto a single crossaver line "psp:<GameID>", with manifest paths
// "account/<SaveDir>/<file>".
type PPSSPP struct {
	Dir string // PPSSPP user/memstick directory (or SAVEDATA directly)
}

const ppssppDefaultProfile = "default"

// Name implements Emulator.
func (p *PPSSPP) Name() string { return "ppsspp" }

// Root implements Emulator.
func (p *PPSSPP) Root() string { return p.Dir }

// Processes implements Emulator.
func (p *PPSSPP) Processes() []string {
	return []string{"PPSSPPWindows64.exe", "PPSSPPWindows.exe", "PPSSPPSDL", "PPSSPPQt", "ppsspp"}
}

// Profiles implements Emulator.
func (p *PPSSPP) Profiles() ([]Profile, error) {
	return []Profile{{ID: ppssppDefaultProfile, Label: "Saves"}}, nil
}

// saveDataDir resolves PSP/SAVEDATA under Dir. It accepts the memstick root,
// a parent holding memstick/, a PSP/ folder, or SAVEDATA/ itself.
func (p *PPSSPP) saveDataDir() string {
	candidates := []string{
		filepath.Join(p.Dir, "PSP", "SAVEDATA"),
		filepath.Join(p.Dir, "memstick", "PSP", "SAVEDATA"),
		filepath.Join(p.Dir, "SAVEDATA"),
	}
	for _, c := range candidates {
		if dirExists(c) {
			return c
		}
	}
	if strings.EqualFold(filepath.Base(p.Dir), "SAVEDATA") {
		return p.Dir
	}
	if dirExists(filepath.Join(p.Dir, "memstick")) {
		return filepath.Join(p.Dir, "memstick", "PSP", "SAVEDATA")
	}
	if dirExists(filepath.Join(p.Dir, "PSP")) {
		return filepath.Join(p.Dir, "PSP", "SAVEDATA")
	}
	// Default on Android and portable installs: <Dir>/PSP/SAVEDATA.
	return filepath.Join(p.Dir, "PSP", "SAVEDATA")
}

// pspGameID extracts the 9-character PSP product code prefix (e.g. "ULUS10041")
// from a SAVEDATA subdirectory name.
func pspGameID(dirName string) (string, bool) {
	if len(dirName) < 9 {
		return "", false
	}
	prefix := strings.ToUpper(dirName[:9])
	for i := 0; i < 4; i++ {
		if prefix[i] < 'A' || prefix[i] > 'Z' {
			return "", false
		}
	}
	for i := 4; i < 9; i++ {
		if prefix[i] < '0' || prefix[i] > '9' {
			return "", false
		}
	}
	return prefix, true
}

// Saves implements Emulator.
func (p *PPSSPP) Saves() ([]LocalSave, error) {
	root := p.saveDataDir()
	if err := savefs.RecoverFiles(root); err != nil {
		return nil, err
	}
	entries, err := vfs.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	type group struct {
		game  string
		title string
		paths []string
	}
	byGame := map[string]*group{}

	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		gid, ok := pspGameID(e.Name())
		if !ok {
			continue
		}
		slotDir := filepath.Join(root, e.Name())
		var files []string
		err := vfs.WalkDir(slotDir, func(path string, de fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if de.IsDir() {
				if path != slotDir && strings.HasPrefix(de.Name(), ".") {
					return fs.SkipDir
				}
				return nil
			}
			if !de.Type().IsRegular() || strings.HasPrefix(de.Name(), ".") || strings.HasSuffix(de.Name(), ".crossaver-new") {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			files = append(files, manifest.AreaAccount+"/"+filepath.ToSlash(rel))
			return nil
		})
		if err != nil {
			return nil, err
		}
		if len(files) == 0 {
			continue
		}
		gameID := "psp:" + gid
		g := byGame[gameID]
		if g == nil {
			g = &group{game: gameID}
			byGame[gameID] = g
		}
		if g.title == "" {
			g.title = readPSPSFOTitle(filepath.Join(slotDir, "PARAM.SFO"))
		}
		g.paths = append(g.paths, files...)
	}

	keys := make([]string, 0, len(byGame))
	for k := range byGame {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make([]LocalSave, 0, len(keys))
	for _, k := range keys {
		g := byGame[k]
		sort.Strings(g.paths)
		out = append(out, LocalSave{
			Game:    g.game,
			Title:   g.title,
			Profile: ppssppDefaultProfile,
			Save:    pspFiles(root, strings.TrimPrefix(g.game, "psp:"), g.paths),
		})
	}
	return out, nil
}

// SaveFor implements Emulator. Manifest paths carry their relative save folder
// names under account/, so any PSP game on the server can be pulled onto disk
// before it has been played on this device.
func (p *PPSSPP) SaveFor(game, profile string) (syncer.Save, bool, error) {
	id, ok := strings.CutPrefix(game, "psp:")
	if !ok || profile != ppssppDefaultProfile {
		return nil, false, nil
	}
	if _, valid := pspGameID(id); !valid || len(id) != 9 {
		return nil, false, nil
	}
	return pspFiles(p.saveDataDir(), id, nil), true, nil
}

// pspFiles is one PSP game's slot folders under SAVEDATA/. A pull may only
// write files inside a slot folder whose prefix names this game.
func pspFiles(root, id string, paths []string) *savefs.Files {
	return &savefs.Files{
		Root:  root,
		Paths: paths,
		Allow: func(mp string) error {
			rel, ok := strings.CutPrefix(mp, manifest.AreaAccount+"/")
			if !ok {
				return fmt.Errorf("ppsspp: %s is not in the account area", mp)
			}
			slot, rest, ok := strings.Cut(rel, "/")
			if !ok || rest == "" || strings.HasPrefix(slot, ".") {
				return fmt.Errorf("ppsspp: %s is not inside a save slot folder", mp)
			}
			if gid, ok := pspGameID(slot); !ok || gid != id {
				return fmt.Errorf("ppsspp: %s is not a save of psp:%s", mp, id)
			}
			return nil
		},
	}
}

// readPSPSFOTitle extracts the UTF-8 TITLE string from a PSP PARAM.SFO file.
// Returns "" on any error; it is display metadata only.
func readPSPSFOTitle(path string) string {
	b, err := vfs.ReadFile(path)
	if err != nil || len(b) < 20 {
		return ""
	}
	if !bytes.Equal(b[:4], []byte{0x00, 'P', 'S', 'F'}) {
		return ""
	}
	le := binary.LittleEndian
	keyOff := int(le.Uint32(b[8:12]))
	dataOff := int(le.Uint32(b[12:16]))
	count := int(le.Uint32(b[16:20]))
	if count <= 0 || count > 256 || keyOff < 20 || dataOff < keyOff || dataOff > len(b) {
		return ""
	}
	for i := 0; i < count; i++ {
		ent := 20 + i*16
		if ent+16 > len(b) {
			break
		}
		kStart := keyOff + int(le.Uint16(b[ent:ent+2]))
		dFmt := le.Uint16(b[ent+2 : ent+4])
		dLen := int(le.Uint32(b[ent+4 : ent+8]))
		dStart := dataOff + int(le.Uint32(b[ent+12:ent+16]))
		if kStart >= len(b) || dStart+dLen > len(b) {
			continue
		}
		kEnd := bytes.IndexByte(b[kStart:], 0)
		if kEnd < 0 {
			continue
		}
		key := string(b[kStart : kStart+kEnd])
		if key != "TITLE" || (dFmt != 0x0204 && dFmt != 0x0004) {
			continue
		}
		val := b[dStart : dStart+dLen]
		if n := bytes.IndexByte(val, 0); n >= 0 {
			val = val[:n]
		}
		return strings.TrimSpace(string(val))
	}
	return ""
}
