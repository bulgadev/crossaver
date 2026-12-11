package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/bulgadev/crossaver/internal/client"
	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/protocol"
	"github.com/bulgadev/crossaver/internal/savefs"
	"github.com/bulgadev/crossaver/internal/syncer"
)

// Agent syncs every save of every configured emulator.
//
// It never touches an emulator's saves while the emulator runs: a pull could
// be overwritten by the running game, and a push could catch a save half
// written. Instead it syncs when an emulator is closed, which in practice
// is right after a play session ends and before the next one starts.
type Agent struct {
	Emulators []Emulator
	// Find, when set, looks for emulators again before every pass, so
	// one installed after the agent started is picked up.
	Find   func() ([]Emulator, error)
	Engine *syncer.Engine
	Log    *slog.Logger

	// Wake, when set, starts a pass right away: the tray's Sync now.
	Wake <-chan struct{}
	// OnPass, when set, hears about every pass Run makes, for the tray.
	OnPass func(Status)
	// CheckEvery is how often Run looks for emulators that closed, so
	// their saves sync within seconds. Zero means 3 seconds.
	CheckEvery time.Duration

	paused atomic.Bool
	cache  *savefs.HashCache
	// processes lists running executables; tests replace it.
	processes func() (map[string]bool, error)
}

// Status is what one pass of Run did.
type Status struct {
	At      time.Time
	Results []Result
	Running []string // emulators left alone because they're open
	Err     error    // a pass-wide failure, such as the server being unreachable
	Paused  bool     // no pass was made
}

// Failed lists the saves that didn't sync.
func (s Status) Failed() []Result {
	var out []Result
	for _, r := range s.Results {
		if r.Err != nil {
			out = append(out, r)
		}
	}
	return out
}

// SetPaused stops or restarts Run's passes. A pass under way finishes.
func (a *Agent) SetPaused(p bool) { a.paused.Store(p) }

// Paused reports whether Run is paused.
func (a *Agent) Paused() bool { return a.paused.Load() }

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

// handlesGame reports whether a layout can hold saves for the given game id.
func handlesGame(e Emulator, game string) bool {
	switch e.Name() {
	case "cemu":
		return strings.HasPrefix(game, "wiiu:")
	case "retroarch":
		return strings.HasPrefix(game, "retroarch:")
	case "ppsspp":
		return strings.HasPrefix(game, "psp:")
	case "dolphin":
		return strings.HasPrefix(game, "gc:") || strings.HasPrefix(game, "wii:")
	case "azahar", "citra", "lime3ds":
		return strings.HasPrefix(game, "3ds:")
	case "mupen64plusfz":
		return strings.HasPrefix(game, "n64:")
	case "pcsx2", "nethersx2", "aethersx2":
		return strings.HasPrefix(game, "ps2:")
	default:
		return strings.HasPrefix(game, "switch:")
	}
}

func withCache(s syncer.Save, c *savefs.HashCache) syncer.Save {
	switch v := s.(type) {
	case savefs.Dir:
		v.Cache = c
		return v
	case *savefs.Files:
		v.Cache = c
		return v
	default:
		return s
	}
}

// ErrNoEmulators means there's nothing to sync on this computer.
var ErrNoEmulators = errors.New("agent: no emulators found")

