// Package mobile exposes crossaver's sync engine, emulator layouts and pairing
// flow for gomobile bindings (Android AAR / iOS framework).
//
// All exported functions restrict their parameter and return types to gomobile
// primitives (string, bool, int, error) and exchange structured data as JSON so
// the Kotlin/Swift layer stays clean and typed without JNI slice wrappers.
package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/bulgadev/crossaver/internal/agent"
	"github.com/bulgadev/crossaver/internal/client"
	"github.com/bulgadev/crossaver/internal/protocol"
	"github.com/bulgadev/crossaver/internal/syncer"
	"github.com/bulgadev/crossaver/internal/vfs"
)

// DefaultServer returns the hosted crossaver server URL.
func DefaultServer() string {
	return agent.DefaultServer
}

// emulatorSpec describes one emulator type supported by the mobile client.
// Kept unexported because gomobile does not bind structs with slice fields;
// Kotlin/Swift callers decode the JSON returned by SupportedEmulatorsJSON.
type emulatorSpec struct {
	Type         string   `json:"type"`
	Name         string   `json:"name"`
	Platform     string   `json:"platform"`
	DefaultPaths []string `json:"default_paths"`
	// RootPaths are folders in private storage, found with root. A "*" in
	// one part of the path matches any name there, for app variants.
	RootPaths []string `json:"-"`
	Hint      string   `json:"hint"`
}

var supportedEmulators = []emulatorSpec{
	{
		Type:         "eden",
		Name:         "Eden",
		Platform:     "Switch",
		DefaultPaths: []string{"Eden", "eden"},
		RootPaths:    []string{"/data/media/0/Android/data/dev.eden.eden_emulator/files"},
		Hint:         "In the folder picker's menu, pick Eden.",
	},
	{
		Type:         "citron",
		Name:         "Citron",
		Platform:     "Switch",
		DefaultPaths: []string{"Citron", "citron"},
		Hint:         "In the folder picker's menu, pick Citron, or pick its user folder (containing nand/).",
	},
	{
		Type:         "sudachi",
		Name:         "Sudachi",
		Platform:     "Switch",
		DefaultPaths: []string{"Sudachi", "sudachi"},
		Hint:         "In the folder picker's menu, pick Sudachi, or pick its user folder (containing nand/).",
	},
	{
		Type:         "yuzu",
		Name:         "yuzu",
		Platform:     "Switch",
		DefaultPaths: []string{"yuzu", "Yuzu"},
		Hint:         "In the folder picker's menu, pick yuzu, or pick its user folder (containing nand/).",
	},
	{
		Type:         "kenjinx",
		Name:         "Kenji-NX",
		Platform:     "Switch",
		DefaultPaths: []string{"Kenji-NX", "kenjinx"},
		Hint:         "Pick Kenji-NX's user folder (containing bis/ and system/).",
	},
	{
		Type:         "ryujinx",
		Name:         "Ryujinx",
		Platform:     "Switch",
		DefaultPaths: []string{"Ryujinx", "ryujinx"},
		Hint:         "Pick Ryujinx's user folder (containing bis/ and system/).",
	},
	{
		Type:         "cemu",
		Name:         "Cemu",
		Platform:     "Wii U",
		DefaultPaths: []string{"Cemu", "cemu"},
		Hint:         "Pick Cemu's data folder (containing mlc01/ or usr/save/).",
	},
	{
		Type:         "dolphin",
		Name:         "Dolphin",
		Platform:     "GameCube / Wii",
		DefaultPaths: []string{"Dolphin", "dolphin-emu"},
		RootPaths:    []string{"/data/media/0/Android/data/org.dolphinemu.dolphinemu/files"},
		Hint:         "In the folder picker's menu, pick Dolphin. Use GCI Folder for GameCube saves.",
	},
	{
		Type:         "ppsspp",
		Name:         "PPSSPP",
		Platform:     "PSP",
		DefaultPaths: []string{"PSP", "PPSSPP"},
		RootPaths:    []string{"/data/media/0/Android/data/org.ppsspp.ppsspp/files"},
		Hint:         "Pick PPSSPP's PSP folder (containing SAVEDATA/).",
	},
	{
		Type:         "azahar",
		Name:         "Azahar",
		Platform:     "3DS",
		DefaultPaths: []string{"Azahar", "azahar-emu"},
		Hint:         "Pick Azahar's user folder (containing sdmc/).",
	},
	{
		Type:         "citra",
		Name:         "Citra",
		Platform:     "3DS",
		DefaultPaths: []string{"citra-emu", "Citra"},
		Hint:         "Pick Citra's user folder (containing sdmc/).",
	},
	{
		Type:         "lime3ds",
		Name:         "Lime3DS",
		Platform:     "3DS",
		DefaultPaths: []string{"Lime3DS", "lime3ds"},
		Hint:         "Pick Lime3DS's user folder (containing sdmc/).",
	},
	{
		Type:         "nethersx2",
		Name:         "NetherSX2",
		Platform:     "PS2",
		DefaultPaths: []string{"NetherSX2", "nethersx2"},
		RootPaths:    []string{"/data/media/0/Android/data/xyz.aethersx2.*/files", "/data/media/0/NetherSX2"},
		Hint:         "Pick NetherSX2's user folder (containing memcards/).",
	},
	{
		Type:         "aethersx2",
		Name:         "AetherSX2",
		Platform:     "PS2",
		DefaultPaths: []string{"AetherSX2", "aethersx2"},
		Hint:         "Pick AetherSX2's user folder (containing memcards/).",
	},
	{
		Type:         "mupen64plusfz",
		Name:         "Mupen64Plus FZ",
		Platform:     "N64",
		DefaultPaths: []string{"mupen64plus"},
		RootPaths:    []string{"/data/data/org.mupen64plusae.v3.fzurita*/files"},
		Hint:         "Pick the folder set in FZ under Settings, Data, External game data location.",
	},
	{
		Type:         "retroarch",
		Name:         "RetroArch",
		Platform:     "Multi-system",
		DefaultPaths: []string{"RetroArch", "RetroArch/saves"},
		Hint:         "Tip: RetroArch also supports built-in WebDAV Cloud Sync in Settings -> Saving -> Cloud Sync.",
	},
}

