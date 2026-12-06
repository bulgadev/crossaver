package server

import (
	"archive/zip"
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/a-h/templ"

	"github.com/bulgadev/transaver/internal/store"
)

//go:embed static
var staticFiles embed.FS

type panel struct {
	Config
	keys *passkeys // nil when passkeys can't work at BaseURL
}

func registerPanel(mux *http.ServeMux, cfg Config) {
	p := &panel{Config: cfg}
	keys, err := newPasskeys(cfg.BaseURL)
	if err != nil {
		cfg.Log.Error("passkeys are off", "error", err)
	}
	p.keys = keys
	static, _ := fs.Sub(staticFiles, "static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))

	mux.HandleFunc("GET /setup", p.setupForm)
	mux.HandleFunc("POST /setup", p.setup)
	mux.HandleFunc("GET /login", p.loginForm)
	mux.HandleFunc("POST /login", p.login)
	mux.HandleFunc("GET /login/code", p.codeForm)
	mux.HandleFunc("POST /login/code", p.code)
	mux.HandleFunc("GET /login/verify", p.verifyForm)
	mux.HandleFunc("POST /login/verify", p.verify)
	mux.Handle("POST /logout", p.signedIn(p.logout))
	mux.HandleFunc("POST /login/passkey/start", p.passkeySignInStart)
	mux.HandleFunc("POST /login/passkey", p.passkeySignIn)
	mux.HandleFunc("GET /login/{provider}", p.oauthStart)
	mux.HandleFunc("GET /login/{provider}/callback", p.oauthCallback)
	mux.Handle("GET /account", p.signedIn(p.account))
	mux.Handle("GET /passkeys/offer", p.signedIn(p.offerPasskey))
	mux.Handle("POST /passkeys/start", p.signedIn(p.addPasskeyStart))
	mux.Handle("POST /passkeys", p.signedIn(p.addPasskey))
	mux.Handle("POST /passkeys/{id}/remove", p.signedIn(p.removePasskey))

	mux.Handle("GET /{$}", p.signedIn(p.dashboard))
	mux.Handle("GET /link", p.signedIn(p.linkForm))
	mux.Handle("POST /link", p.signedIn(p.link))
	mux.Handle("GET /lines/{id}", p.signedIn(p.line))
	mux.Handle("POST /conflicts/{id}/resolve", p.signedIn(p.resolve))
	mux.Handle("POST /snapshots/{id}/restore", p.signedIn(p.restore))
	mux.Handle("POST /snapshots/{id}/pin", p.signedIn(p.pin))
	mux.Handle("GET /snapshots/{id}/download", p.signedIn(p.download))
	mux.Handle("GET /devices", p.signedIn(p.devices))
	mux.Handle("POST /devices/{id}/revoke", p.signedIn(p.revoke))
	mux.Handle("POST /profiles/{id}/bind", p.signedIn(p.bind))
	mux.Handle("POST /players", p.signedIn(p.addPlayer))
}

func (p *panel) render(w http.ResponseWriter, r *http.Request, c templ.Component) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := c.Render(r.Context(), w); err != nil {
		p.Log.Error("render", "path", r.URL.Path, "error", err)
	}
}

func (p *panel) fail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		w.WriteHeader(http.StatusNotFound)
		p.render(w, r, messagePage("Not found", "That doesn't exist, or it was already dealt with."))
		return
	}
	p.Log.Error("panel", "path", r.URL.Path, "error", err)
	w.WriteHeader(http.StatusInternalServerError)
	p.render(w, r, messagePage("Something went wrong", "The server's log has the details."))
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, store.ErrNotFound
	}
	return id, nil
}

func (p *panel) dashboard(w http.ResponseWriter, r *http.Request, a store.Account) {
	lines, err := p.Store.Lines(r.Context(), a.ID)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	conflicts, err := p.Store.OpenConflicts(r.Context(), a.ID, 0)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	p.render(w, r, dashboardPage(lines, conflicts))
}

func (p *panel) line(w http.ResponseWriter, r *http.Request, a store.Account) {
	id, err := pathID(r)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	ctx := r.Context()
	l, err := p.Store.LineByID(ctx, a.ID, id)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	conflicts, err := p.Store.OpenConflicts(ctx, a.ID, id)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	history, err := p.Store.History(ctx, a.ID, id)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	nodes := make([]graphNode, len(history))
	for i, s := range history {
		nodes[i] = graphNode{ID: s.ID}
		if s.ParentID != nil {
			nodes[i].Parent = *s.ParentID
		}
		if s.MergeParentID != nil {
			nodes[i].MergeParent = *s.MergeParentID
		}
	}
	var headID int64
	if l.Head != nil {
		headID = l.Head.ID
	}
	p.render(w, r, linePage(l, conflicts, history, layoutGraph(nodes, headID)))
}

