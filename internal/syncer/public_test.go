package syncer_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"testing"

	"github.com/bulgadev/crossaver/internal/store"
)

// The public API, with a token per scope, against devices that sync what
// it uploads.
func TestPublicAPI(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	sw, pc := w.pairDevice("Switch"), w.pairDevice("PC")
	sw.play(map[string]string{"progress.bin": "start"})
	sw.sync()
	pc.sync()

	token := func(scopes ...string) string {
		_, secret, err := w.store.CreateAccessToken(ctx, w.me.AccountID, "test", scopes, nil)
		if err != nil {
			t.Fatal(err)
		}
		return secret
	}
	reader, writer, devices := token(store.ScopeSavesRead), token(store.ScopeSavesRead, store.ScopeSavesWrite), token(store.ScopeDevicesRead)

	call := func(method, path, tok string, body []byte) (*http.Response, []byte) {
		t.Helper()
		req, _ := http.NewRequest(method, w.url+"/api/public/v1"+path, bytes.NewReader(body))
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/zip")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, b
	}
	decode := func(b []byte, v any) {
		t.Helper()
		if err := json.Unmarshal(b, v); err != nil {
			t.Fatalf("%v in %s", err, b)
		}
	}
	type apiErr struct {
		Code    string
		Scope   string
		Current *int64
	}
	expect := func(resp *http.Response, b []byte, status int, code string) apiErr {
		t.Helper()
		var e apiErr
		if resp.StatusCode != status {
			t.Fatalf("got %d, want %d: %s", resp.StatusCode, status, b)
		}
		decode(b, &e)
		if e.Code != code {
			t.Fatalf("code %q, want %q", e.Code, code)
		}
		return e
	}

	// Without a token, or with the wrong scope.
	resp, b := call("GET", "/games", "", nil)
	expect(resp, b, 401, "unauthorized")
	if resp.Header.Get("WWW-Authenticate") == "" || resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("401 headers: %v", resp.Header)
	}
	resp, b = call("GET", "/games", "cxa_not-a-real-token", nil)
	expect(resp, b, 401, "unauthorized")
	resp, b = call("GET", "/games", devices, nil)
	if e := expect(resp, b, 403, "insufficient_scope"); e.Scope != "saves:read" {
		t.Errorf("scope %q", e.Scope)
	}
	if resp, _ := call("OPTIONS", "/games/1/upload", "", nil); resp.StatusCode != 204 || resp.Header.Get("Access-Control-Allow-Headers") == "" {
		t.Errorf("preflight: %d %v", resp.StatusCode, resp.Header)
	}

	// Reading.
	var games struct {
		Games []struct {
			ID      int64
			Game    string
			Current *int64 `json:"current_snapshot"`
			Formats []struct{ Format string }
		}
	}
	_, b = call("GET", "/games", reader, nil)
	decode(b, &games)
	if len(games.Games) != 1 || games.Games[0].Current == nil || len(games.Games[0].Formats) < 2 || games.Games[0].Formats[1].Format != "jksv" {
		t.Fatalf("games: %s", b)
	}
	game, head := games.Games[0].ID, *games.Games[0].Current

	var snaps struct {
		Snapshots []struct {
			ID      int64
			Origin  string
			Current bool
			Device  string
		}
	}
	_, b = call("GET", fmt.Sprintf("/games/%d/snapshots", game), reader, nil)
	decode(b, &snaps)
	if len(snaps.Snapshots) != 1 || !snaps.Snapshots[0].Current || snaps.Snapshots[0].Origin != "sync" || snaps.Snapshots[0].Device != "Switch" {
		t.Fatalf("snapshots: %s", b)
	}

	resp, b = call("GET", fmt.Sprintf("/snapshots/%d/download?format=jksv", head), reader, nil)
	if _, params, _ := mime.ParseMediaType(resp.Header.Get("Content-Disposition")); resp.StatusCode != 200 || !strings.HasPrefix(params["filename"], "switch-") {
		t.Fatalf("download: %d %v", resp.StatusCode, resp.Header)
	}
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil || len(zr.File) != 1 || zr.File[0].Name != "progress.bin" {
		t.Fatalf("jksv zip: %v %v", zr, err)
	}
	resp, b = call("GET", fmt.Sprintf("/snapshots/%d/download?format=cemu:80000001", head), reader, nil)
	expect(resp, b, 400, "bad_request")

	// Another account's ids are not found, not forbidden.
	resp, b = call("GET", "/games/999", reader, nil)
	expect(resp, b, 404, "not_found")

	// Writing.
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
	save := zipOf(map[string]string{"Backup 2026-12-06/progress.bin": "from a script"})
	upload := fmt.Sprintf("/games/%d/upload", game)

	resp, b = call("POST", upload+fmt.Sprintf("?base=%d", head), reader, save)
	expect(resp, b, 403, "insufficient_scope")
	resp, b = call("POST", upload, writer, save)
	expect(resp, b, 400, "bad_request")

	// The PC moves the save on, so the script's base is stale.
	pc.play(map[string]string{"progress.bin": "pc played"})
	pc.sync()
	resp, b = call("POST", upload+fmt.Sprintf("?base=%d", head), writer, save)
	e := expect(resp, b, 409, "not_current")
	if e.Current == nil || *e.Current == head {
		t.Fatalf("not_current says current is %v", e.Current)
	}
	head = *e.Current

	resp, b = call("POST", upload+fmt.Sprintf("?base=%d", head), writer, []byte("not a zip"))
	expect(resp, b, 422, "bad_upload")
	other := zipOf(map[string]string{"nand/user/save/0000000000000000/EC573727F509799675F6E5112C581D7E/01007EF00011E000/progress.bin": "x"})
	resp, b = call("POST", upload+fmt.Sprintf("?base=%d", head), writer, other)
	expect(resp, b, 422, "bad_upload")

	resp, b = call("POST", upload+fmt.Sprintf("?base=%d", head), writer, save)
	var up struct {
		Changed  bool
		Layout   string
		Snapshot struct {
			ID      int64
			Origin  string
			Current bool
		}
	}
	decode(b, &up)
	if resp.StatusCode != 200 || !up.Changed || up.Layout != "plain" || up.Snapshot.Origin != "api" || !up.Snapshot.Current {
		t.Fatalf("upload: %d %s", resp.StatusCode, b)
	}
	if sw.sync(); sw.read("progress.bin") != "from a script" {
		t.Fatalf("switch has %q", sw.read("progress.bin"))
	}

	// Devices.
	var devs struct {
		Devices []struct {
			Name     string
			Linked   bool
			Profiles []struct{ Player *string }
		}
	}
	_, b = call("GET", "/devices", devices, nil)
	decode(b, &devs)
	if len(devs.Devices) != 2 || !devs.Devices[0].Linked || len(devs.Devices[0].Profiles) != 1 || devs.Devices[0].Profiles[0].Player == nil {
		t.Fatalf("devices: %s", b)
	}

	// The spec is public.
	if resp, b := call("GET", "/openapi.yaml", "", nil); resp.StatusCode != 200 || !bytes.HasPrefix(b, []byte("openapi: 3.1.0")) {
		t.Fatalf("openapi.yaml: %d", resp.StatusCode)
	}
}
