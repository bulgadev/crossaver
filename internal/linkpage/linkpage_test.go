package linkpage

import (
	"context"
	"io"
	"log/slog"
	"net/http"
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

func TestLinkPage(t *testing.T) {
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

	linked := make(chan [2]string, 1)
	p := &Page{Name: "Test PC", Linked: func(s, tok string) { linked <- [2]string{s, tok} }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	page, err := p.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	origin := "http://" + p.addr

	// A browser posts the form with "Origin: null" when the page's
	// referrer policy is no-referrer, so the guard would refuse it.
	if resp, err := http.Get(page); err != nil {
		t.Fatal(err)
	} else if rp := resp.Header.Get("Referrer-Policy"); rp != "same-origin" {
		t.Errorf("Referrer-Policy %q: the form needs same-origin to be sent with its Origin", rp)
	}

	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	post := func(target, origin, host, server string) (*http.Response, string) {
		t.Helper()
		req, _ := http.NewRequest("POST", target, strings.NewReader(url.Values{"server": {server}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if host != "" {
			req.Host = host
		}
		resp, err := noRedirect.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}

	// The locks.
	if resp, _ := post(page, "https://evil.example", "", ts.URL); resp.StatusCode != 403 {
		t.Errorf("another origin: %d", resp.StatusCode)
	}
	if resp, _ := post(page, "", "", ts.URL); resp.StatusCode != 403 {
		t.Errorf("no origin: %d", resp.StatusCode)
	}
	if resp, _ := post(page, origin, "evil.example:80", ts.URL); resp.StatusCode != 403 {
		t.Errorf("rebinding host: %d", resp.StatusCode)
	}
	if resp, _ := post(origin+"/", origin, "", ts.URL); resp.StatusCode != 404 {
		t.Errorf("without the secret: %d", resp.StatusCode)
	}

	// What people type.
	if _, body := post(page, origin, "", "   "); !strings.Contains(body, "Type the address") {
		t.Errorf("empty: %s", body)
	}
	if _, body := post(page, origin, "", "ftp://x"); !strings.Contains(body, "isn&#39;t a web address") {
		t.Errorf("bad scheme: %s", body)
	}
	if _, body := post(page, origin, "", "http://127.0.0.1:1"); !strings.Contains(body, "doesn&#39;t answer as a crossaver server") {
		t.Errorf("nothing there: %s", body)
	}

	// Linking.
	resp, _ := post(page, origin, "", ts.URL+"/")
	loc, _ := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != http.StatusSeeOther || loc.Path != "/link" || loc.Query().Get("code") == "" {
		t.Fatalf("submit: %d %s", resp.StatusCode, loc)
	}
	if err := st.ApprovePairing(context.Background(), owner.ID, loc.Query().Get("code")); err != nil {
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
	r, _ := http.Get(page)
	b, _ := io.ReadAll(r.Body)
	if !strings.Contains(string(b), "This computer is linked") {
		t.Fatalf("page after linking: %s", b)
	}
}

func TestNormalize(t *testing.T) {
	for in, want := range map[string]string{
		"saves.example.com":            "https://saves.example.com",
		" http://10.0.0.2:8420/ ":      "http://10.0.0.2:8420",
		"https://example.com/saves/?x": "https://example.com/saves",
	} {
		if got, err := normalize(in); err != nil || got != want {
			t.Errorf("normalize(%q) = %q, %v", in, got, err)
		}
	}
}
