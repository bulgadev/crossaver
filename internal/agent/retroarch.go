package agent

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/retroarch"
	"github.com/bulgadev/crossaver/internal/savefs"
	"github.com/bulgadev/crossaver/internal/syncer"
	"github.com/bulgadev/crossaver/internal/vfs"
)

// RetroArch is the optional PC-agent layout for RetroArch.
//
// RetroArch's built-in WebDAV Cloud Sync (/webdav/retroarch/) is the default
// solution because it works on phones, handhelds, consoles, and desktops with
// no extra binary. This layout is an opt-in alternative for PC users who want
// the crossaver agent to sync their RetroArch saves with full 3-way conflict
// detection instead of WebDAV.
//
// It reads savefile_directory from retroarch.cfg when present (falling back
// to <Dir>/saves, or Dir itself if Dir directly holds save files), and groups
// companion files sharing a relative stem (e.g. Game.srm + Game.rtc) into one
// crossaver game line matching the WebDAV endpoint's game IDs and manifest
// paths.
type RetroArch struct {
	Dir      string // RetroArch config/user directory (or saves directory directly)
	SavesDir string // optional explicit override for saves directory
}

const retroarchDefaultProfile = "default"

// Name implements Emulator.
func (r *RetroArch) Name() string { return "retroarch" }

// Root implements Emulator.
func (r *RetroArch) Root() string { return r.Dir }

// Processes implements Emulator.
func (r *RetroArch) Processes() []string {
	return []string{"retroarch", "retroarch.exe", "RetroArch"}
}

// Profiles implements Emulator. RetroArch has no per-user profile switcher,
// so one default profile represents this installation.
func (r *RetroArch) Profiles() ([]Profile, error) {
	return []Profile{{ID: retroarchDefaultProfile, Label: "Saves"}}, nil
}

// savesDir resolves RetroArch's savefile directory.
func (r *RetroArch) savesDir() string {
	if r.SavesDir != "" {
		return r.SavesDir
	}
	if cfgDir, ok := readRetroArchSaveDir(r.Dir); ok {
		return cfgDir
	}
	sub := filepath.Join(r.Dir, "saves")
	if dirExists(sub) {
		return sub
	}
	// If retroarch.cfg exists (even without saves/ created yet), saves/ is
	// where RetroArch puts them once a game is saved or pulled.
	if _, err := vfs.Stat(filepath.Join(r.Dir, "retroarch.cfg")); err == nil {
		return sub
	}
	// Otherwise, if the user pointed Dir directly at a saves folder, use it.
	return r.Dir
}

// readRetroArchSaveDir parses savefile_directory from <dir>/retroarch.cfg.
func readRetroArchSaveDir(dir string) (string, bool) {
	f, err := vfs.Open(filepath.Join(dir, "retroarch.cfg"))
	if err != nil {
		return "", false
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(k) != "savefile_directory" {
			continue
		}
		v = strings.TrimSpace(v)
		v = strings.Trim(v, `"`)
		if v == "" || strings.EqualFold(v, "default") {
			return filepath.Join(dir, "saves"), true
		}
		return expandRetroArchPath(dir, v), true
	}
	return "", false
}

// expandRetroArchPath resolves RetroArch's ":" (relative to config/app dir)
// and "~" (home directory) prefixes.
func expandRetroArchPath(baseDir, raw string) string {
	raw = filepath.FromSlash(raw)
	switch {
	case raw == ":":
		return baseDir
	case strings.HasPrefix(raw, ":"+string(filepath.Separator)) || strings.HasPrefix(raw, ":/"):
		return filepath.Join(baseDir, raw[2:])
	case raw == "~":
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
	case strings.HasPrefix(raw, "~"+string(filepath.Separator)) || strings.HasPrefix(raw, "~/"):
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, raw[2:])
		}
	}
	if !filepath.IsAbs(raw) {
		return filepath.Join(baseDir, raw)
	}
	return raw
}

// Saves implements Emulator. It walks savesDir and groups save files sharing a
// stem into one LocalSave per game.
func (r *RetroArch) Saves() ([]LocalSave, error) {
	root := r.savesDir()
	if err := savefs.RecoverFiles(root); err != nil {
		return nil, err
	}
	type group struct {
		game  string
		title string
		paths []string
	}
	byGame := map[string]*group{}
	err := vfs.WalkDir(root, func(p string, de fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && p == root {
			return fs.SkipAll
		}
		if err != nil {
			return err
		}
		if de.IsDir() {
			if p != root && strings.HasPrefix(de.Name(), ".") {
				return fs.SkipDir
			}
			return nil
		}
		if !de.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		info, ok := retroarch.ParseSavePath(filepath.ToSlash(rel))
		if !ok {
			return nil
		}
		g := byGame[info.GameID]
		if g == nil {
			g = &group{game: info.GameID, title: info.Title}
			byGame[info.GameID] = g
		}
		g.paths = append(g.paths, info.ManifestPath)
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
		g := byGame[k]
		sort.Strings(g.paths)
		out = append(out, LocalSave{
			Game:    g.game,
			Title:   g.title,
			Profile: retroarchDefaultProfile,
			Save:    retroarchFiles(root, g.game, g.paths),
		})
	}
	return out, nil
}

// SaveFor implements Emulator. RetroArch manifests carry their full relative
// path under account/, so any RetroArch game on the server can be pulled onto
// disk even before it has been played on this PC.
func (r *RetroArch) SaveFor(game, profile string) (syncer.Save, bool, error) {
	if !strings.HasPrefix(game, retroarch.Platform+":") || profile != retroarchDefaultProfile {
		return nil, false, nil
	}
	return retroarchFiles(r.savesDir(), game, nil), true, nil
}

// retroarchFiles is one game's files in the shared saves folder. A pull may
// only write paths that map back to the same game, so a manifest can't
// overwrite another game's save that sits next to it.
func retroarchFiles(root, game string, paths []string) *savefs.Files {
	return &savefs.Files{Root: root, Paths: paths, Allow: func(mp string) error {
		rel, _ := strings.CutPrefix(mp, manifest.AreaAccount+"/")
		if info, ok := retroarch.ParseSavePath(rel); !ok || info.ManifestPath != mp || info.GameID != game {
			return fmt.Errorf("retroarch: %s is not a save of %s", mp, game)
		}
		return nil
	}}
}