// SupportedEmulatorsJSON returns the list of supported mobile emulators as JSON.
func SupportedEmulatorsJSON() string {
	b, _ := json.Marshal(supportedEmulators)
	return string(b)
}

type discoveredEmulator struct {
	Type       string `json:"type"`
	Name       string `json:"name"`
	Platform   string `json:"platform"`
	Path       string `json:"path"`
	SavesCount int    `json:"saves_count"`
}

// DiscoverEmulatorsJSON scans common locations under storageRoot (e.g.
// "/storage/emulated/0") and returns matching folders that exist on disk.
func DiscoverEmulatorsJSON(storageRoot string) string {
	if storageRoot == "" {
		storageRoot = "/storage/emulated/0"
	}
	return discover(func(spec emulatorSpec) []string {
		var out []string
		for _, rel := range spec.DefaultPaths {
			out = append(out, filepath.Join(storageRoot, filepath.FromSlash(rel)))
		}
		return out
	})
}

// DiscoverRootJSON looks with root in the private folders emulators use by
// default. The root manager may ask the user to allow crossaver first. It
// fails when root was denied or the helper didn't start.
func DiscoverRootJSON() (string, error) {
	if !RootAvailable() {
		return "[]", nil
	}
	top, err := resolveRoot("/")
	if err != nil {
		return "", err
	}
	if _, err := vfs.Stat(top); err != nil {
		return "", err
	}
	return discover(func(spec emulatorSpec) []string {
		var out []string
		for _, p := range spec.RootPaths {
			for _, m := range rootGlob(p) {
				out = append(out, rootPrefix+m)
			}
		}
		return out
	}), nil
}

// rootGlob expands a "*" in a root path to the folders that match it.
func rootGlob(p string) []string {
	parts := strings.Split(p, "/")
	for i, part := range parts {
		if !strings.Contains(part, "*") {
			continue
		}
		parent := strings.Join(parts[:i], "/")
		dir, err := resolveRoot(parent)
		if err != nil {
			return nil
		}
		entries, err := vfs.ReadDir(dir)
		if err != nil {
			return nil
		}
		var out []string
		for _, e := range entries {
			if ok, _ := path.Match(part, e.Name()); ok && e.IsDir() {
				out = append(out, rootGlob(strings.Join(append([]string{parent, e.Name()}, parts[i+1:]...), "/"))...)
			}
		}
		return out
	}
	return []string{p}
}

