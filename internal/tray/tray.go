//go:build !darwin || cgo

package tray

import (
	"context"
	"log/slog"
	"runtime"
	"sync"
	"time"

	"fyne.io/systray"

	"github.com/bulgadev/crossaver/internal/agent"
	"github.com/bulgadev/crossaver/internal/autostart"
)

// Options is what the tray needs.
type Options struct {
	// Agent syncs. Nil when the computer isn't linked yet: the tray then
	// calls Link straight away, offers it again in the menu, and waits
	// for an agent on Linked.
	Agent     *agent.Agent
	Link      func() error        // opens the server's page that links this computer
	OwnServer func()              // opens a page that links to another server
	Linked    <-chan *agent.Agent // delivers the agent once linked
	Interval  time.Duration
	PanelURL  func() string // opened by Open the panel
	Log       *slog.Logger
	// OpenURL opens a link in the browser.
	OpenURL func(string) error
	// StartEntry is what Start at login runs.
	StartEntry func() (autostart.Entry, error)
}

// Available reports whether this build has a tray.
const Available = true

// Run shows the tray icon and runs the agent until Quit. It has to be
// called from the main goroutine, as macOS requires.
func Run(o Options) error {
	ctx, cancel := context.WithCancel(context.Background())
	var agentDone sync.WaitGroup
	systray.Run(func() { ready(ctx, cancel, o, &agentDone) }, func() {
		cancel()
		agentDone.Wait()
	})
	return nil
}

func ready(ctx context.Context, cancel func(), o Options, agentDone *sync.WaitGroup) {
	switch runtime.GOOS {
	case "darwin":
		systray.SetTemplateIcon(templatePNG, templatePNG)
	case "windows":
		systray.SetIcon(ico(iconPNG, 64))
	default:
		systray.SetIcon(iconPNG)
	}
	systray.SetTooltip("crossaver")

	status := systray.AddMenuItem("Starting…", "")
	status.Disable()
	link := systray.AddMenuItem("Link this computer…", "")
	own := systray.AddMenuItem("Use your own server…", "")
	systray.AddSeparator()
	syncNow := systray.AddMenuItem("Sync now", "")
	pause := systray.AddMenuItemCheckbox("Pause syncing", "", false)
	panel := systray.AddMenuItem("Open the panel", "")
	systray.AddSeparator()
	login, _ := autostart.Enabled()
	atLogin := systray.AddMenuItemCheckbox("Start at login", "", login)
	quit := systray.AddMenuItem("Quit crossaver", "")

	var mu sync.Mutex
	var last agent.Status
	var w watcher
	show := func() {
		mu.Lock()
		s := summarize(last, time.Now())
		mu.Unlock()
		status.SetTitle(s.Text)
		systray.SetTooltip("crossaver: " + s.Text)
		if s.OpenPanel {
			status.Enable()
		} else {
			status.Disable()
		}
	}
	wake := make(chan struct{}, 1)
	poke := func() {
		select {
		case wake <- struct{}{}:
		default: // a pass is already asked for
		}
	}
	// start runs the agent; until it's called, the tray only offers
	// linking.
	var ag *agent.Agent
	start := func(a *agent.Agent) {
		ag = a
		ag.Wake = wake
		ag.OnPass = func(st agent.Status) {
			mu.Lock()
			last = st
			mu.Unlock()
			show()
			for _, n := range w.after(st) {
				if err := notify(n); err != nil {
					o.Log.Debug("notification", "error", err)
				}
			}
		}
		link.Hide()
		own.Hide()
		if on, _ := autostart.Enabled(); on {
			atLogin.Check()
		}
		syncNow.Show()
		pause.Show()
		panel.Show()
		agentDone.Add(1)
		go func() {
			defer agentDone.Done()
			if err := ag.Run(ctx, o.Interval); err != nil && ctx.Err() == nil {
				o.Log.Error("agent stopped", "error", err)
			}
		}()
	}
	// tryLink runs Link without holding up the menu, and says so in the
	// status line when the server can't be reached.
	tryLink := func() {
		go func() {
			if err := o.Link(); err != nil {
				o.Log.Warn("link", "error", err)
				status.SetTitle("Can't reach the server")
				systray.SetTooltip("crossaver: can't reach the server")
				return
			}
			status.SetTitle("Not linked to a server")
			systray.SetTooltip("crossaver: not linked to a server")
		}()
	}
	if o.Agent != nil {
		start(o.Agent)
	} else {
		status.SetTitle("Not linked to a server")
		systray.SetTooltip("crossaver: not linked to a server")
		syncNow.Hide()
		pause.Hide()
		panel.Hide()
		if o.OwnServer == nil {
			own.Hide()
		}
		tryLink()
	}

	open := func() {
		if err := o.OpenURL(o.PanelURL()); err != nil {
			o.Log.Warn("open the panel", "error", err)
		}
	}
	// "synced 3 minutes ago" has to move on by itself.
	tick := time.NewTicker(30 * time.Second)
	go func() {
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case a := <-o.Linked:
				if ag == nil && a != nil {
					start(a)
					if err := notify(notice{"This computer is linked", "Next, choose whose saves each profile holds on the panel's Devices page."}); err != nil {
						o.Log.Debug("notification", "error", err)
					}
				}
			case <-tick.C:
				if ag != nil {
					show()
				}
			case <-link.ClickedCh:
				tryLink()
			case <-own.ClickedCh:
				o.OwnServer()
			case <-status.ClickedCh:
				open()
			case <-panel.ClickedCh:
				open()
			case <-syncNow.ClickedCh:
				poke()
			case <-pause.ClickedCh:
				p := !ag.Paused()
				ag.SetPaused(p)
				if p {
					pause.Check()
					mu.Lock()
					last = agent.Status{At: time.Now(), Paused: true}
					mu.Unlock()
					show()
				} else {
					pause.Uncheck()
					poke()
				}
			case <-atLogin.ClickedCh:
				if err := toggleLogin(atLogin, o.StartEntry); err != nil {
					o.Log.Warn("start at login", "error", err)
				}
			case <-quit.ClickedCh:
				cancel()
				systray.Quit()
				return
			}
		}
	}()
}

func toggleLogin(item *systray.MenuItem, entry func() (autostart.Entry, error)) error {
	if item.Checked() {
		if err := autostart.Disable(); err != nil {
			return err
		}
		item.Uncheck()
		return nil
	}
	e, err := entry()
	if err == nil {
		err = autostart.Enable(e)
	}
	if err != nil {
		return err
	}
	item.Check()
	return nil
}
