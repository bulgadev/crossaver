package agent

import (
	"bufio"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/savefs"
	"github.com/bulgadev/crossaver/internal/syncer"
	"github.com/bulgadev/crossaver/internal/vfs"
)

// Cemu is the layout of the Cemu Wii U emulator, which copies the
// console's own tree under its mlc01 folder:
//
//	mlc01/usr/save/<high>/<low>/user/<persistent id>/   account
//	mlc01/usr/save/<high>/<low>/user/common/            device
//	mlc01/usr/save/<high>/<low>/meta/                   written by Cemu; not synced
//
// <high> is 00050000 for games and 00050002 for demos. Accounts are folders
// under mlc01/usr/save/system/act/, each with an account.dat.
type Cemu struct {
	Dir string // folder holding mlc01/
	MLC string // optional override for the mlc01 folder
}

// Name implements Emulator.
func (c *Cemu) Name() string { return "cemu" }

// Root implements Emulator.
func (c *Cemu) Root() string { return c.Dir }

// Processes implements Emulator.
func (c *Cemu) Processes() []string { return []string{"Cemu", "Cemu.exe", "cemu"} }

func (c *Cemu) mlc() string {
	if c.MLC != "" {
		return c.MLC
	}
	sub := filepath.Join(c.Dir, "mlc01")
	if !dirExists(sub) && dirExists(filepath.Join(c.Dir, "usr", "save")) {
		return c.Dir
	}
	return sub
}

var wiiuCategories = []string{"00050000", "00050002"}

// Profiles implements Emulator.
func (c *Cemu) Profiles() ([]Profile, error) {
	act := filepath.Join(c.mlc(), "usr", "save", "system", "act")
	names, err := readDirNames(act)
	if err != nil {
		return nil, err
	}
	var out []Profile
	for _, id := range names {
		if !isHex(id, 8) || !strings.HasPrefix(id, "8") {
			continue
		}
		out = append(out, Profile{ID: strings.ToLower(id), Label: miiName(filepath.Join(act, id, "account.dat"))})
	}
	return out, nil
}

// miiName reads MiiName from account.dat, a key=value text file where the
// name is UTF-16BE in hex. Errors give an empty name; it's only a label.
func miiName(path string) string {
	f, err := vfs.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		v, ok := strings.CutPrefix(sc.Text(), "MiiName=")
		if !ok {
			continue
		}
		b, err := hex.DecodeString(strings.TrimSpace(v))
		if err != nil || len(b)%2 != 0 {
			return ""
		}
		u := make([]uint16, 0, len(b)/2)
		for i := 0; i+1 < len(b); i += 2 {
			ch := uint16(b[i])<<8 | uint16(b[i+1])
			if ch == 0 {
				break
			}
			u = append(u, ch)
		}
		return string(utf16.Decode(u))
	}
	return ""
}

// Saves implements Emulator.
func (c *Cemu) Saves() ([]LocalSave, error) {
	var out []LocalSave
	for _, high := range wiiuCategories {
		base := filepath.Join(c.mlc(), "usr", "save", high)
		lows, err := readDirNames(base)
		if err != nil {
			return nil, err
		}
		for _, low := range lows {
			if !isHex(low, 8) {
				continue
			}
			users, err := readDirNames(filepath.Join(base, low, "user"))
			if err != nil {
				return nil, err
			}
			game := wiiuGame(high, low)
			for _, u := range users {
				if !isHex(u, 8) {
					continue // "common" is the device area
				}
				save, _, err := c.SaveFor(game, u)
				if err != nil {
					return nil, err
				}
				out = append(out, LocalSave{Game: game, Profile: strings.ToLower(u), Save: save})
			}
		}
	}
	return out, nil
}

func wiiuGame(high, low string) string {
	return "wiiu:" + strings.ToUpper(high) + "-" + strings.ToUpper(low)
}

// SaveFor implements Emulator. Cemu's paths are fixed by the title id, so
// any game can be written, played here before or not.
func (c *Cemu) SaveFor(game, profile string) (syncer.Save, bool, error) {
	id, ok := strings.CutPrefix(game, "wiiu:")
	if !ok {
		return savefs.Dir{}, false, nil
	}
	high, low, ok := strings.Cut(id, "-")
	if !ok || !isHex(high, 8) || !isHex(low, 8) {
		return savefs.Dir{}, false, nil
	}
	if !isHex(profile, 8) {
		return savefs.Dir{}, false, fmt.Errorf("cemu: bad persistent id %q", profile)
	}
	dir := filepath.Join(c.mlc(), "usr", "save", strings.ToLower(high), strings.ToLower(low), "user")
	return savefs.Dir{Areas: map[string]string{
		manifest.AreaAccount: filepath.Join(dir, strings.ToLower(profile)),
		manifest.AreaDevice:  filepath.Join(dir, "common"),
	}}, true, nil
}

var errNoEmulator = errors.New("agent: emulator folder not found")

func requireDir(p string) error {
	if _, err := vfs.Stat(p); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %s", errNoEmulator, p)
	} else if err != nil {
		return err
	}
	return nil
}
