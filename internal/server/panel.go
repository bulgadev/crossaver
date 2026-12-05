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
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/a-h/templ"

	"github.com/bulgadev/transaver/internal/store"
)

//go:embed static
var staticFiles embed.FS

const adminCookie = "transaver_admin"

type panel struct {
	Config
}

func registerPanel(mux *http.ServeMux, cfg Config) {
	p := &panel{cfg}
	static, _ := fs.Sub(staticFiles, "static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))

	mux.HandleFunc("GET /login", p.loginForm)
	mux.HandleFunc("POST /login", p.login)
	mux.Handle("POST /logout", p.admin(p.logout))

	mux.Handle("GET /{$}", p.admin(p.dashboard))
	mux.Handle("GET /pairings", p.admin(p.pairings))
	mux.Handle("POST /pairings/approve", p.admin(p.approve))
	mux.Handle("GET /lines/{id}", p.admin(p.line))
	mux.Handle("POST /conflicts/{id}/resolve", p.admin(p.resolve))
	mux.Handle("POST /snapshots/{id}/restore", p.admin(p.restore))
	mux.Handle("POST /snapshots/{id}/pin", p.admin(p.pin))
	mux.Handle("GET /snapshots/{id}/download", p.admin(p.download))
	mux.Handle("GET /devices", p.admin(p.devices))
	mux.Handle("POST /devices/{id}/revoke", p.admin(p.revoke))
	mux.Handle("POST /profiles/{id}/bind", p.admin(p.bind))
	mux.Handle("POST /players", p.admin(p.addPlayer))
}

// admin requires the admin cookie, and for writes, a same-origin request.
// The cookie is SameSite=Strict, so the origin check is a second lock on
// the same door.
func (p *panel) admin(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(adminCookie)
		if err != nil || !p.Store.CheckAdminToken(r.Context(), c.Value) {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if r.Method != http.MethodGet && !sameOrigin(r) {
			http.Error(w, "cross-origin request refused", http.StatusForbidden)
			return
		}
		next(w, r)
	})
}

func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		origin = r.Header.Get("Referer")
	}
	if origin == "" {
		return true // not a browser, or a browser that sends neither
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host == r.Host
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
		p.render(w, r, messagePage("Not found", "That item does not exist, or it was already handled."))
		return
	}
	p.Log.Error("panel", "path", r.URL.Path, "error", err)
	w.WriteHeader(http.StatusInternalServerError)
	p.render(w, r, messagePage("Something went wrong", "The server log has the details."))
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, store.ErrNotFound
	}
	return id, nil
}

func (p *panel) loginForm(w http.ResponseWriter, r *http.Request) {
	p.render(w, r, loginPage(false))
}

func (p *panel) login(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.FormValue("token"))
	if !p.Store.CheckAdminToken(r.Context(), token) {
		// Slow down guessing. Tokens are 256-bit, so this is courtesy, not
		// the defence.
		time.Sleep(500 * time.Millisecond)
		w.WriteHeader(http.StatusUnauthorized)
		p.render(w, r, loginPage(true))
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: adminCookie, Value: token, Path: "/",
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil,
		MaxAge: 30 * 24 * 3600,
	})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (p *panel) logout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: adminCookie, Value: "", Path: "/", MaxAge: -1})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (p *panel) dashboard(w http.ResponseWriter, r *http.Request) {
	lines, err := p.Store.Lines(r.Context())
	if err != nil {
		p.fail(w, r, err)
		return
	}
	conflicts, err := p.Store.OpenConflicts(r.Context(), 0)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	p.render(w, r, dashboardPage(lines, conflicts))
}

func (p *panel) pairings(w http.ResponseWriter, r *http.Request) {
	pending, err := p.Store.PendingPairings(r.Context())
	if err != nil {
		p.fail(w, r, err)
		return
	}
	p.render(w, r, pairingsBox(pending))
}

func (p *panel) approve(w http.ResponseWriter, r *http.Request) {
	err := p.Store.ApprovePairing(r.Context(), r.FormValue("code"))
	if errors.Is(err, store.ErrNotFound) {
		w.WriteHeader(http.StatusNotFound)
		p.render(w, r, messagePage("Code not found",
			"That code is wrong or expired. Codes last ten minutes; start pairing again on the device."))
		return
	}
	if err != nil {
		p.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/devices", http.StatusSeeOther)
}

func (p *panel) line(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	ctx := r.Context()
	l, err := p.Store.LineByID(ctx, id)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	conflicts, err := p.Store.OpenConflicts(ctx, id)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	history, err := p.Store.History(ctx, id)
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

func (p *panel) resolve(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	snap, err := p.Store.ResolveConflict(r.Context(), id, r.FormValue("keep") == "branch")
	if err != nil {
		p.fail(w, r, err)
		return
	}
	p.Log.Info("conflict resolved", "conflict", id, "keep", r.FormValue("keep"), "snapshot", snap.ID)
	http.Redirect(w, r, fmt.Sprintf("/lines/%d", snap.LineID), http.StatusSeeOther)
}

func (p *panel) restore(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	snap, err := p.Store.Restore(r.Context(), id)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/lines/%d", snap.LineID), http.StatusSeeOther)
}

func (p *panel) pin(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	if err := p.Store.SetPinned(r.Context(), id, r.FormValue("pin") == "1", r.FormValue("note")); err != nil {
		p.fail(w, r, err)
		return
	}
	snap, err := p.Store.Snapshot(r.Context(), id)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/lines/%d", snap.LineID), http.StatusSeeOther)
}

// download streams a snapshot as a zip, laid out with account/ and device/
// folders. Useful for importing by hand with JKSV or SaveMii.
func (p *panel) download(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	snap, err := p.Store.Snapshot(r.Context(), id)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	l, err := p.Store.LineByID(r.Context(), snap.LineID)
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

func (p *panel) devices(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	devices, err := p.Store.Devices(ctx)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	profiles, err := p.Store.Profiles(ctx, 0)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	players, err := p.Store.Players(ctx)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	p.render(w, r, devicesPage(devices, profiles, players))
}

func (p *panel) revoke(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	if err := p.Store.RevokeDevice(r.Context(), id); err != nil {
		p.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/devices", http.StatusSeeOther)
}

func (p *panel) bind(w http.ResponseWriter, r *http.Request) {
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
	if err := p.Store.BindProfile(r.Context(), id, player); err != nil {
		p.fail(w, r, err)
		return
	}
	if r.Header.Get("HX-Request") == "true" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, "/devices", http.StatusSeeOther)
}

func (p *panel) addPlayer(w http.ResponseWriter, r *http.Request) {
	if _, err := p.Store.CreatePlayer(r.Context(), r.FormValue("name")); err != nil {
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