// Pass syncs every closed emulator once. Running emulators are skipped and
// named in the skipped list.
func (a *Agent) Pass(ctx context.Context) (results []Result, skipped []string, err error) {
	if a.cache == nil {
		a.cache = savefs.NewHashCache()
	}
	if a.Find != nil {
		ems, err := a.Find()
		if err != nil {
			return nil, nil, err
		}
		a.Emulators = ems
	}
	if len(a.Emulators) == 0 {
		return nil, nil, ErrNoEmulators
	}
	var errs []error
	for _, e := range a.Emulators {
		// Look again for each emulator: one may start while another syncs.
		open, err := a.running(e)
		if err != nil {
			return results, skipped, errors.Join(append(errs, err)...)
		}
		if open {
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

func (a *Agent) running(e Emulator) (bool, error) {
	list := a.processes
	if list == nil {
		list = runningProcesses
	}
	procs, err := list()
	if err != nil {
		return false, fmt.Errorf("agent: list processes: %w", err)
	}
	return isRunning(procs, e), nil
}

// errStarted fails a pull whose emulator opened after the pass checked it.
var errStarted = errors.New("the emulator started during the sync; its save syncs after it closes")

// closedSave checks once more that the emulator is closed right before a
// pull writes, since syncing a save can take a while.
type closedSave struct {
	syncer.Save
	a *Agent
	e Emulator
}

func (s closedSave) Replace(m manifest.Manifest, fetch savefs.Fetcher) error {
	open, err := s.a.running(s.e)
	if err != nil {
		return err
	}
	if open {
		return errStarted
	}
	return s.Save.Replace(m, fetch)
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
		l := DisplayName(e.Name())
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
	sync := func(game, title, local string, save syncer.Save) {
		out, err := a.Engine.Sync(ctx, syncer.Target{Game: game, Title: title, Profile: profileID(e, local), Save: closedSave{withCache(save, a.cache), a, e}})
		results = append(results, Result{Emulator: e.Name(), Game: game, Profile: local, Outcome: out, Err: err})
		seen[game+"\x00"+local] = true
	}

	for _, s := range saves {
		if bound[profileID(e, s.Profile)] {
			sync(s.Game, s.Title, s.Profile, s.Save)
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
			if !handlesGame(e, l.Game) || seen[l.Game+"\x00"+local] {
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
			if p, ok := save.(Placeholder); ok {
				if m, err := p.Manifest(); err != nil || l.Head == nil || m.Hash() != l.Head.ContentHash {
					save = p.Empty()
				}
			}
			sync(l.Game, l.Title, local, save)
		}
	}
	return results, nil
}

// Placeholder is a save SaveFor finds on disk that holds nothing, such as
// a memory card never formatted. If it's exactly the server's copy, it
// syncs as it is, so nothing changes; otherwise it counts as no save, and
// the server's copy is pulled over it rather than conflicting with it.
type Placeholder interface {
	syncer.Save
	// Empty is the same save with nothing in it.
	Empty() syncer.Save
}

// Run syncs until ctx ends, logging what changed. It makes a pass every
// interval (that's how saves made elsewhere arrive), on Wake, and as soon
// as an emulator that was open closes, which is when people expect their
// save to go up.
func (a *Agent) Run(ctx context.Context, interval time.Duration) error {
	list := a.processes
	if list == nil {
		list = runningProcesses
	}
	every := a.CheckEvery
	if every <= 0 {
		every = 3 * time.Second
	}
	check := time.NewTicker(every)
	defer check.Stop()

	running := map[string]bool{}
	for {
		st := Status{At: time.Now(), Paused: a.Paused()}
		if !st.Paused {
			st.Results, st.Running, st.Err = a.Pass(ctx)
			a.logPass(st, running)
			running = map[string]bool{}
			for _, name := range st.Running {
				running[name] = true
			}
		}
		if a.OnPass != nil {
			a.OnPass(st)
		}

		next := time.NewTimer(interval)
	wait:
		for {
			select {
			case <-ctx.Done():
				next.Stop()
				return ctx.Err()
			case <-next.C:
				break wait
			case <-a.Wake:
				next.Stop()
				break wait
			case <-check.C:
				procs, err := list()
				if err != nil {
					continue
				}
				closed := ""
				for _, e := range a.Emulators {
					open := isRunning(procs, e)
					if running[e.Name()] && !open && closed == "" {
						closed = e.Name()
					}
					running[e.Name()] = open
				}
				if closed != "" && !a.Paused() {
					a.Log.Info("emulator closed; syncing", "emulator", closed)
					next.Stop()
					break wait
				}
			}
		}
	}
}

func (a *Agent) logPass(st Status, wasRunning map[string]bool) {
	if st.Err != nil {
		a.Log.Warn("sync pass failed", "error", st.Err)
	}
	for _, s := range st.Running {
		if !wasRunning[s] {
			a.Log.Info("emulator running; holding its saves until it closes", "emulator", s)
		}
	}
	for _, r := range st.Results {
		switch {
		case r.Err != nil:
			a.Log.Warn("sync", "emulator", r.Emulator, "game", r.Game, "profile", r.Profile, "error", r.Err)
		case r.Outcome.Action != protocol.ActionNone:
			a.Log.Info("sync", "emulator", r.Emulator, "game", r.Game, "profile", r.Profile,
				"action", r.Outcome.Action, "snapshot", r.Outcome.Snapshot)
		}
	}
}

// NewClient builds a client from the config.
func NewClient(c *Config) (*client.Client, error) {
	if c.Server == "" || c.Token == "" {
		return nil, errors.New("not paired yet; run: crossaver pair <server-url>")
	}
	return client.New(c.Server, c.Token), nil
}
