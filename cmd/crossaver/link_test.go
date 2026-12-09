package main

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bulgadev/crossaver/internal/blobstore"
	"github.com/bulgadev/crossaver/internal/server"
	"github.com/bulgadev/crossaver/internal/store"
)

func TestLinker(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	blobs, _ := blobstore.Open(filepath.Join(dir, "blobs"))
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	ts := httptest.NewServer(server.Handler(server.Config{Store: st, Blobs: blobs, Log: quiet}))
	defer ts.Close()
	owner, err := st.CreateAccount(context.Background(), "me@example.com")
	if err != nil {
		t.Fatal(err)
	}

	var opened []string
	linked := make(chan [2]string, 1)
	l := &linker{
		server: ts.URL,
		name:   "Test PC",
		open:   func(u string) error { opened = append(opened, u); return nil },
		linked: func(s, tok string) { linked <- [2]string{s, tok} },
		log:    quiet,
	}

	// The first click asks for a code; the second opens the same page.
	if err := l.link(); err != nil {
		t.Fatal(err)
	}
	if err := l.link(); err != nil {
		t.Fatal(err)
	}
	if len(opened) != 2 || opened[0] != opened[1] {
		t.Fatalf("opened %v", opened)
	}
	u, _ := url.Parse(opened[0])
	if u.Path != "/link" || u.Query().Get("code") == "" {
		t.Fatalf("link page %s", u)
	}

	if err := st.ApprovePairing(context.Background(), owner.ID, u.Query().Get("code")); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-linked:
		if got[0] != ts.URL || !strings.HasPrefix(got[1], "cxd_") {
			t.Fatalf("linked with %v", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("never linked")
	}

	// A server that isn't there is an error, for the tray to show.
	if err := (&linker{server: "http://127.0.0.1:1", log: quiet}).link(); err == nil {
		t.Fatal("linked to nothing")
	}
}
