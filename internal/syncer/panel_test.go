package syncer_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// The panel's side of a conflict: the choice box, choosing, and Undo,
// checked by what the devices end up with.
func TestChoosingInThePanelCanBeUndone(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	sw, pc := w.pairDevice("Switch"), w.pairDevice("PC")
	sw.play(map[string]string{"progress.bin": "start"})
	sw.sync()
	pc.sync()
	sw.play(map[string]string{"progress.bin": "switch went left"})
	pc.play(map[string]string{"progress.bin": "pc went right"})
	sw.sync()
	if out := pc.sync(); out.Action != "conflict" {
		t.Fatalf("pc: %+v", out)
	}
	conflicts, _ := w.store.OpenConflicts(ctx, w.me.AccountID, 0)
	line := conflicts[0].LineID

	// The panel only opens once the server has an owner.
	if _, err := w.store.ClaimOwner(ctx, "owner@example.com"); err != nil {
		t.Fatal(err)
	}
	token, _, err := w.store.CreateSession(ctx, w.me.AccountID)
	if err != nil {
		t.Fatal(err)
	}
	browser := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	do := func(method, path string, form url.Values) (*http.Response, string) {
		t.Helper()
		req, _ := http.NewRequest(method, w.url+path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", w.url)
		req.AddCookie(&http.Cookie{Name: "transaver_session", Value: token})
		resp, err := browser.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}
	// follow posts a form and loads the page it redirects to.
	follow := func(path string, form url.Values) string {
		t.Helper()
		resp, _ := do("POST", path, form)
		if resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("POST %s: %d", path, resp.StatusCode)
		}
		_, page := do("GET", resp.Header.Get("Location"), nil)
		return page
	}
	undo := func(page string) url.Values {
		t.Helper()
		form := url.Values{}
		for _, field := range []string{"then", "device"} {
			marker := `name="` + field + `" value="`
			i := strings.Index(page, marker)
			if i < 0 {
				t.Fatalf("no Undo button:\n%s", page)
			}
			v := page[i+len(marker):]
			form.Set(field, v[:strings.IndexByte(v, '"')])
		}
		return form
	}
	undoPath := func(page string) string {
		t.Helper()
		i := strings.Index(page, `action="/snapshots/`)
		v := page[i+len(`action="`):]
		return v[:strings.IndexByte(v, '"')]
	}

	_, page := do("GET", fmt.Sprintf("/games/%d", line), nil)
	if !strings.Contains(page, "Choose which save to keep") || !strings.Contains(page, "Keep the PC save") {
		t.Fatal("no choice box on the game page")
	}

	// Keep the current save (the Switch's). The PC gets it.
	page = follow(fmt.Sprintf("/conflicts/%d/resolve", conflicts[0].ID), url.Values{"keep": {"head"}})
	if !strings.Contains(page, "Kept the current save") || strings.Contains(page, "Choose which save to keep") {
		t.Fatalf("after keeping the current save:\n%s", page)
	}
	if pc.sync(); pc.read("progress.bin") != "switch went left" {
		t.Fatalf("pc has %q", pc.read("progress.bin"))
	}

	// Undo: the PC's save becomes current instead, and the Switch gets it.
	page = follow(undoPath(page), undo(page))
	if !strings.Contains(page, "now uses the PC save") {
		t.Fatalf("after the first undo:\n%s", page)
	}
	if sw.sync(); sw.read("progress.bin") != "pc went right" {
		t.Fatalf("switch has %q", sw.read("progress.bin"))
	}

	// Undo again: back to the Switch's save.
	page = follow(undoPath(page), undo(page))
	if !strings.Contains(page, "back to the save it had before") || strings.Contains(page, ">Undo<") {
		t.Fatalf("after the second undo:\n%s", page)
	}
	if sw.sync(); sw.read("progress.bin") != "switch went left" {
		t.Fatalf("switch has %q", sw.read("progress.bin"))
	}
}
