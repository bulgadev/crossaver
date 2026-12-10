// Package agent finds emulator saves on a PC and keeps them in sync.
//
// Each emulator family has a layout that knows where its profiles and saves
// live and how to map them onto crossaver's account/device areas. The
// layouts are written from the emulators' own source; docs/emulators.md has
// the details and the source references.
package agent

import (
	"github.com/bulgadev/crossaver/internal/syncer"
)

// Profile is a user profile inside an emulator.
type Profile struct {
	ID    string // stable id the emulator uses in its paths
	Label string // name the user sees, if the emulator stores one
}

// LocalSave is one game's save for one profile, as found on disk.
type LocalSave struct {
	Game    string // "switch:0100F2C0115B6000"
	Title   string // optional display title when the emulator knows it
	Profile string
	Save    syncer.Save
}

// Emulator is one installed emulator.
type Emulator interface {
	// Name is the layout name, e.g. "eden", "ryujinx", "cemu", "retroarch".
	Name() string
	// Root is the folder the layout reads, for messages.
	Root() string
	// Processes are executable names that mean the emulator is running.
	Processes() []string
	Profiles() ([]Profile, error)
	// Saves lists every game save on disk.
	Saves() ([]LocalSave, error)
	// SaveFor says where a game's save for a profile would live, so a game
	// can be pulled before it was ever played here. ok is false when the
	// emulator can't take a save it did not create itself.
	SaveFor(game, profile string) (save syncer.Save, ok bool, err error)
}
