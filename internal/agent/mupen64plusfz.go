package agent

import (
	"errors"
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

// Mupen64PlusFZ is the layout for Mupen64Plus FZ, the N64 emulator for
// Android. Read from its source (mupen64plus-ae: GamePrefs.java,
// AppData.java, CoreService.java).
//
// Each game has a folder <Dir>/GameData/<header name> <country> <MD5>, or
// just <MD5> on storage that can't hold the long name, where <MD5> is the
// ROM's MD5 in uppercase hex. Its in-game saves (.eep, .sra, .fla, .mpk) are
// in SramData/; save states and screenshots are beside it and don't sync.
// Each folder maps to "n64:<MD5>".
//
// <Dir> is the folder picked under Settings, Data, External game data
// location: FZ copies a game's folder in from there when the game starts
// and back when it exits. With "Internal" storage it is the app's files
// folder, which only root can reach.
type Mupen64PlusFZ struct {
	Dir string
}

const n64DefaultProfile = "default"

var md5Re = regexp.MustCompile(`^[0-9A-F]{32}$`)

func (m *Mupen64PlusFZ) Name() string        { return "mupen64plusfz" }
func (m *Mupen64PlusFZ) Root() string        { return m.Dir }
func (m *Mupen64PlusFZ) Processes() []string { return nil }

func (m *Mupen64PlusFZ) Profiles() ([]Profile, error) {
	return []Profile{{ID: n64DefaultProfile, Label: "Saves"}}, nil
}

func (m *Mupen64PlusFZ) gameDataDir() string {
	if strings.EqualFold(filepath.Base(m.Dir), "GameData") {
		return m.Dir
	}
	return filepath.Join(m.Dir, "GameData")
}

// n64Folder splits a game folder name into the ROM's MD5 and its title.
func n64Folder(name string) (md5, title string, ok bool) {
	fields := strings.Fields(name)
	if len(fields) == 0 || !md5Re.MatchString(fields[len(fields)-1]) {
		return "", "", false
	}
	md5 = fields[len(fields)-1]
	if len(fields) >= 3 {
		title = strings.Join(fields[:len(fields)-2], " ")
	}
	return md5, title, true
}

func n64Save(gameDir string) savefs.Dir {
	return savefs.Dir{Areas: map[string]string{
		manifest.AreaAccount: filepath.Join(gameDir, "SramData"),
	}}
}

// Saves lists every game folder, with or without saves yet: FZ makes the
// folder when a game first starts, so a save from another device can be
// pulled in before the first in-game save here.
func (m *Mupen64PlusFZ) Saves() ([]LocalSave, error) {
	root := m.gameDataDir()
	entries, err := vfs.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []LocalSave
	seen := map[string]bool{}
	for _, e := range entries {
		md5, title, ok := n64Folder(e.Name())
		if !e.IsDir() || !ok || seen[md5] {
			continue
		}
		seen[md5] = true
		out = append(out, LocalSave{
			Game:    "n64:" + md5,
			Title:   title,
			Profile: n64DefaultProfile,
			Save:    n64Save(filepath.Join(root, e.Name())),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Game < out[j].Game })
	return out, nil
}

// SaveFor finds the game's folder. FZ names a new one after the ROM's
// header, which crossaver doesn't know, so a game that never started here
// can't take a save yet.
func (m *Mupen64PlusFZ) SaveFor(game, profile string) (syncer.Save, bool, error) {
	md5, ok := strings.CutPrefix(game, "n64:")
	if !ok || profile != n64DefaultProfile || !md5Re.MatchString(md5) {
		return nil, false, nil
	}
	saves, err := m.Saves()
	if err != nil {
		return nil, false, err
	}
	for _, s := range saves {
		if s.Game == game {
			return s.Save, true, nil
		}
	}
	return nil, false, nil
}
