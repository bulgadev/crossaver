package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Config is the agent's settings file, agent.json in the user's config
// folder (~/.config/crossaver on Linux, %AppData%\crossaver on Windows).
type Config struct {
	Server    string          `json:"server"`
	Token     string          `json:"token"`
	Emulators []EmulatorEntry `json:"emulators,omitempty"` // empty: detect the default folders
	// RetroArch opts this PC agent into syncing RetroArch saves directly.
	// Off by default because RetroArch's built-in WebDAV Cloud Sync is the
	// default solution; turning both on at once is unnecessary.
	RetroArch bool `json:"retroarch,omitempty"`
	IntervalS int  `json:"interval_seconds,omitempty"`
	path      string
}

// DefaultServer is the hosted crossaver, which a computer links to unless
// its config names another server (self-hosting).
const DefaultServer = "https://crossaver.bulgaaw.com"

// ServerURL is the server to link to: the configured one, or the hosted
// one.
func (c *Config) ServerURL() string {
	if c.Server != "" {
		return c.Server
	}
	return DefaultServer
}

// EmulatorEntry points the agent at one emulator.
type EmulatorEntry struct {
	Type string `json:"type"` // eden, citron, sudachi, yuzu, ryujinx, kenjinx, cemu, dolphin, ppsspp, azahar, citra, lime3ds, pcsx2, nethersx2, aethersx2, retroarch
	Path string `json:"path"` // the emulator's user folder
}

// DefaultConfigPath is where the config lives unless -config says otherwise.
func DefaultConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "crossaver", "agent.json"), nil
}

// LoadConfig reads the config. A missing file is an empty config.
func LoadConfig(path string) (*Config, error) {
	c := &Config{path: path}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// Save writes the config with owner-only permissions, since it holds the
// device token.
func (c *Config) Save() error {
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.path)
}

// Interval is how often the agent checks emulators.
// Path is the file the config was loaded from.
func (c *Config) Path() string { return c.path }

func (c *Config) Interval() time.Duration {
	if c.IntervalS <= 0 {
		return 30 * time.Second
	}
	return time.Duration(c.IntervalS) * time.Second
}

// BuildEmulators turns the config into layouts. With no entries it looks in
// each emulator's default folder and keeps the ones that exist.
func (c *Config) BuildEmulators() ([]Emulator, error) {
	if len(c.Emulators) > 0 {
		var out []Emulator
		for _, e := range c.Emulators {
			em, err := newEmulator(e.Type, e.Path)
			if err != nil {
				return nil, err
			}
			if err := requireDir(e.Path); err != nil {
				return nil, err
			}
			out = append(out, em)
		}
		return out, nil
	}
	var out []Emulator
	for _, e := range DefaultLocations() {
		if dirExists(e.Path) {
			em, _ := newEmulator(e.Type, e.Path)
			out = append(out, em)
		}
	}
	if c.RetroArch {
		for _, e := range DefaultRetroArchLocations() {
			if dirExists(e.Path) {
				em, _ := newEmulator(e.Type, e.Path)
				out = append(out, em)
			}
		}
	}
	return out, nil
}

// NewEmulator constructs an Emulator layout for typ rooted at path.
func NewEmulator(typ, path string) (Emulator, error) {
	return newEmulator(typ, path)
}

func newEmulator(typ, path string) (Emulator, error) {
	switch typ {
	case "eden", "citron", "sudachi", "yuzu":
		return &Yuzu{Flavor: typ, Dir: path}, nil
	case "ryujinx", "kenjinx":
		return &Ryujinx{Flavor: typ, Dir: path}, nil
	case "cemu":
		return &Cemu{Dir: path}, nil
	case "dolphin":
		return &Dolphin{Dir: path}, nil
	case "ppsspp":
		return &PPSSPP{Dir: path}, nil
	case "azahar", "citra", "lime3ds":
		return &Azahar{Flavor: typ, Dir: path}, nil
	case "pcsx2", "nethersx2", "aethersx2":
		return &PCSX2{Flavor: typ, Dir: path}, nil
	case "retroarch":
		return &RetroArch{Dir: path}, nil
	case "mupen64plusfz":
		return &Mupen64PlusFZ{Dir: path}, nil
	default:
		return nil, fmt.Errorf("agent: unknown emulator type %q", typ)
	}
}

