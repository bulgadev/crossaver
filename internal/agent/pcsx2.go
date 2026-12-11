package agent

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/ps2mc"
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
// A single-file card (<Card>.ps2, an image of the whole card, which is the
// default) packs every game into one file, so it syncs as one line,
// "ps2:CARD-<CARD>", where <CARD> is the file name without .ps2, uppercased.
// Two devices that both play from Mcd001.ps2 share that line, and playing
// different games on each between syncs is a conflict. Folder cards sync
// per game and avoid that.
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
	titles := map[string]string{}
	var out []LocalSave
	for _, card := range cards {
		if strings.HasPrefix(card.Name(), ".") {
			continue
		}
		if !card.IsDir() {
			if id, ok := ps2CardID(card.Name()); ok && card.Type().IsRegular() {
				title, blank := readCard(filepath.Join(root, card.Name()), card)
				if blank {
					// Never formatted, so it holds no save. Left out, it's
					// a card the server's copy can be pulled onto.
					continue
				}
				out = append(out, LocalSave{
					Game:    "ps2:" + id,
					Title:   title,
					Profile: pcsx2DefaultProfile,
					Save:    ps2CardFile(root, id, []string{manifest.AreaAccount + "/" + card.Name()}),
				})
			}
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
			if titles["ps2:"+serial] == "" {
				if b, err := vfs.ReadFile(filepath.Join(fullSaveDir, "icon.sys")); err == nil {
					titles["ps2:"+serial] = ps2mc.IconTitle(b)
				}
			}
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

	for _, k := range keys {
		paths := byGame[k]
		sort.Strings(paths)
		out = append(out, LocalSave{
			Game:    k,
			Title:   titles[k],
			Profile: pcsx2DefaultProfile,
			Save:    ps2Files(root, strings.TrimPrefix(k, "ps2:"), paths),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Game < out[j].Game })
	return out, nil
}

// readCard reads a single-file card. Its title names the games saved on
// it, as in "Mcd001 · SHADOW OF THE COLOSSUS, Persona 4 and 2 more"; a card
// that is empty or can't be read is "Memory card Mcd001". blank is true for
// a card never formatted (every byte 0xFF, as emulators make new ones),
// which holds no save.
func readCard(path string, card fs.DirEntry) (title string, blank bool) {
	stem := strings.TrimSuffix(card.Name(), filepath.Ext(card.Name()))
	plain := "Memory card " + stem
	if info, err := card.Info(); err != nil || info.Size() > 256<<20 {
		return plain, false
	}
	b, err := vfs.ReadFile(path)
	if err != nil {
		return plain, false
	}
	saves, err := ps2mc.Read(b)
	if err != nil {
		return plain, len(b) > 0 && bytes.Count(b, []byte{0xFF}) == len(b)
	}
	var names []string
	seen := map[string]bool{}
	for _, s := range saves {
		name := s.Title
		if name == "" {
			name, _ = ps2GameSerial(s.Dir)
		}
		if name != "" && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return plain, false
	}
	// Keep it short: the panel shows it in a table, and the server keeps
	// 200 bytes.
	title = stem + " · " + names[0]
	shown := 1
	for _, n := range names[1:] {
		if shown == 3 || len(title)+len(n) > 120 {
			break
		}
		title += ", " + n
		shown++
	}
	if more := len(names) - shown; more > 0 {
		title += fmt.Sprintf(" and %d more", more)
	}
	return title, false
}

// cardPlaceholder is a card on disk never formatted (Saves leaves it out).
type cardPlaceholder struct {
	*savefs.Files
	root, id string
}

func (c cardPlaceholder) Empty() syncer.Save { return ps2CardFile(c.root, c.id, nil) }

// blankCard finds the card file for id in root if it was never formatted.
func blankCard(root, id string) (string, bool) {
	cards, err := vfs.ReadDir(root)
	if err != nil {
		return "", false
	}
	for _, card := range cards {
		if got, ok := ps2CardID(card.Name()); ok && got == id && card.Type().IsRegular() {
			_, blank := readCard(filepath.Join(root, card.Name()), card)
			return card.Name(), blank
		}
	}
	return "", false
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
	if strings.HasPrefix(serial, ps2CardPrefix) {
		root := p.memcardsDir()
		if name, ok := blankCard(root, serial); ok {
			return cardPlaceholder{ps2CardFile(root, serial, []string{manifest.AreaAccount + "/" + name}), root, serial}, true, nil
		}
		return ps2CardFile(root, serial, nil), true, nil
	}
	if norm, valid := ps2GameSerial(serial); !valid || norm != serial {
		return nil, false, nil
	}
	return ps2Files(p.memcardsDir(), serial, nil), true, nil
}

const ps2CardPrefix = "CARD-"

// ps2CardID is the line id of a single-file card: "Mcd001.ps2" becomes
// "CARD-MCD001". Characters a game id can't hold become "-".
func ps2CardID(name string) (string, bool) {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	if !strings.EqualFold(ext, ".ps2") || stem == "" || len(stem) > 64-len(ps2CardPrefix) {
		return "", false
	}
	id := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z':
			return r - 'a' + 'A'
		case r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-':
			return r
		}
		return '-'
	}, stem)
	return ps2CardPrefix + id, true
}

// ps2CardFile is a single-file card in memcards/. A pull may only write a
// card file with the same id, directly in memcards/.
func ps2CardFile(root, id string, paths []string) *savefs.Files {
	return &savefs.Files{
		Root:  root,
		Paths: paths,
		Allow: func(mp string) error {
			name, ok := strings.CutPrefix(mp, manifest.AreaAccount+"/")
			if got, valid := ps2CardID(name); !ok || strings.Contains(name, "/") || !valid || got != id {
				return fmt.Errorf("pcsx2: %s is not the memory card ps2:%s", mp, id)
			}
			return nil
		},
	}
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
