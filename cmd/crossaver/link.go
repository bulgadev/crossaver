package main

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/bulgadev/crossaver/internal/client"
	"github.com/bulgadev/crossaver/internal/protocol"
)

// linker links the computer to its server from the tray: it asks the
// server for a code and opens the server's link page with the code
// filled in, so linking is one click for someone signed in. It then
// waits in the background for the approval.
type linker struct {
	server string
	name   string
	open   func(string) error
	linked func(server, token string)
	log    *slog.Logger

	mu    sync.Mutex
	url   string    // the open request's link page
	until time.Time // when the open request expires
}

// link opens the link page, asking for a new code unless the last one
// is still good.
func (l *linker) link() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if time.Now().Before(l.until) {
		return l.open(l.url)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	start, err := client.StartPair(ctx, l.server, l.name, "agent")
	if err != nil {
		return err
	}
	if start.LinkURL == "" {
		return fmt.Errorf("%s is too old to link from the tray; run crossaver pair %s", l.server, l.server)
	}
	l.url = start.LinkURL
	l.until = time.Now().Add(time.Duration(start.ExpiresIn) * time.Second)
	go l.wait(start)
	return l.open(l.url)
}

// wait polls until the code is approved or expires.
func (l *linker) wait(start protocol.PairResponse) {
	interval := time.Duration(max(start.Interval, 1)) * time.Second
	deadline := time.Now().Add(time.Duration(start.ExpiresIn) * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(interval)
		poll, err := client.PollPair(context.Background(), l.server, start.PollSecret)
		if err != nil {
			l.log.Debug("waiting for approval", "error", err)
			continue
		}
		if poll.Status == "approved" {
			l.linked(l.server, poll.Token)
			return
		}
	}
}