// DefaultLocations lists where each emulator keeps its data by default,
// taken from the emulators' source (see docs/emulators.md).
func DefaultLocations() []EmulatorEntry {
	home, _ := os.UserHomeDir()
	var out []EmulatorEntry
	add := func(typ string, parts ...string) {
		out = append(out, EmulatorEntry{Type: typ, Path: filepath.Join(parts...)})
	}

	switch runtime.GOOS {
	case "windows":
		appData := os.Getenv("APPDATA")
		for _, f := range []string{"eden", "citron", "sudachi", "yuzu"} {
			add(f, appData, f)
		}
		add("ryujinx", appData, "Ryujinx")
		add("cemu", appData, "Cemu")
		add("dolphin", appData, "Dolphin Emulator")
		add("dolphin", home, "Documents", "Dolphin Emulator")
		add("ppsspp", home, "Documents", "PPSSPP")
		for _, f := range []string{"azahar", "citra", "lime3ds"} {
			add(f, appData, f)
		}
		add("pcsx2", home, "Documents", "PCSX2")
	case "darwin":
		for _, f := range []string{"eden", "citron", "sudachi", "yuzu"} {
			add(f, xdgData(home), f)
		}
		add("ryujinx", home, "Library", "Application Support", "Ryujinx")
		add("cemu", home, "Library", "Application Support", "Cemu")
		add("dolphin", home, "Library", "Application Support", "Dolphin")
		add("ppsspp", home, ".config", "ppsspp")
		for _, f := range []string{"azahar", "citra", "lime3ds"} {
			add(f, home, "Library", "Application Support", f)
		}
		add("pcsx2", home, "Library", "Application Support", "PCSX2")
	case "android":
		// Common user-accessible folders on Android shared storage (/storage/emulated/0).
		sd := "/storage/emulated/0"
		for _, f := range []string{"eden", "citron", "sudachi", "yuzu"} {
			add(f, sd, f)
			add(f, sd, strings.ToUpper(f[:1])+f[1:])
		}
		add("kenjinx", sd, "Kenji-NX")
		add("cemu", sd, "Cemu")
		add("dolphin", sd, "Dolphin")
		add("dolphin", sd, "dolphin-emu")
		add("ppsspp", sd, "PSP")
		add("ppsspp", sd, "PPSSPP")
		add("azahar", sd, "Azahar")
		add("citra", sd, "citra-emu")
		add("nethersx2", sd, "NetherSX2")
		add("aethersx2", sd, "AetherSX2")
	default:
		for _, f := range []string{"eden", "citron", "sudachi", "yuzu"} {
			add(f, xdgData(home), f)
		}
		cfg := os.Getenv("XDG_CONFIG_HOME")
		if cfg == "" {
			cfg = filepath.Join(home, ".config")
		}
		add("ryujinx", cfg, "Ryujinx")
		add("ryujinx", home, ".var", "app", "io.github.ryubing.Ryujinx", "config", "Ryujinx")
		add("cemu", xdgData(home), "Cemu")
		add("cemu", home, ".var", "app", "info.cemu.Cemu", "data", "Cemu")
		add("dolphin", xdgData(home), "dolphin-emu")
		add("dolphin", home, ".var", "app", "org.DolphinEmu.dolphin-emu", "data", "dolphin-emu")
		add("ppsspp", cfg, "ppsspp")
		add("ppsspp", home, ".var", "app", "org.ppsspp.PPSSPP", "config", "ppsspp")
		add("azahar", xdgData(home), "azahar-emu")
		add("azahar", home, ".var", "app", "org.azahar_emu.Azahar", "data", "azahar-emu")
		add("citra", xdgData(home), "citra-emu")
		add("pcsx2", cfg, "PCSX2")
		add("pcsx2", home, ".var", "app", "net.pcsx2.PCSX2", "config", "PCSX2")
	}
	return out
}

// DefaultRetroArchLocations lists where RetroArch keeps its config and saves
// by default on each OS. It is only consulted when Config.RetroArch is true
// (RetroArch's built-in WebDAV Cloud Sync is the default).
func DefaultRetroArchLocations() []EmulatorEntry {
	home, _ := os.UserHomeDir()
	var out []EmulatorEntry
	add := func(parts ...string) {
		out = append(out, EmulatorEntry{Type: "retroarch", Path: filepath.Join(parts...)})
	}
	switch runtime.GOOS {
	case "windows":
		if appData := os.Getenv("APPDATA"); appData != "" {
			add(appData, "RetroArch")
		}
		add(`C:\RetroArch-Win64`)
	case "darwin":
		add(home, "Library", "Application Support", "RetroArch")
	default:
		cfg := os.Getenv("XDG_CONFIG_HOME")
		if cfg == "" {
			cfg = filepath.Join(home, ".config")
		}
		add(cfg, "retroarch")
		add(home, ".var", "app", "org.libretro.RetroArch", "config", "retroarch")
		add(home, "snap", "retroarch", "current", ".config", "retroarch")
	}
	return out
}

func xdgData(home string) string {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return d
	}
	return filepath.Join(home, ".local", "share")
}
