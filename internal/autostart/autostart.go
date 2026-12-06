// Package autostart starts the agent when the user logs in, with each
// OS's own mechanism for per-user programs: an XDG autostart entry on
// Linux, a LaunchAgent on macOS, and the Run key on Windows. The agent
// has to run as the logged-in user, as emulator saves live in their home
// folder, so none of these is a system service. See
// docs/research/desktop.md.
package autostart

import (
	"os"
	"path/filepath"
)

// Name identifies the entry in each OS's list of login items.
const Name = "transaver"

// label is the macOS LaunchAgent label.
const label = "io.github.bulgadev.transaver"

// Entry is a program to start at login.
type Entry struct {
	Exe  string   // absolute path
	Args []string // such as ["tray"]
}

// Self is an Entry for the running executable with args.
func Self(args ...string) (Entry, error) {
	exe, err := os.Executable()
	if err != nil {
		return Entry{}, err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return Entry{Exe: exe, Args: args}, nil
}
