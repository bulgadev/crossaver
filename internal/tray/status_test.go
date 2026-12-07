package tray

import (
	"errors"
	"net"
	"testing"
	"time"

	"github.com/bulgadev/crossaver/internal/agent"
	"github.com/bulgadev/crossaver/internal/syncer"
)

func result(game, action string, err error) agent.Result {
	return agent.Result{Game: game, Outcome: syncer.Outcome{Action: action}, Err: err}
}

func TestSummarize(t *testing.T) {
	now := time.Date(2026, 12, 6, 18, 0, 0, 0, time.Local)
	offline := &net.OpError{Op: "dial", Err: errors.New("connection refused")}
	for _, tc := range []struct {
		st   agent.Status
		want string
		open bool
	}{
		{agent.Status{At: now, Paused: true}, "Paused", false},
		{agent.Status{At: now, Err: agent.ErrNoEmulators}, "No emulators found", false},
		{agent.Status{At: now, Err: offline}, "Can't reach the server", false},
		{agent.Status{At: now, Err: errors.New("401")}, "Couldn't sync; trying again soon", false},
		{agent.Status{At: now, Results: []agent.Result{result("a", "conflict", nil), result("a", "wait", nil)}}, "1 game needs a choice", true},
		{agent.Status{At: now, Results: []agent.Result{result("a", "conflict", nil), result("b", "wait", nil)}}, "2 games need a choice", true},
		{agent.Status{At: now, Results: []agent.Result{result("a", "", errors.New("disk full"))}}, "1 save couldn't sync", true},
		{agent.Status{At: now, Running: []string{"eden", "cemu"}}, "Eden and Cemu open; syncs when closed", false},
		{agent.Status{At: now.Add(-20 * time.Second), Results: []agent.Result{result("a", "push", nil)}}, "Up to date · synced just now", false},
		{agent.Status{At: now.Add(-5 * time.Minute)}, "Up to date · synced 5 minutes ago", false},
		{agent.Status{At: now.Add(-3 * time.Hour)}, "Up to date · synced 15:00", false},
	} {
		got := summarize(tc.st, now)
		if got.Text != tc.want || got.OpenPanel != tc.open {
			t.Errorf("got %+v, want %q (open %v)", got, tc.want, tc.open)
		}
	}
}

func TestNotifiesOnce(t *testing.T) {
	var w watcher
	choice := agent.Status{Results: []agent.Result{result("a", "conflict", nil)}}
	if n := w.after(choice); len(n) != 1 {
		t.Fatalf("first choice: %v", n)
	}
	if n := w.after(choice); len(n) != 0 {
		t.Fatalf("same choice again: %v", n)
	}
	w.after(agent.Status{}) // chosen in the panel
	if n := w.after(choice); len(n) != 1 {
		t.Fatalf("a new choice for the same game: %v", n)
	}
	two := agent.Status{Results: []agent.Result{result("b", "conflict", nil), result("c", "wait", nil)}}
	if n := w.after(two); len(n) != 1 || n[0].Title != "Games need a choice" {
		t.Fatalf("two at once: %v", n)
	}

	offline := agent.Status{Err: errors.New("down")}
	for i := 1; i < offlineAfter; i++ {
		if n := w.after(offline); len(n) != 0 {
			t.Fatalf("failure %d notified: %v", i, n)
		}
	}
	if n := w.after(offline); len(n) != 1 {
		t.Fatalf("failure %d: %v", offlineAfter, n)
	}
	if n := w.after(offline); len(n) != 0 {
		t.Fatalf("still down notified again: %v", n)
	}
}
