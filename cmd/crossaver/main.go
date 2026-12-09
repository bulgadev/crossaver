// Command crossaver is the PC agent: it pairs with a server, finds emulator
// saves, and keeps them in sync.
//
//	crossaver pair [server-url] [-name NAME]
//	crossaver detect
//	crossaver sync
//	crossaver run
//	crossaver tray
//	crossaver autostart on|off
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/bulgadev/crossaver/internal/agent"
	"github.com/bulgadev/crossaver/internal/client"
	"github.com/bulgadev/crossaver/internal/protocol"
	"github.com/bulgadev/crossaver/internal/syncer"
)

var version = "dev"

const usage = `crossaver keeps emulator saves in sync with a crossaver server.

Usage:
  crossaver pair [server-url] [-name NAME]   link this computer (to crossaver.bulgaaw.com
                                             unless you give your own server)
  crossaver detect                           list emulators, profiles and saves found
  crossaver sync                             sync once and print what happened
  crossaver run                              keep syncing (run this as a service)
  crossaver tray                             keep syncing, with a tray icon
  crossaver autostart on|off                 start the tray icon at login
  crossaver version

Flags for every command:
  -config PATH   config file (default: %s)
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "crossaver:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	defPath, err := agent.DefaultConfigPath()
	if err != nil {
		return err
	}
	// Opened from Finder, Explorer or an app menu, there's no terminal to
	// print help to: that means the tray.
	if len(args) == 0 && !interactive() {
		args = []string{"tray"}
	}
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Printf(usage, defPath)
		return nil
	}
	cmd, args := args[0], args[1:]

	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	cfgPath := fs.String("config", defPath, "config file")
	name := fs.String("name", "", "device name shown in the panel (pair)")
	var positional []string
	// Allow flags after positional arguments: "pair URL -name X".
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return err
		}
		args = fs.Args()
		if len(args) > 0 {
			positional, args = append(positional, args[0]), args[1:]
		}
	}

	cfg, err := agent.LoadConfig(*cfgPath)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch cmd {
	case "version":
		fmt.Println("crossaver", version)
		return nil
	case "pair":
		return pair(ctx, cfg, positional, *name)
	case "detect":
		return detect(cfg)
	case "sync", "run":
		return syncCmd(ctx, cfg, cmd == "run")
	case "tray":
		stop() // the tray's Quit ends it; Ctrl-C still works through the OS
		return trayCmd(cfg)
	case "autostart":
		return autostartCmd(cfg, positional)
	default:
		return fmt.Errorf("unknown command %q; run crossaver help", cmd)
	}
}

// interactive reports whether stdin is a terminal.
func interactive() bool {
	info, err := os.Stdin.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func pair(ctx context.Context, cfg *agent.Config, args []string, name string) error {
	if len(args) > 1 {
		return errors.New("usage: crossaver pair [server-url] [-name NAME]")
	}
	server := cfg.ServerURL()
	if len(args) == 1 {
		server = args[0]
	}
	if name == "" {
		name, _ = os.Hostname()
	}
	token, err := client.Pair(ctx, server, name, "agent", func(start protocol.PairResponse) {
		if start.LinkURL == "" { // a server from before link URLs
			fmt.Printf("\nOpen the crossaver panel and approve this code:\n\n    %s\n\nWaiting...\n", start.Code)
			return
		}
		opened := openBrowser(start.LinkURL) == nil
		if opened {
			fmt.Printf("\nYour browser should open the crossaver panel. Check it shows this code, then approve it:\n\n")
		} else {
			fmt.Printf("\nOpen this link in a browser and approve the code:\n\n    %s\n\n", start.LinkURL)
		}
		fmt.Printf("    %s\n\nWaiting...\n", start.Code)
	})
	if err != nil {
		return err
	}
	cfg.Server, cfg.Token = server, token
	if err := cfg.Save(); err != nil {
		return err
	}
	fmt.Println("Linked. Next: on the panel's Devices page, choose whose saves each profile holds.")
	fmt.Println("Then run: crossaver sync")
	return nil
}

func detect(cfg *agent.Config) error {
	ems, err := cfg.BuildEmulators()
	if err != nil {
		return err
	}
	if len(ems) == 0 {
		fmt.Println("No emulators found in their default folders. Add them to the config file:")
		fmt.Println(`  "emulators": [{"type": "eden", "path": "/path/to/eden"}]`)
		return nil
	}
	for _, e := range ems {
		fmt.Printf("%s  %s\n", e.Name(), e.Root())
		profiles, err := e.Profiles()
		if err != nil {
			fmt.Printf("  profiles: %v\n", err)
		}
		for _, p := range profiles {
			fmt.Printf("  profile %s  %s\n", p.ID, p.Label)
		}
		saves, err := e.Saves()
		if err != nil {
			fmt.Printf("  saves: %v\n", err)
			continue
		}
		fmt.Printf("  %d saves\n", len(saves))
		for _, s := range saves {
			fmt.Printf("    %s  profile %s\n", s.Game, s.Profile)
		}
	}
	return nil
}

// newAgent builds the agent from the config.
func newAgent(cfg *agent.Config, log *slog.Logger) (*agent.Agent, error) {
	c, err := agent.NewClient(cfg)
	if err != nil {
		return nil, err
	}
	ems, err := cfg.BuildEmulators()
	if err != nil {
		return nil, err
	}
	if len(ems) == 0 {
		return nil, errors.New("no emulators found; run crossaver detect")
	}
	return &agent.Agent{Emulators: ems, Engine: &syncer.Engine{Client: c, Log: log}, Log: log}, nil
}

func syncCmd(ctx context.Context, cfg *agent.Config, loop bool) error {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	a, err := newAgent(cfg, log)
	if err != nil {
		return err
	}
	if _, err := a.Engine.Client.Info(ctx); err != nil {
		return err
	}

	if loop {
		err := a.Run(ctx, cfg.Interval())
		if errors.Is(err, context.Canceled) {
			return nil
		}
		return err
	}

	results, skipped, err := a.Pass(ctx)
	for _, s := range skipped {
		fmt.Printf("%s is running; its saves sync after it closes\n", s)
	}
	for _, r := range results {
		status := r.Outcome.Action
		if r.Err != nil {
			status = "error: " + r.Err.Error()
		}
		fmt.Printf("%-8s %-28s %-36s %s\n", r.Emulator, r.Game, r.Profile, status)
	}
	return err
}
