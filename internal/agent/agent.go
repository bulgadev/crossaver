package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/bulgadev/transaver/internal/client"
	"github.com/bulgadev/transaver/internal/protocol"
	"github.com/bulgadev/transaver/internal/savefs"
	"github.com/bulgadev/transaver/internal/syncer"
)

// Agent syncs every save of every configured emulator.
//
// It never touches an emulator's saves while the emulator runs: a pull could
// be overwritten by the running game, and a push could catch a save half
// written. Instead it syncs when an emulator is closed, which in practice
// is right after a play session ends and before the next one starts.
type Agent struct {
	Emulators []Emulator
	Engine    *syncer.Engine
	Log       *slog.Logger

	cache *savefs.HashCache
	// processes lists running executables; tests replace it.
	processes func() (map[string]bool, error)
}

// Result is one save's outcome in a pass.
type Result struct {
	Emulator string
	Game     string
	Profile  string
	Outcome  syncer.Outcome
	Err      error
}

// profileID prefixes the emulator's own id with its name, so two emulators
// on one machine never share a sync position on the server.
func profileID(e Emulator, local string) string { return e.Name() + ":" + local }

// platformOf says which games a layout can hold.
func platformOf(e Emulator) string {
	if e.Name() == "cemu" {
		return "wiiu:"
	}
	return "switch:"
}

// Pass syncs every closed emulator once. Running emulators are skipped and
// named in the skipped list.
func (a *Agent) Pass(ctx context.Context) (results []Result, skipped []string, err error) {
	if a.cache == nil {
		a.cache = savefs.NewHashCache()
	}
	list := a.processes
	if list == nil {
		list = runningProcesses
	}
	procs, err := list()
	if err != nil {
		return nil, nil, fmt.Errorf("agent: list processes: %w", err)
	}
	var errs []error
	for _, e := range a.Emulators {
		if isRunning(procs, e) {
			skipped = append(skipped, e.Name())
			continue
		}
		r, err := a.syncEmulator(ctx, e)
		results = append(results, r...)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", e.Name(), err))
		}
	}
	return results, skipped, errors.Join(errs...)
}

func (a *Agent) syncEmulator(ctx context.Context, e Emulator) ([]Result, error) {
	profiles, err := e.Profiles()
	if err != nil {
		return nil, err
	}
	saves, err := e.Saves()
	if err != nil {
		return nil, err
	}

	// Report profiles with readable labels; also profiles that only appear
	// as save folders (no profile file entry).
	labels := map[string]string{}
	for _, p := range profiles {
		labels[p.ID] = p.Label
	}
	for _, s := range saves {
		if _, ok := labels[s.Profile]; !ok {
			labels[s.Profile] = ""
		}
	}
	var report []protocol.Profile
	for id, label := range labels {
		l := strings.ToUpper(e.Name()[:1]) + e.Name()[1:]
		if label != "" {
			l += " · " + label
		}
		report = append(report, protocol.Profile{ID: profileID(e, id), Label: l})
	}
	sort.Slice(report, func(i, j int) bool { return report[i].ID < report[j].ID })
	if len(report) == 0 {
		return nil, nil
	}
	state, err := a.Engine.Client.Profiles(ctx, report)
	if err != nil {
		return nil, err
	}
	bound := map[string]bool{}
	for _, p := range state.Profiles {
		bound[p.ID] = p.Bound
	}

	var results []Result
	seen := map[string]bool{}
	sync := func(game, local string, save savefs.Dir) {
		save.Cache = a.cache
		out, err := a.Engine.Sync(ctx, syncer.Target{Game: game, Profile: profileID(e, local), Save: save})
		results = append(results, Result{Emulator: e.Name(), Game: game, Profile: local, Outcome: out, Err: err})
		seen[game+"\x00"+local] = true
	}

	for _, s := range saves {
		if bound[profileID(e, s.Profile)] {
			sync(s.Game, s.Profile, s.Save)
		}
	}

	// Games the player has on the server but this emulator has never seen.
	for local := range labels {
		if !bound[profileID(e, local)] {
			continue
		}
		lines, err := a.Engine.Client.Lines(ctx, profileID(e, local))
		if err != nil {
			return results, err
		}
		for _, l := range lines.Lines {
			if !strings.HasPrefix(l.Game, platformOf(e)) || seen[l.Game+"\x00"+local] {
				continue
			}
			save, ok, err := e.SaveFor(l.Game, local)
			if err != nil {
				return results, err
			}
			if !ok {
				results = append(results, Result{Emulator: e.Name(), Game: l.Game, Profile: local,
					Err: errors.New("not on disk yet; start the game once in the emulator, then sync again")})
				continue
			}
			sync(l.Game, local, save)
		}
	}
	return results, nil
}

// Run syncs every interval until ctx ends, logging what changed.
func (a *Agent) Run(ctx context.Context, interval time.Duration) error {
	running := map[string]bool{}
	for {
		results, skipped, err := a.Pass(ctx)
		if err != nil {
			a.Log.Warn("sync pass failed", "error", err)
		}
		now := map[string]bool{}
		for _, s := range skipped {
			now[s] = true
			if !running[s] {
				a.Log.Info("emulator running; holding its saves until it closes", "emulator", s)
			}
		}
		running = now
		for _, r := range results {
			switch {
			case r.Err != nil:
				a.Log.Warn("sync", "emulator", r.Emulator, "game", r.Game, "profile", r.Profile, "error", r.Err)
			case r.Outcome.Action != protocol.ActionNone:
				a.Log.Info("sync", "emulator", r.Emulator, "game", r.Game, "profile", r.Profile,
					"action", r.Outcome.Action, "snapshot", r.Outcome.Snapshot)
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
	}
}

// NewClient builds a client from the config.
func NewClient(c *Config) (*client.Client, error) {
	if c.Server == "" || c.Token == "" {
		return nil, errors.New("not paired yet; run: transaver pair <server-url>")
	}
	return client.New(c.Server, c.Token), nil
}
