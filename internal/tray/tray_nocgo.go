//go:build darwin && !cgo

package tray

import (
	"errors"
	"log/slog"
	"time"

	"github.com/bulgadev/crossaver/internal/agent"
	"github.com/bulgadev/crossaver/internal/autostart"
)

// Options is what the tray needs.
type Options struct {
	Agent      *agent.Agent
	Link       func() error
	OwnServer  func()
	Linked     <-chan *agent.Agent
	Interval   time.Duration
	PanelURL   func() string
	Log        *slog.Logger
	OpenURL    func(string) error
	StartEntry func() (autostart.Entry, error)
}

// Available reports whether this build has a tray. On macOS the menu-bar
// icon needs cgo, so a cross-compiled build has none.
const Available = false

// Run fails: this build has no tray.
func Run(Options) error {
	return errors.New("this build has no menu-bar icon (it was built without cgo); use crossaver run")
}
