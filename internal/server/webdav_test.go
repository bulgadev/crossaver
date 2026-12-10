package server

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/bulgadev/crossaver/internal/blobstore"
	"github.com/bulgadev/crossaver/internal/retroarch"
	"github.com/bulgadev/crossaver/internal/store"
)

func md5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

func startWebDAVTest(t *testing.T) (*httptest.Server, *store.Store, *blobstore.Store, store.Account, store.Player, string) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	blobs, err := blobstore.Open(t.TempDir() + "/blobs")
	if err != nil {
		t.Fatal(err)
	}
	acc, err := st.CreateAccount(ctx, "retro@example.com")
	if err != nil {
		t.Fatal(err)
	}
	players, err := st.Players(ctx, acc.ID)
	if err != nil || len(players) != 1 {
		t.Fatalf("players: %v %v", players, err)
	}
	_, _, token, err := st.CreateWebDAVDevice(ctx, acc.ID, "Phone RetroArch", players[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(Handler(Config{
		Store: st,
		Blobs: blobs,
		Log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	}))
	t.Cleanup(srv.Close)
	return srv, st, blobs, acc, players[0], token
}

func webdavReq(t *testing.T, srv *httptest.Server, method, relPath, token string, body string, headers map[string]string) *http.Response {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, srv.URL+"/webdav/retroarch/"+relPath, r)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.SetBasicAuth("crossaver", token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestWebDAVRetroArchFullSyncFlow(t *testing.T) {
	ctx := context.Background()
	srv, st, _, acc, _, token := startWebDAVTest(t)

	// 1. Unauthenticated OPTIONS returns 401 with Basic challenge.
	resp := webdavReq(t, srv, http.MethodOptions, "", "", "", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth OPTIONS status = %d, want 401", resp.StatusCode)
	}
	if !strings.HasPrefix(resp.Header.Get("WWW-Authenticate"), "Basic ") {
		t.Fatalf("WWW-Authenticate = %q", resp.Header.Get("WWW-Authenticate"))
	}

	// 2. Authenticated OPTIONS advertises DAV: 1 and WebDAV methods.
	resp = webdavReq(t, srv, http.MethodOptions, "", token, "", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("OPTIONS status = %d, want 200", resp.StatusCode)
	}
	if resp.Header.Get("DAV") == "" {
		t.Fatal("missing DAV header on OPTIONS")
	}
	if !strings.Contains(resp.Header.Get("Allow"), "MKCOL") {
		t.Fatalf("Allow header missing MKCOL: %q", resp.Header.Get("Allow"))
	}

	// 3. First sync GET manifest.server returns 404 (empty server).
	resp = webdavReq(t, srv, http.MethodGet, "manifest.server", token, "", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("initial manifest.server status = %d, want 404", resp.StatusCode)
	}

	// 4. RetroArch non-destructive upload flow:
	// MKCOL deleted/saves/Snes9x/ -> COPY (404 first time) -> MKCOL saves/Snes9x/ -> PUT
	srmPath := "saves/Snes9x/Super%20Mario%20World%20(USA).srm"
	resp = webdavReq(t, srv, "MKCOL", "deleted/saves/Snes9x/", token, "", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("MKCOL status = %d, want 201", resp.StatusCode)
	}
	resp = webdavReq(t, srv, "COPY", srmPath, token, "", map[string]string{
		"Destination": srv.URL + "/webdav/retroarch/deleted/" + srmPath + "-261210-120000",
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("initial COPY status = %d, want 404", resp.StatusCode)
	}
	resp = webdavReq(t, srv, "MKCOL", "saves/Snes9x/", token, "", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("MKCOL saves status = %d, want 201", resp.StatusCode)
	}
	resp = webdavReq(t, srv, http.MethodPut, srmPath, token, "sram-v1", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("PUT save status = %d, want 201", resp.StatusCode)
	}

	// Also upload a save state (non-save WebDAV file) and manifest.server (accepted as no-op).
	statePath := "states/Snes9x/Super%20Mario%20World%20(USA).state"
	resp = webdavReq(t, srv, http.MethodPut, statePath, token, "state-bytes", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("PUT state status = %d, want 201", resp.StatusCode)
	}
	resp = webdavReq(t, srv, http.MethodPut, "manifest.server", token, `[{"path":"ignored","hash":"000"}]`, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("PUT manifest.server status = %d, want 204", resp.StatusCode)
	}

	// 5. GET manifest.server returns synthesized JSON with exact MD5s for both files.
	resp = webdavReq(t, srv, http.MethodGet, "manifest.server", token, "", nil)
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET manifest.server status = %d, want 200", resp.StatusCode)
	}
	if resp.ContentLength != int64(len(raw)) {
		t.Fatalf("ContentLength = %d, len = %d (RetroArch requires framed Content-Length)", resp.ContentLength, len(raw))
	}
	var entries []retroarchManifestEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatalf("manifest JSON invalid: %v\n%s", err, raw)
	}
	if len(entries) != 2 {
		t.Fatalf("got %d entries, want 2: %+v", len(entries), entries)
	}
	if entries[0].Path != "saves/Snes9x/Super Mario World (USA).srm" || entries[0].Hash != md5Hex("sram-v1") {
		t.Errorf("entry 0 = %+v", entries[0])
	}
	if entries[1].Path != "states/Snes9x/Super Mario World (USA).state" || entries[1].Hash != md5Hex("state-bytes") {
		t.Errorf("entry 1 = %+v", entries[1])
	}

	// 6. Save is a real crossaver line with history; second PUT creates snapshot 2.
	resp = webdavReq(t, srv, "COPY", srmPath, token, "", map[string]string{
		"Destination": srv.URL + "/webdav/retroarch/deleted/" + srmPath + "-261210-120100",
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("COPY existing status = %d, want 201", resp.StatusCode)
	}
	resp = webdavReq(t, srv, http.MethodPut, srmPath, token, "sram-v2-progress", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("PUT save v2 status = %d, want 201", resp.StatusCode)
	}

	lines, err := st.Lines(ctx, acc.ID)
	if err != nil || len(lines) != 1 {
		t.Fatalf("Lines: %+v %v", lines, err)
	}
	info, _ := retroarch.ParseSavePath("Snes9x/Super Mario World (USA).srm")
	if lines[0].GameID != info.GameID || lines[0].GameTitle != info.Title || lines[0].Snapshots != 2 {
		t.Fatalf("unexpected line: %+v", lines[0])
	}

	// 7. Restoring v1 in the crossaver panel immediately updates manifest.server and GET!
	hist, err := st.History(ctx, acc.ID, lines[0].ID)
	if err != nil || len(hist) != 2 {
		t.Fatalf("History: %d %v", len(hist), err)
	}
	v1Snap := hist[1] // newest first
	if _, err := st.Restore(ctx, acc.ID, v1Snap.ID); err != nil {
		t.Fatal(err)
	}
	resp = webdavReq(t, srv, http.MethodGet, srmPath, token, "", nil)
	gotBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(gotBytes) != "sram-v1" {
		t.Fatalf("GET after restore: status=%d body=%q", resp.StatusCode, gotBytes)
	}
	if resp.Header.Get("ETag") != `"`+md5Hex("sram-v1")+`"` {
		t.Errorf("ETag = %q", resp.Header.Get("ETag"))
	}

	// 8. MOVE/DELETE removes the state from webdav_files.
	resp = webdavReq(t, srv, "MOVE", statePath, token, "", map[string]string{
		"Destination": srv.URL + "/webdav/retroarch/deleted/" + statePath + "-261210-120200",
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("MOVE state status = %d, want 204", resp.StatusCode)
	}
	resp = webdavReq(t, srv, http.MethodGet, statePath, token, "", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("GET deleted state status = %d, want 404", resp.StatusCode)
	}

	// 9. PROPFIND lists collections and files with valid 207 XML.
	resp = webdavReq(t, srv, "PROPFIND", "saves/Snes9x/", token, "", map[string]string{"Depth": "1"})
	xmlRaw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusMultiStatus {
		t.Fatalf("PROPFIND status = %d, want 207", resp.StatusCode)
	}
	var ms struct {
		Responses []struct {
			Href string `xml:"href"`
		} `xml:"response"`
	}
	if err := xml.Unmarshal(xmlRaw, &ms); err != nil {
		t.Fatalf("PROPFIND XML invalid: %v\n%s", err, xmlRaw)
	}
	if len(ms.Responses) != 2 {
		t.Fatalf("PROPFIND responses = %d, want 2 (dir + .srm)", len(ms.Responses))
	}
}

func TestWebDAVUnboundAndRevoked(t *testing.T) {
	ctx := context.Background()
	srv, st, _, acc, _, token := startWebDAVTest(t)

	// Unbind the WebDAV profile -> 403 Forbidden.
	devs, _ := st.Devices(ctx, acc.ID)
	profs, _ := st.Profiles(ctx, acc.ID, devs[0].ID)
	if err := st.BindProfile(ctx, acc.ID, profs[0].ID, nil); err != nil {
		t.Fatal(err)
	}
	resp := webdavReq(t, srv, http.MethodOptions, "", token, "", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("unbound OPTIONS status = %d, want 403", resp.StatusCode)
	}

	// Revoke the device -> 401 Unauthorized.
	if err := st.RevokeDevice(ctx, acc.ID, devs[0].ID); err != nil {
		t.Fatal(err)
	}
	resp = webdavReq(t, srv, http.MethodOptions, "", token, "", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked OPTIONS status = %d, want 401", resp.StatusCode)
	}
}

func TestPanelConnectRetroArch(t *testing.T) {
	s := startSite(t, nil)
	c := s.setUp("retro@example.com")

	// GET /devices shows Connect RetroArch button.
	resp, body := s.get(c, "/devices")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "/devices/retroarch") {
		t.Fatalf("GET /devices status=%d missing RetroArch link", resp.StatusCode)
	}

	// GET /devices/retroarch renders form.
	resp, _ = s.get(c, "/devices/retroarch")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /devices/retroarch status=%d", resp.StatusCode)
	}

	// POST /devices/retroarch creates device and shows credentials once.
	resp, body = s.post(c, "/devices/retroarch", url.Values{"name": {"My Steam Deck"}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /devices/retroarch status=%d body=%s", resp.StatusCode, body)
	}
	if resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", resp.Header.Get("Cache-Control"))
	}
	if !strings.Contains(body, "/webdav/retroarch/") || !strings.Contains(body, "cxd_") {
		t.Fatalf("credentials page missing WebDAV URL or token:\n%s", body)
	}
}

// Only a RetroArch device's token opens WebDAV, and trying another one
// leaves no WebDAV profile behind on that device.
func TestWebDAVRefusesOtherDevices(t *testing.T) {
	ctx := context.Background()
	srv, st, _, acc, _, _ := startWebDAVTest(t)
	code, poll, _, err := st.StartPairing(ctx, "Desktop PC", "agent")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ApprovePairing(ctx, acc.ID, code); err != nil {
		t.Fatal(err)
	}
	dev, token, err := st.PollPairing(ctx, poll)
	if err != nil {
		t.Fatal(err)
	}
	resp := webdavReq(t, srv, "PROPFIND", "", token, "", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("PROPFIND with an agent's token: %d, want 403", resp.StatusCode)
	}
	if profiles, _ := st.Profiles(ctx, acc.ID, dev.ID); len(profiles) != 0 {
		t.Fatalf("the agent got profiles: %+v", profiles)
	}
}
