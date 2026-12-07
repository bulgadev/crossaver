// Package tray is the agent's tray (or menu-bar) icon: what it's doing in
// one line, Sync now, Pause, Open the panel, Start at login and Quit.
// Everything else happens in the panel. See docs/pc-agent.md.
package tray

import (
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/bulgadev/crossaver/internal/agent"
	"github.com/bulgadev/crossaver/internal/protocol"
)

// summary is the status line and whether clicking it should open the
// panel, which it does when there's something to do there.
type summary struct {
	Text      string
	OpenPanel bool
}

// summarize says what the last pass found, most urgent first. It uses
// the panel's words (docs/design.md): a game "needs a choice".
func summarize(st agent.Status, now time.Time) summary {
	if st.Paused {
		return summary{Text: "Paused"}
	}
	if errors.Is(st.Err, agent.ErrNoEmulators) {
		return summary{Text: "No emulators found"}
	}
	if st.Err != nil {
		var netErr net.Error
		if errors.As(st.Err, &netErr) {
			return summary{Text: "Can't reach the server"}
		}
		return summary{Text: "Couldn't sync; trying again soon"}
	}
	choices := map[string]bool{}
	failed := 0
	for _, r := range st.Results {
		switch {
		case r.Err != nil:
			failed++
		case r.Outcome.Action == protocol.ActionConflict || r.Outcome.Action == protocol.ActionWait:
			choices[r.Game] = true
		}
	}
	switch {
	case len(choices) == 1:
		return summary{Text: "1 game needs a choice", OpenPanel: true}
	case len(choices) > 1:
		return summary{Text: fmt.Sprintf("%d games need a choice", len(choices)), OpenPanel: true}
	case failed == 1:
		return summary{Text: "1 save couldn't sync", OpenPanel: true}
	case failed > 1:
		return summary{Text: fmt.Sprintf("%d saves couldn't sync", failed), OpenPanel: true}
	}
	if len(st.Running) > 0 {
		return summary{Text: emulatorNames(st.Running) + " open; syncs when closed"}
	}
	return summary{Text: "Up to date · " + synced(st.At, now)}
}

var displayNames = map[string]string{
	"eden": "Eden", "citron": "Citron", "sudachi": "Sudachi", "yuzu": "yuzu",
	"ryujinx": "Ryujinx", "cemu": "Cemu",
}

func emulatorNames(names []string) string {
	out := make([]string, len(names))
	for i, n := range names {
		if d, ok := displayNames[n]; ok {
			out[i] = d
		} else {
			out[i] = n
		}
	}
	return strings.Join(out, " and ")
}

// synced says when the last pass was, in the panel's relative style.
func synced(at, now time.Time) string {
	d := now.Sub(at)
	switch {
	case d < time.Minute:
		return "synced just now"
	case d < 2*time.Minute:
		return "synced 1 minute ago"
	case d < time.Hour:
		return fmt.Sprintf("synced %d minutes ago", int(d.Minutes()))
	default:
		return "synced " + at.Format("15:04")
	}
}

// notice is a desktop notification to show after a pass, for the two
// things worth interrupting someone for: a game that newly needs a
// choice, and the server being unreachable for a while.
type notice struct{ Title, Body string }

// watcher remembers what was already announced, so each problem is
// notified once.
type watcher struct {
	announced map[string]bool // games already announced as needing a choice
	failures  int             // passes in a row that couldn't reach the server
	offline   bool            // "can't reach" was announced
}

// offlineAfter is how many failed passes in a row it takes before the
// server being down is worth a notification; a blip isn't.
const offlineAfter = 3

func (w *watcher) after(st agent.Status) []notice {
	if w.announced == nil {
		w.announced = map[string]bool{}
	}
	if st.Paused {
		return nil
	}
	var out []notice
	if st.Err != nil && !errors.Is(st.Err, agent.ErrNoEmulators) {
		w.failures++
		if w.failures >= offlineAfter && !w.offline {
			w.offline = true
			out = append(out, notice{"crossaver can't reach the server", "Saves will sync once it's back."})
		}
		return out
	}
	if st.Err != nil {
		return out
	}
	w.failures, w.offline = 0, false
	now := map[string]bool{}
	for _, r := range st.Results {
		if r.Err == nil && (r.Outcome.Action == protocol.ActionConflict || r.Outcome.Action == protocol.ActionWait) {
			now[r.Game] = true
			if !w.announced[r.Game] {
				out = append(out, notice{"A game needs a choice", "Two saves changed from the same version. Choose which to keep in the panel."})
			}
		}
	}
	w.announced = now
	// One notification is enough however many games it is.
	if len(out) > 1 {
		out = []notice{{"Games need a choice", fmt.Sprintf("%d games have two saves that changed from the same version. Choose which to keep in the panel.", len(out))}}
	}
	return out
}
