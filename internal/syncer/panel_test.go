package syncer_test

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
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
		req.AddCookie(&http.Cookie{Name: "crossaver_session", Value: token})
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

// A save uploaded in the panel, as a zip from an emulator's folder,
// reaches the devices, and Undo takes it back.
func TestUploadInThePanel(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	sw, pc := w.pairDevice("Switch"), w.pairDevice("PC")
	sw.play(map[string]string{"progress.bin": "start"})
	sw.sync()
	pc.sync()
	lines, err := w.store.Lines(ctx, w.me.AccountID)
	if err != nil || len(lines) != 1 {
		t.Fatalf("lines: %v %v", lines, err)
	}
	line := lines[0]
	if _, err := w.store.ClaimOwner(ctx, "owner@example.com"); err != nil {
		t.Fatal(err)
	}
	token, _, err := w.store.CreateSession(ctx, w.me.AccountID)
	if err != nil {
		t.Fatal(err)
	}
	browser := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	send := func(req *http.Request) (*http.Response, string) {
		t.Helper()
		req.Header.Set("Origin", w.url)
		req.AddCookie(&http.Cookie{Name: "crossaver_session", Value: token})
		resp, err := browser.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}
	get := func(path string) string {
		req, _ := http.NewRequest("GET", w.url+path, nil)
		_, page := send(req)
		return page
	}
	// upload sends one file, as a browser's file input does.
	upload := func(name string, content []byte) (*http.Response, string) {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="files"; filename=%q`, name))
		h.Set("Content-Type", "application/zip")
		part, _ := mw.CreatePart(h)
		part.Write(content)
		mw.Close()
		req, _ := http.NewRequest("POST", fmt.Sprintf("%s/games/%d/upload", w.url, line.ID), &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		return send(req)
	}
	zipOf := func(files map[string]string) []byte {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for name, content := range files {
			f, _ := zw.Create(name)
			f.Write([]byte(content))
		}
		zw.Close()
		return buf.Bytes()
	}

	// Another game's save is refused, and nothing changes.
	other := zipOf(map[string]string{"nand/user/save/0000000000000000/EC573727F509799675F6E5112C581D7E/01007EF00011E000/progress.bin": "x"})
	if resp, page := upload("other.zip", other); resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(page, "another game") {
		t.Fatalf("another game's save: %d\n%s", resp.StatusCode, page)
	}

	// The save from an Eden install, zipped with its folders.
	eden := zipOf(map[string]string{
		"Eden/nand/user/save/0000000000000000/EC573727F509799675F6E5112C581D7E/" + strings.TrimPrefix(line.GameID, "switch:") + "/progress.bin": "from eden",
	})
	resp, _ := upload("eden.zip", eden)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("upload: %d", resp.StatusCode)
	}
	page := get(resp.Header.Get("Location"))
	if !strings.Contains(page, "now uses the save you uploaded, read as an Eden or yuzu folder") || !strings.Contains(page, "Uploaded in the panel") {
		t.Fatalf("after uploading:\n%s", page)
	}
	if pc.sync(); pc.read("progress.bin") != "from eden" {
		t.Fatalf("pc has %q", pc.read("progress.bin"))
	}

	// The same save again changes nothing.
	resp, _ = upload("eden.zip", eden)
	if page := get(resp.Header.Get("Location")); !strings.Contains(page, "already has") {
		t.Fatalf("same upload:\n%s", page)
	}

	// Undo.
	i := strings.Index(page, `action="/snapshots/`)
	action := page[i+len(`action="`):]
	action = action[:strings.IndexByte(action, '"')]
	req, _ := http.NewRequest("POST", w.url+action, strings.NewReader("then=undone"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if resp, _ := send(req); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("undo: %d", resp.StatusCode)
	}
	if sw.sync(); sw.read("progress.bin") != "start" {
		t.Fatalf("switch has %q", sw.read("progress.bin"))
	}
}
