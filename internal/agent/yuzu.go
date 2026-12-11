package agent

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/savefs"
	"github.com/bulgadev/crossaver/internal/syncer"
	"github.com/bulgadev/crossaver/internal/vfs"
)

// Yuzu is the layout of Eden, Citron, Sudachi and yuzu, which share it.
//
// Saves live under <nand>/user/save in one of two layouts, from Eden's
// src/core/file_sys/savedata_factory.cpp:
//
//	legacy:  0000000000000000/<UID>/<TitleID>/       account
//	         0000000000000000/<32 zeros>/<TitleID>/   device
//	newer:   account/<UID raw>/<TitleID & ~0xFF>/0
//	         device/<TitleID & ~0xFF>/0
//
// The emulator uses the newer path when it exists. The two spell the same
// user differently: the legacy name prints the 128-bit id as a number (high
// half first, uppercase), the newer one prints its bytes in memory order
// (lowercase), which on little-endian machines is the legacy name with its
// bytes reversed. Profile ids in crossaver use the legacy spelling.
type Yuzu struct {
	Flavor string // "eden", "citron", "sudachi" or "yuzu"
	Dir    string // the user folder, holding nand/
	Nand   string // optional override for the nand folder
}

// Name implements Emulator.
func (y *Yuzu) Name() string { return y.Flavor }

// Root implements Emulator.
func (y *Yuzu) Root() string { return y.Dir }

// Processes implements Emulator.
func (y *Yuzu) Processes() []string {
	return []string{y.Flavor, y.Flavor + ".exe", y.Flavor + "-cmd", y.Flavor + "-cli", y.Flavor + ".AppImage"}
}

func (y *Yuzu) nand() string {
	if y.Nand != "" {
		return y.Nand
	}
	sub := filepath.Join(y.Dir, "nand")
	if !dirExists(sub) && (dirExists(filepath.Join(y.Dir, "user", "save")) || dirExists(filepath.Join(y.Dir, "system", "save"))) {
		return y.Dir
	}
	return sub
}

func (y *Yuzu) saveRoot() string { return filepath.Join(y.nand(), "user", "save") }

const zeroUID = "00000000000000000000000000000000"

// profiles.dat, from profile_manager.cpp: 0x10 bytes of padding, then 8
// users of 0xC8 bytes: uuid (16), uuid2 (16), timestamp (8), username
// (32, NUL padded), extra data (0x80). An all-zero uuid is an empty slot.
const (
	profilesHeader = 0x10
	profileSize    = 0xC8
	maxProfiles    = 8
)

// Profiles implements Emulator.
func (y *Yuzu) Profiles() ([]Profile, error) {
	p := filepath.Join(y.nand(), "system", "save", "8000000000000010", "su", "avators", "profiles.dat")
	b, err := vfs.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parseYuzuProfiles(b)
}

func parseYuzuProfiles(b []byte) ([]Profile, error) {
	if len(b) < profilesHeader+maxProfiles*profileSize {
		return nil, fmt.Errorf("profiles.dat: %d bytes, too short", len(b))
	}
	var out []Profile
	for i := 0; i < maxProfiles; i++ {
		u := b[profilesHeader+i*profileSize:]
		raw := u[:16]
		if bytes.Equal(raw, make([]byte, 16)) {
			continue
		}
		name := u[40:72]
		if n := bytes.IndexByte(name, 0); n >= 0 {
			name = name[:n]
		}
		out = append(out, Profile{ID: legacyUID(raw), Label: string(name)})
	}
	return out, nil
}

// legacyUID turns a UUID's raw bytes into the legacy folder name.
func legacyUID(raw []byte) string {
	r := make([]byte, len(raw))
	for i := range raw {
		r[i] = raw[len(raw)-1-i]
	}
	return strings.ToUpper(hex.EncodeToString(r))
}

// rawUID turns a legacy folder name into the newer layout's folder name.
func rawUID(legacy string) (string, error) {
	b, err := hex.DecodeString(legacy)
	if err != nil || len(b) != 16 {
		return "", fmt.Errorf("bad user id %q", legacy)
	}
	for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
		b[i], b[j] = b[j], b[i]
	}
	return hex.EncodeToString(b), nil
}

func isHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// Saves implements Emulator.
func (y *Yuzu) Saves() ([]LocalSave, error) {
	type key struct{ game, profile string }
	found := map[key]bool{}
	deviceOnly := map[string]bool{}

	// Legacy layout.
	legacy := filepath.Join(y.saveRoot(), "0000000000000000")
	users, err := readDirNames(legacy)
	if err != nil {
		return nil, err
	}
	for _, uid := range users {
		if !isHex(uid, 32) {
			continue
		}
		titles, err := readDirNames(filepath.Join(legacy, uid))
		if err != nil {
			return nil, err
		}
		for _, tid := range titles {
			if !isHex(tid, 16) {
				continue
			}
			if uid == zeroUID {
				deviceOnly[strings.ToUpper(tid)] = true
			} else {
				found[key{"switch:" + strings.ToUpper(tid), strings.ToUpper(uid)}] = true
			}
		}
	}

	// Newer layout.
	accountRoot := filepath.Join(y.saveRoot(), "account")
	raws, err := readDirNames(accountRoot)
	if err != nil {
		return nil, err
	}
	for _, raw := range raws {
		if !isHex(raw, 32) {
			continue
		}
		b, _ := hex.DecodeString(raw)
		uid := legacyUID(b)
		titles, err := readDirNames(filepath.Join(accountRoot, raw))
		if err != nil {
			return nil, err
		}
		for _, tid := range titles {
			if isHex(tid, 16) {
				found[key{"switch:" + strings.ToUpper(tid), uid}] = true
			}
		}
	}
	devTitles, err := readDirNames(filepath.Join(y.saveRoot(), "device"))
	if err != nil {
		return nil, err
	}
	for _, tid := range devTitles {
		if isHex(tid, 16) {
			deviceOnly[strings.ToUpper(tid)] = true
		}
	}

	// A game with only a device save belongs to every profile on the
	// device, so each profile's line gets it.
	if len(deviceOnly) > 0 {
		profiles, err := y.Profiles()
		if err != nil {
			return nil, err
		}
		for tid := range deviceOnly {
			for _, p := range profiles {
				found[key{"switch:" + tid, p.ID}] = true
			}
		}
	}

	var out []LocalSave
	for k := range found {
		dir, _, err := y.SaveFor(k.game, k.profile)
		if err != nil {
			return nil, err
		}
		out = append(out, LocalSave{Game: k.game, Profile: k.profile, Save: dir})
	}
	return out, nil
}

// SaveFor implements Emulator. Both areas are resolved the way the emulator
// resolves them: the newer folder if it exists, otherwise the legacy one,
// which is also where a save the emulator has never seen is created.
func (y *Yuzu) SaveFor(game, profile string) (syncer.Save, bool, error) {
	tid, ok := strings.CutPrefix(game, "switch:")
	if !ok || !isHex(tid, 16) {
		return savefs.Dir{}, false, nil
	}
	if !isHex(profile, 32) {
		return savefs.Dir{}, false, fmt.Errorf("yuzu: bad profile id %q", profile)
	}
	tidNum, _ := strconv.ParseUint(tid, 16, 64)
	future := fmt.Sprintf("%016X", tidNum&^0xFF)
	raw, err := rawUID(profile)
	if err != nil {
		return savefs.Dir{}, false, err
	}
	root := y.saveRoot()

	account := filepath.Join(root, "0000000000000000", strings.ToUpper(profile), tid)
	if p := filepath.Join(root, "account", raw, future, "0"); dirExists(p) {
		account = p
	}
	device := filepath.Join(root, "0000000000000000", zeroUID, tid)
	if p := filepath.Join(root, "device", future, "0"); dirExists(p) {
		device = p
	}
	return savefs.Dir{Areas: map[string]string{
		manifest.AreaAccount: account,
		manifest.AreaDevice:  device,
	}}, true, nil
}

func readDirNames(dir string) ([]string, error) {
	entries, err := vfs.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

func dirExists(p string) bool {
	st, err := vfs.Stat(p)
	return err == nil && st.IsDir()
}
