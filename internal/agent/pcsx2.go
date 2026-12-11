package agent

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/savefs"
	"github.com/bulgadev/crossaver/internal/syncer"
	"github.com/bulgadev/crossaver/internal/vfs"
)

// PCSX2 is the layout for PlayStation 2 emulators supporting Folder Memory
// Cards: NetherSX2, AetherSX2 and PCSX2.
//
// Inside <Dir>/memcards/<Card>.ps2/ (a directory-type memory card), each
// game's save lives in a subdirectory whose name contains the PS2 serial, e.g.
// BASLUS-20312FFX, BESLES-50330, BISLPS-25052. Directories sharing the same
// serial (e.g. SLUS-20312) are grouped onto one line "ps2:SLUS-20312" with
// manifest paths "account/<Card>.ps2/<SaveDir>/<file>".
//
// Single-file .ps2 memory card images are skipped because they pack many games
// into one binary blob; users should switch their card to "Folder" in the
// emulator's Memory Card settings.
type PCSX2 struct {
	Flavor string // "pcsx2", "nethersx2" or "aethersx2"
	Dir    string // emulator user folder holding memcards/ (or memcards/ directly)
}

const pcsx2DefaultProfile = "default"

// ps2SerialRe matches standard PS2 product serials inside folder names, such
// as BASLUS-20312..., BESLES-50330..., BISLPS-25052..., BASCUS-97328...
var ps2SerialRe = regexp.MustCompile(`(?i)([A-Z]{4}-[0-9]{5})`)

// Name implements Emulator.
func (p *PCSX2) Name() string {
	if p.Flavor != "" {
		return p.Flavor
	}
	return "pcsx2"
}

// Root implements Emulator.
func (p *PCSX2) Root() string { return p.Dir }

// Processes implements Emulator.
func (p *PCSX2) Processes() []string {
	return []string{"pcsx2", "pcsx2-qt", "pcsx2-qt.exe", "pcsx2.AppImage"}
}

// Profiles implements Emulator.
func (p *PCSX2) Profiles() ([]Profile, error) {
	return []Profile{{ID: pcsx2DefaultProfile, Label: "Saves"}}, nil
}

func (p *PCSX2) memcardsDir() string {
	sub := filepath.Join(p.Dir, "memcards")
	if dirExists(sub) {
		return sub
	}
	if strings.EqualFold(filepath.Base(p.Dir), "memcards") {
		return p.Dir
	}
	return sub
}

func ps2GameSerial(dirName string) (string, bool) {
	m := ps2SerialRe.FindStringSubmatch(dirName)
	if len(m) < 2 {
		return "", false
	}
	return strings.ToUpper(m[1]), true
}

// Saves implements Emulator.
func (p *PCSX2) Saves() ([]LocalSave, error) {
	root := p.memcardsDir()
	if err := savefs.RecoverFiles(root); err != nil {
		return nil, err
	}
	cards, err := vfs.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	byGame := map[string][]string{}
	for _, card := range cards {
		if !card.IsDir() || strings.HasPrefix(card.Name(), ".") {
			continue
		}
		cardDir := filepath.Join(root, card.Name())
		saveDirs, err := vfs.ReadDir(cardDir)
		if err != nil {
			return nil, err
		}
		for _, sd := range saveDirs {
			if !sd.IsDir() || strings.HasPrefix(sd.Name(), ".") {
				continue
			}
			serial, ok := ps2GameSerial(sd.Name())
			if !ok {
				continue
			}
			fullSaveDir := filepath.Join(cardDir, sd.Name())
			err := vfs.WalkDir(fullSaveDir, func(path string, de fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if de.IsDir() {
					if path != fullSaveDir && strings.HasPrefix(de.Name(), ".") {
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
				game := "ps2:" + serial
				byGame[game] = append(byGame[game], manifest.AreaAccount+"/"+filepath.ToSlash(rel))
				return nil
			})
			if err != nil {
				return nil, err
			}
		}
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
			Profile: pcsx2DefaultProfile,
			Save:    ps2Files(root, strings.TrimPrefix(k, "ps2:"), paths),
		})
	}
	return out, nil
}

// SaveFor implements Emulator.
func (p *PCSX2) SaveFor(game, profile string) (syncer.Save, bool, error) {
	if profile != pcsx2DefaultProfile {
		return nil, false, nil
	}
	serial, ok := strings.CutPrefix(game, "ps2:")
	if !ok {
		return nil, false, nil
	}
	if norm, valid := ps2GameSerial(serial); !valid || norm != serial {
		return nil, false, nil
	}
	return ps2Files(p.memcardsDir(), serial, nil), true, nil
}

// ps2Files is one PS2 game's folders inside memcards/. A pull may only write
// files under <card>/<saveDir>/... where saveDir names this game's serial.
func ps2Files(root, serial string, paths []string) *savefs.Files {
	return &savefs.Files{
		Root:  root,
		Paths: paths,
		Allow: func(mp string) error {
			rel, ok := strings.CutPrefix(mp, manifest.AreaAccount+"/")
			if !ok {
				return fmt.Errorf("pcsx2: %s is not in the account area", mp)
			}
			parts := strings.Split(rel, "/")
			if len(parts) < 3 || strings.HasPrefix(parts[0], ".") || strings.HasPrefix(parts[1], ".") {
				return fmt.Errorf("pcsx2: %s is not inside a memory card save folder", mp)
			}
			if got, ok := ps2GameSerial(parts[1]); !ok || got != serial {
				return fmt.Errorf("pcsx2: %s is not a save of ps2:%s", mp, serial)
			}
			return nil
		},
	}
}