func (p *panel) resolve(w http.ResponseWriter, r *http.Request, a store.Account) {
	id, err := pathID(r)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	snap, err := p.Store.ResolveConflict(r.Context(), a.ID, id, r.FormValue("keep") == "branch")
	if err != nil {
		p.fail(w, r, err)
		return
	}
	p.Log.Info("conflict resolved", "conflict", id, "keep", r.FormValue("keep"), "snapshot", snap.ID)
	http.Redirect(w, r, fmt.Sprintf("/lines/%d", snap.LineID), http.StatusSeeOther)
}

func (p *panel) restore(w http.ResponseWriter, r *http.Request, a store.Account) {
	id, err := pathID(r)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	snap, err := p.Store.Restore(r.Context(), a.ID, id)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/lines/%d", snap.LineID), http.StatusSeeOther)
}

func (p *panel) pin(w http.ResponseWriter, r *http.Request, a store.Account) {
	id, err := pathID(r)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	if err := p.Store.SetPinned(r.Context(), a.ID, id, r.FormValue("pin") == "1", r.FormValue("note")); err != nil {
		p.fail(w, r, err)
		return
	}
	snap, err := p.Store.Snapshot(r.Context(), a.ID, id)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/lines/%d", snap.LineID), http.StatusSeeOther)
}

// download streams a snapshot as a zip, laid out with account/ and device/
// folders. Useful for importing by hand with JKSV or SaveMii.
func (p *panel) download(w http.ResponseWriter, r *http.Request, a store.Account) {
	id, err := pathID(r)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	snap, err := p.Store.Snapshot(r.Context(), a.ID, id)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	l, err := p.Store.LineByID(r.Context(), a.ID, snap.LineID)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	name := fmt.Sprintf("%s-%s-%d.zip", strings.ReplaceAll(l.GameID, ":", "-"), l.PlayerName, snap.ID)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))

	zw := zip.NewWriter(w)
	for _, e := range snap.Manifest.Entries() {
		if err := p.copyBlob(r.Context(), zw, e.Path, e.SHA256, snap.CreatedAt); err != nil {
			// Headers are gone; the best we can do is log and cut the
			// stream, which leaves the client with an invalid zip.
			p.Log.Error("download", "snapshot", id, "path", e.Path, "error", err)
			return
		}
	}
	zw.Close()
}

func (p *panel) copyBlob(ctx context.Context, zw *zip.Writer, name, hash string, mod time.Time) error {
	f, _, err := p.Blobs.Open(hash)
	if err != nil {
		return err
	}
	defer f.Close()
	dst, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: mod})
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, f)
	return err
}

func (p *panel) devices(w http.ResponseWriter, r *http.Request, a store.Account) {
	ctx := r.Context()
	devices, err := p.Store.Devices(ctx, a.ID)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	profiles, err := p.Store.Profiles(ctx, a.ID, 0)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	players, err := p.Store.Players(ctx, a.ID)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	p.render(w, r, devicesPage(devices, profiles, players))
}

func (p *panel) revoke(w http.ResponseWriter, r *http.Request, a store.Account) {
	id, err := pathID(r)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	if err := p.Store.RevokeDevice(r.Context(), a.ID, id); err != nil {
		p.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/devices", http.StatusSeeOther)
}

func (p *panel) bind(w http.ResponseWriter, r *http.Request, a store.Account) {
	id, err := pathID(r)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	var player *int64
	if v := r.FormValue("player"); v != "" {
		pid, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			http.Error(w, "bad player", http.StatusBadRequest)
			return
		}
		player = &pid
	}
	if err := p.Store.BindProfile(r.Context(), a.ID, id, player); err != nil {
		p.fail(w, r, err)
		return
	}
	if r.Header.Get("HX-Request") == "true" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, "/devices", http.StatusSeeOther)
}

func (p *panel) addPlayer(w http.ResponseWriter, r *http.Request, a store.Account) {
	if _, err := p.Store.CreatePlayer(r.Context(), a.ID, r.FormValue("name")); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		p.render(w, r, messagePage("Could not add player", err.Error()))
		return
	}
	http.Redirect(w, r, "/devices", http.StatusSeeOther)
}

// Helpers used by the templates.

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return plural(int(d.Minutes()), "minute", "minutes") + " ago"
	case d < 48*time.Hour:
		return plural(int(d.Hours()), "hour", "hours") + " ago"
	case d < 60*24*time.Hour:
		return plural(int(d.Hours()/24), "day", "days") + " ago"
	default:
		return t.Format("2 Jan 2006")
	}
}

func size(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KiB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1024*1024))
	}
}

// source says where a snapshot came from.
func source(s store.Snapshot) string {
	switch {
	case s.ProfileID == nil && s.MergeParentID != nil:
		return "Conflict resolved"
	case s.ProfileID == nil:
		return "Restored in the panel"
	case s.ProfileLabel != "":
		return s.DeviceName + " · " + s.ProfileLabel
	default:
		return s.DeviceName
	}
}

func profileName(p store.Profile) string {
	if p.Label != "" {
		return p.Label
	}
	return "Unnamed profile"
}

func nodeRadius(head bool) string {
	if head {
		return "6"
	}
	return "4.5"
}
