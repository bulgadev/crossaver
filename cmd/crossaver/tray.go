package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/bulgadev/crossaver/internal/agent"
	"github.com/bulgadev/crossaver/internal/autostart"
	"github.com/bulgadev/crossaver/internal/linkpage"
	"github.com/bulgadev/crossaver/internal/syncer"
	"github.com/bulgadev/crossaver/internal/tray"
)

// maxLog is how big the tray's log grows before it starts over.
const maxLog = 1 << 20

func trayCmd(cfg *agent.Config) error {
	if !tray.Available {
		return tray.Run(tray.Options{})
	}
	// Started at login there's no terminal, so the log goes next to the
	// config file.
	logFile, err := openLog(filepath.Join(filepath.Dir(cfg.Path()), "agent.log"))
	if err != nil {
		return err
	}
	defer logFile.Close()
	log := slog.New(slog.NewTextHandler(io.MultiWriter(logFile, bestEffort{os.Stderr}), nil))
	log.Info("tray started", "version", version, "server", cfg.Server)

	o := tray.Options{
		Interval:   cfg.Interval(),
		PanelURL:   func() string { return cfg.Server },
		Log:        log,
		OpenURL:    openBrowser,
		StartEntry: func() (autostart.Entry, error) { return startEntry(cfg) },
	}
	if cfg.Token != "" {
		if o.Agent, err = trayAgent(cfg, log); err != nil {
			return err
		}
		return tray.Run(o)
	}

	// Not linked yet. The tray links to the configured server, or the
	// hosted one, straight away. "Use your own server…" opens a local
	// page that asks for another address.
	linked := make(chan *agent.Agent, 1)
	name, _ := os.Hostname()
	var mu sync.Mutex
	done := false
	onLinked := func(server, token string) {
		mu.Lock()
		defer mu.Unlock()
		if done {
			return
		}
		cfg.Server, cfg.Token = server, token
		if err := cfg.Save(); err != nil {
			log.Error("save the config", "error", err)
			return
		}
		done = true
		log.Info("linked", "server", server)
		// A linked computer that stops syncing after a restart is the
		// likeliest way this goes wrong, so linking turns on start at
		// login. The tray's menu turns it off.
		if e, err := startEntry(cfg); err == nil {
			err = autostart.Enable(e)
			if err != nil {
				log.Warn("start at login", "error", err)
			}
		}
		a, err := trayAgent(cfg, log)
		if err != nil {
			log.Error("start syncing", "error", err)
			return
		}
		linked <- a
	}
	l := &linker{server: cfg.ServerURL(), name: name, open: openBrowser, linked: onLinked, log: log}
	page := &linkpage.Page{Name: name, Linked: onLinked}
	var pageURL string
	o.Linked = linked
	o.Link = l.link
	o.OwnServer = func() {
		if pageURL == "" {
			u, err := page.Start(context.Background())
			if err != nil {
				log.Warn("start the link page", "error", err)
				return
			}
			pageURL = u
		}
		if err := openBrowser(pageURL); err != nil {
			log.Warn("open the link page", "error", err, "url", pageURL)
		}
	}
	return tray.Run(o)
}

// trayAgent is the agent with emulators looked for again before every
// pass, so one installed later is picked up without a restart.
func trayAgent(cfg *agent.Config, log *slog.Logger) (*agent.Agent, error) {
	c, err := agent.NewClient(cfg)
	if err != nil {
		return nil, err
	}
	return &agent.Agent{
		Find:   cfg.BuildEmulators,
		Engine: &syncer.Engine{Client: c, Log: log},
		Log:    log,
	}, nil
}

func openLog(path string) (*os.File, error) {
	if info, err := os.Stat(path); err == nil && info.Size() > maxLog {
		_ = os.Rename(path, path+".old")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
}

// startEntry is how the tray is started at login: with this config file
// when it isn't the default one. On Windows the release has a separate
// crossaver-tray.exe, built as a GUI program so no console window opens
// at login; it's used when it's next to this one.
func startEntry(cfg *agent.Config) (autostart.Entry, error) {
	args := []string{"tray"}
	if def, err := agent.DefaultConfigPath(); err == nil && def != cfg.Path() {
		if abs, err := filepath.Abs(cfg.Path()); err == nil {
			args = append(args, "-config", abs)
		}
	}
	e, err := autostart.Self(args...)
	if err != nil {
		return e, err
	}
	if runtime.GOOS == "windows" {
		tray := filepath.Join(filepath.Dir(e.Exe), "crossaver-tray.exe")
		if _, err := os.Stat(tray); err == nil {
			e.Exe = tray
		}
	}
	return e, nil
}

func autostartCmd(cfg *agent.Config, args []string) error {
	if len(args) != 1 || (args[0] != "on" && args[0] != "off") {
		on, err := autostart.Enabled()
		if err != nil {
			return err
		}
		fmt.Printf("Start at login is %s. Change it with: crossaver autostart on|off\n", map[bool]string{true: "on", false: "off"}[on])
		return nil
	}
	if args[0] == "off" {
		return autostart.Disable()
	}
	if !tray.Available {
		return errors.New("this build has no menu-bar icon to start; use a launchd agent with crossaver run")
	}
	e, err := startEntry(cfg)
	if err != nil {
		return err
	}
	if err := autostart.Enable(e); err != nil {
		return err
	}
	fmt.Println("crossaver now starts at login, with its tray icon.")
	return nil
}

// bestEffort writes where it can and never fails. The tray's stderr is
// often nowhere: started at login, or as the Windows GUI build, writing
// to it fails, and io.MultiWriter would then stop before the log file.
type bestEffort struct{ w io.Writer }

func (b bestEffort) Write(p []byte) (int, error) {
	b.w.Write(p)
	return len(p), nil
}