// discover returns, for each emulator, the candidate folder with the most
// saves, or the first that exists.
func discover(candidates func(emulatorSpec) []string) string {
	out := []discoveredEmulator{}
	for _, spec := range supportedEmulators {
		var best *discoveredEmulator
		for _, folder := range candidates(spec) {
			dir, err := resolve(folder)
			if err != nil {
				continue
			}
			if st, err := vfs.Stat(dir); err != nil || !st.IsDir() {
				continue
			}
			em, err := agent.NewEmulator(spec.Type, dir)
			if err != nil {
				continue
			}
			saves, _ := em.Saves()
			if best == nil || len(saves) > best.SavesCount {
				best = &discoveredEmulator{
					Type:       spec.Type,
					Name:       spec.Name,
					Platform:   spec.Platform,
					Path:       folder,
					SavesCount: len(saves),
				}
			}
		}
		if best != nil {
			out = append(out, *best)
		}
	}
	b, _ := json.Marshal(out)
	return string(b)
}

type probeResult struct {
	Type       string         `json:"type"`
	Path       string         `json:"path"`
	Profiles   []probeProfile `json:"profiles"`
	SavesCount int            `json:"saves_count"`
	Games      []string       `json:"games"`
}

type probeProfile struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// ProbeEmulator inspects an emulator folder, a path or a document tree URI,
// and returns a JSON probe result.
func ProbeEmulator(emuType, path string) (string, error) {
	root, err := resolve(path)
	if err != nil {
		return "", err
	}
	st, err := vfs.Stat(root)
	if errors.Is(err, fs.ErrNotExist) {
		return "", errors.New("folder not found")
	}
	if err != nil {
		return "", fmt.Errorf("folder not accessible: %w", err)
	}
	if !st.IsDir() {
		return "", errors.New("that's a file, not a folder")
	}
	em, err := agent.NewEmulator(emuType, root)
	if err != nil {
		return "", err
	}
	profiles, err := em.Profiles()
	if err != nil {
		return "", err
	}
	saves, err := em.Saves()
	if err != nil {
		return "", err
	}
	res := probeResult{
		Type:       emuType,
		Path:       path,
		Profiles:   make([]probeProfile, 0, len(profiles)),
		SavesCount: len(saves),
		Games:      make([]string, 0, len(saves)),
	}
	for _, p := range profiles {
		res.Profiles = append(res.Profiles, probeProfile{ID: p.ID, Label: p.Label})
	}
	seenGame := map[string]bool{}
	for _, s := range saves {
		if !seenGame[s.Game] {
			seenGame[s.Game] = true
			res.Games = append(res.Games, s.Game)
		}
	}
	sort.Strings(res.Games)
	b, err := json.Marshal(res)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// StartPairing initiates RFC 8628 device pairing with kind="android".
// Returns JSON-encoded protocol.PairResponse.
func StartPairing(serverURL, deviceName string) (string, error) {
	serverURL = strings.TrimSpace(serverURL)
	if serverURL == "" {
		serverURL = agent.DefaultServer
	}
	deviceName = strings.TrimSpace(deviceName)
	if deviceName == "" {
		deviceName = "Android"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	resp, err := client.StartPair(ctx, serverURL, deviceName, "android")
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(resp)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// PollPairing checks once whether a pending pairing has been approved.
// Returns JSON-encoded protocol.PollResponse.
func PollPairing(serverURL, pollSecret string) (string, error) {
	serverURL = strings.TrimSpace(serverURL)
	if serverURL == "" {
		serverURL = agent.DefaultServer
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	resp, err := client.PollPair(ctx, serverURL, pollSecret)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(resp)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

type syncConfig struct {
	Server    string                `json:"server"`
	Token     string                `json:"token"`
	Emulators []agent.EmulatorEntry `json:"emulators"`
	SkipTypes []string              `json:"skip_types,omitempty"`
}

type syncProfileStatus struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Bound  bool   `json:"bound"`
	Player string `json:"player,omitempty"`
}

type syncItem struct {
	Emulator string `json:"emulator"`
	Game     string `json:"game"`
	Profile  string `json:"profile"`
	Action   string `json:"action"`
	Line     int64  `json:"line,omitempty"`
	Snapshot int64  `json:"snapshot,omitempty"`
	Error    string `json:"error,omitempty"`
}

type syncReport struct {
	SyncedAt        int64               `json:"synced_at"`
	Results         []syncItem          `json:"results"`
	Profiles        []syncProfileStatus `json:"profiles"`
	Skipped         []string            `json:"skipped"`
	Pushed          int                 `json:"pushed"`
	Pulled          int                 `json:"pulled"`
	Conflicts       int                 `json:"conflicts"`
	UnboundProfiles int                 `json:"unbound_profiles"`
	Failed          int                 `json:"failed"`
	Error           string              `json:"error,omitempty"`
}

// Sync runs one complete sync pass for the configured emulators and returns a
// JSON sync report.
func Sync(configJSON string) (string, error) {
	var cfg syncConfig
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return "", fmt.Errorf("bad sync config: %w", err)
	}
	cfg.Server = strings.TrimSpace(cfg.Server)
	if cfg.Server == "" {
		cfg.Server = agent.DefaultServer
	}
	if strings.TrimSpace(cfg.Token) == "" {
		return "", errors.New("device is not paired yet")
	}
	if len(cfg.Emulators) == 0 {
		return "", errors.New("no emulators configured")
	}

	skip := map[string]bool{}
	for _, s := range cfg.SkipTypes {
		skip[strings.ToLower(strings.TrimSpace(s))] = true
	}

	report := syncReport{
		SyncedAt: time.Now().Unix(),
		Results:  []syncItem{},
		Profiles: []syncProfileStatus{},
		Skipped:  []string{},
	}

	var emulators []agent.Emulator
	for _, entry := range cfg.Emulators {
		if skip[strings.ToLower(entry.Type)] {
			report.Skipped = append(report.Skipped, entry.Type)
			continue
		}
		root, err := resolve(entry.Path)
		var em agent.Emulator
		if err == nil {
			em, err = agent.NewEmulator(entry.Type, root)
		}
		if err != nil {
			report.Failed++
			report.Results = append(report.Results, syncItem{
				Emulator: entry.Type,
				Error:    err.Error(),
			})
			continue
		}
		if st, err := vfs.Stat(root); err != nil || !st.IsDir() {
			msg := "folder not found"
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				msg = err.Error()
			}
			report.Failed++
			report.Results = append(report.Results, syncItem{
				Emulator: entry.Type,
				Error:    msg,
			})
			continue
		}
		emulators = append(emulators, em)
	}

	if len(emulators) == 0 {
		b, err := json.Marshal(report)
		return string(b), err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	cl := client.New(cfg.Server, cfg.Token)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	// Query profile binding states up front so the UI can clearly inform the
	// user when a profile hasn't been bound to a player in the web panel yet.
	profReport := collectProfiles(emulators)
	if len(profReport) > 0 {
		pState, err := cl.Profiles(ctx, profReport)
		if err != nil {
			report.Error = err.Error()
			b, _ := json.Marshal(report)
			return string(b), nil
		}
		labelByID := map[string]string{}
		for _, p := range profReport {
			labelByID[p.ID] = p.Label
		}
		for _, p := range pState.Profiles {
			report.Profiles = append(report.Profiles, syncProfileStatus{
				ID:     p.ID,
				Label:  labelByID[p.ID],
				Bound:  p.Bound,
				Player: p.Player,
			})
			if !p.Bound {
				report.UnboundProfiles++
			}
		}
	}

	ag := &agent.Agent{
		Emulators: emulators,
		Engine:    &syncer.Engine{Client: cl, Log: log},
		Log:       log,
	}

	results, skipped, passErr := ag.Pass(ctx)
	report.Skipped = append(report.Skipped, skipped...)
	if passErr != nil {
		report.Error = passErr.Error()
	}

	for _, r := range results {
		item := syncItem{
			Emulator: r.Emulator,
			Game:     r.Game,
			Profile:  r.Profile,
			Action:   r.Outcome.Action,
			Line:     r.Outcome.Line,
			Snapshot: r.Outcome.Snapshot,
		}
		if r.Err != nil {
			item.Error = r.Err.Error()
			report.Failed++
		} else {
			switch r.Outcome.Action {
			case protocol.ActionPush:
				report.Pushed++
			case protocol.ActionPull:
				report.Pulled++
			case protocol.ActionConflict, protocol.ActionWait:
				report.Conflicts++
			}
		}
		report.Results = append(report.Results, item)
	}

	b, err := json.Marshal(report)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func collectProfiles(emulators []agent.Emulator) []protocol.Profile {
	var out []protocol.Profile
	seen := map[string]bool{}
	for _, e := range emulators {
		profiles, err := e.Profiles()
		if err != nil {
			continue
		}
		saves, _ := e.Saves()
		labels := map[string]string{}
		for _, p := range profiles {
			labels[p.ID] = p.Label
		}
		for _, s := range saves {
			if _, ok := labels[s.Profile]; !ok {
				labels[s.Profile] = ""
			}
		}
		for id, label := range labels {
			fullID := e.Name() + ":" + id
			if seen[fullID] {
				continue
			}
			seen[fullID] = true
			l := strings.ToUpper(e.Name()[:1]) + e.Name()[1:]
			if label != "" {
				l += " · " + label
			}
			out = append(out, protocol.Profile{ID: fullID, Label: l})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
