package agent

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/savefs"
	"github.com/bulgadev/crossaver/internal/syncer"
	"github.com/bulgadev/crossaver/internal/vfs"
)

// Ryujinx is the layout of Ryujinx (Ryubing) and its forks.
//
// Ryujinx names a save folder by an id its emulated save index hands out,
// not by the game: bis/user/save/<id>/0 is the committed copy and /1 the
// working copy (src/Ryujinx/Common/ApplicationHelper.cs). To find a game's
// folder we read the index, bis/system/save/8000000000000000/0/imkvdb.arc.
//
// This layout only reads the index. A game Ryujinx has never run has no
// entry, and adding one means writing the index the way LibHac does; until
// that is done and tested, such a game is reported and skipped (SaveFor
// returns ok=false). Run the game once in Ryujinx and it syncs.
type Ryujinx struct {
	Flavor string // "ryujinx" (default) or "kenjinx"
	Dir    string // base folder holding bis/ and system/
}

// Name implements Emulator.
func (r *Ryujinx) Name() string {
	if r.Flavor != "" {
		return r.Flavor
	}
	return "ryujinx"
}

// Root implements Emulator.
func (r *Ryujinx) Root() string { return r.Dir }

// Processes implements Emulator.
func (r *Ryujinx) Processes() []string {
	return []string{"Ryujinx", "Ryujinx.exe", "ryujinx", "Ryujinx.Ava", "Ryujinx.Ava.exe"}
}

// Profiles implements Emulator. system/Profiles.json is written with a
// snake_case naming policy (src/Ryujinx.Common/Utilities/JsonHelper.cs).
func (r *Ryujinx) Profiles() ([]Profile, error) {
	b, err := vfs.ReadFile(filepath.Join(r.Dir, "system", "Profiles.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var doc struct {
		Profiles []struct {
			UserID string `json:"user_id"`
			Name   string `json:"name"`
		} `json:"profiles"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("ryujinx: Profiles.json: %w", err)
	}
	var out []Profile
	for _, p := range doc.Profiles {
		if isHex(p.UserID, 32) {
			out = append(out, Profile{ID: strings.ToLower(p.UserID), Label: p.Name})
		}
	}
	return out, nil
}

// indexEntry is one user-space save in the index.
type indexEntry struct {
	program uint64
	user    string // "" for a device save
	saveID  uint64
}

// The index is a LibHac KeyValueArchive: "IMKV", a reserved u32 and the
// entry count, then entries of "IMEN", key size, value size, key, value.
// Keys are SaveDataAttribute (program id at 0x00, user id high at 0x08
// and low at 0x10, type at 0x20); values are SaveDataIndexerValue (save
// data id at 0x00, space id at 0x18, state at 0x19). Offsets and the
// type, space and state values follow argosy-sigil's reader
// (src/save_profiles.c), which documents them against LibHac.
const (
	kvdbMagic      = 0x564B4D49 // "IMKV"
	kvdbEntryMagic = 0x4E454D49 // "IMEN"
	saveTypeAcct   = 1
	saveTypeDevice = 3
	spaceUser      = 1
	stateDeleted   = 3
)

func parseSaveIndex(b []byte) ([]indexEntry, error) {
	le := binary.LittleEndian
	if len(b) < 12 || le.Uint32(b) != kvdbMagic {
		return nil, errors.New("ryujinx: imkvdb.arc: bad header")
	}
	count := le.Uint32(b[8:])
	at := 12
	var out []indexEntry
	for i := uint32(0); i < count; i++ {
		if at+12 > len(b) || le.Uint32(b[at:]) != kvdbEntryMagic {
			return nil, fmt.Errorf("ryujinx: imkvdb.arc: bad entry %d", i)
		}
		klen, vlen := int(le.Uint32(b[at+4:])), int(le.Uint32(b[at+8:]))
		if klen < 0x40 || vlen < 0x1A || at+12+klen+vlen > len(b) {
			return nil, fmt.Errorf("ryujinx: imkvdb.arc: entry %d out of bounds", i)
		}
		key, val := b[at+12:at+12+klen], b[at+12+klen:at+12+klen+vlen]
		at += 12 + klen + vlen

		typ := key[0x20]
		if (typ != saveTypeAcct && typ != saveTypeDevice) || val[0x18] != spaceUser || val[0x19] == stateDeleted {
			continue
		}
		e := indexEntry{program: le.Uint64(key), saveID: le.Uint64(val)}
		if typ == saveTypeAcct {
			e.user = fmt.Sprintf("%016x%016x", le.Uint64(key[0x08:]), le.Uint64(key[0x10:]))
		}
		out = append(out, e)
	}
	return out, nil
}

func (r *Ryujinx) index() ([]indexEntry, error) {
	b, err := vfs.ReadFile(filepath.Join(r.Dir, "bis", "system", "save", "8000000000000000", "0", "imkvdb.arc"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parseSaveIndex(b)
}

func (r *Ryujinx) folder(id uint64) string {
	return filepath.Join(r.Dir, "bis", "user", "save", fmt.Sprintf("%016x", id), "0")
}

// Saves implements Emulator.
func (r *Ryujinx) Saves() ([]LocalSave, error) {
	idx, err := r.index()
	if err != nil {
		return nil, err
	}
	var out []LocalSave
	for _, e := range idx {
		if e.user == "" {
			continue // device saves ride along with the account saves
		}
		game := fmt.Sprintf("switch:%016X", e.program)
		save, _ := r.saveFrom(idx, e.program, e.user)
		out = append(out, LocalSave{Game: game, Profile: e.user, Save: save})
	}
	return out, nil
}

// SaveFor implements Emulator.
func (r *Ryujinx) SaveFor(game, profile string) (syncer.Save, bool, error) {
	tid, ok := strings.CutPrefix(game, "switch:")
	if !ok || !isHex(tid, 16) {
		return savefs.Dir{}, false, nil
	}
	var program uint64
	fmt.Sscanf(tid, "%x", &program)
	idx, err := r.index()
	if err != nil {
		return savefs.Dir{}, false, err
	}
	save, ok := r.saveFrom(idx, program, strings.ToLower(profile))
	return save, ok, nil
}

func (r *Ryujinx) saveFrom(idx []indexEntry, program uint64, user string) (savefs.Dir, bool) {
	areas := map[string]string{}
	for _, e := range idx {
		if e.program != program {
			continue
		}
		switch e.user {
		case user:
			areas[manifest.AreaAccount] = r.folder(e.saveID)
		case "":
			areas[manifest.AreaDevice] = r.folder(e.saveID)
		}
	}
	_, ok := areas[manifest.AreaAccount]
	return savefs.Dir{Areas: areas}, ok
}
