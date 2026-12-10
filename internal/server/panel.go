package server

import (
	"archive/zip"
	"cmp"
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/a-h/templ"

	"github.com/bulgadev/crossaver/internal/blobstore"
	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/store"
	"github.com/bulgadev/crossaver/internal/transfer"
)

//go:embed static
var staticFiles embed.FS

type panel struct {
	Config
	keys     *passkeys // nil when passkeys can't work at BaseURL
	releases *releases // nil without the homepage

	pwPerEmail    *rateLimiter // wrong passwords per address
	pwPerIP       *rateLimiter // wrong passwords per client IP
	mailPerIP     *rateLimiter // emails asked for per client IP
	mailTotal     *rateLimiter // emails asked for in all, under one key
	passkeyStarts *rateLimiter // passkey sign-ins started per client IP
}

func registerPanel(mux *http.ServeMux, cfg Config) {
	p := &panel{
		Config:        cfg,
		pwPerEmail:    newRateLimiter(maxPasswordFailures, passwordLockWindow, maxTrackedKeys),
		pwPerIP:       newRateLimiter(maxPasswordFailuresIP, passwordLockWindow, maxTrackedKeys),
		mailPerIP:     newRateLimiter(mailsPerIP, time.Hour, maxTrackedKeys),
		mailTotal:     newRateLimiter(mailsPerHour, time.Hour, 1),
		passkeyStarts: newRateLimiter(passkeyStartsPerIP, time.Minute, maxTrackedKeys),
	}
	keys, err := newPasskeys(cfg.BaseURL)
	if err != nil {
		cfg.Log.Error("passkeys are off", "error", err)
	}
	p.keys = keys
	// Go doesn't know this one, and browsers want it labelled.
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
	mux.Handle("GET /static/", serveStatic())

	mux.HandleFunc("GET /setup", p.setupForm)
	mux.HandleFunc("POST /setup", p.setup)
	mux.HandleFunc("GET /login", p.loginForm)
	mux.HandleFunc("POST /login", p.loginPassword)
	mux.HandleFunc("GET /login/email", p.emailLoginForm)
	mux.HandleFunc("POST /login/email", p.emailLogin)
	mux.HandleFunc("GET /login/code", p.codeForm)
	mux.HandleFunc("POST /login/code", p.code)
	mux.HandleFunc("GET /login/verify", p.verifyForm)
	mux.HandleFunc("POST /login/verify", p.verify)
	mux.HandleFunc("GET /signup", p.signupForm)
	mux.HandleFunc("POST /signup", p.signup)
	mux.HandleFunc("GET /signup/code", p.signupCodeForm)
	mux.HandleFunc("POST /signup/code", p.signupCode)
	mux.HandleFunc("GET /signup/verify", p.signupVerifyForm)
	mux.HandleFunc("POST /signup/verify", p.signupVerify)
	mux.HandleFunc("GET /login/reset", p.resetForm)
	mux.HandleFunc("POST /login/reset", p.reset)
	mux.HandleFunc("POST /login/reset/code", p.resetCode)
	mux.HandleFunc("GET /login/reset/verify", p.resetVerifyForm)
	mux.HandleFunc("POST /login/reset/verify", p.resetVerify)
	mux.Handle("POST /logout", p.signedIn(p.logout))
	mux.HandleFunc("POST /login/passkey/start", p.passkeySignInStart)
	mux.HandleFunc("POST /login/passkey", p.passkeySignIn)
	mux.HandleFunc("GET /login/{provider}", p.oauthStart)
	mux.HandleFunc("GET /login/{provider}/callback", p.oauthCallback)
	mux.Handle("GET /settings", p.signedIn(p.settings))
	mux.Handle("GET /settings/password", p.signedIn(p.passwordForm))
	mux.Handle("POST /settings/password", p.signedIn(p.updatePassword))
	mux.Handle("GET /settings/delete", p.signedIn(p.deleteAccountForm))
	mux.Handle("POST /settings/delete", p.signedIn(p.deleteAccount))
	mux.Handle("GET /settings/tokens/new", p.signedIn(p.newTokenForm))
	mux.Handle("POST /settings/tokens", p.signedIn(p.createToken))
	mux.Handle("POST /settings/tokens/{id}/delete", p.signedIn(p.deleteToken))
	mux.Handle("POST /passkeys/start", p.signedIn(p.addPasskeyStart))
	mux.Handle("POST /passkeys", p.signedIn(p.addPasskey))
	mux.Handle("POST /passkeys/{id}/remove", p.signedIn(p.removePasskey))

	if cfg.Homepage {
		registerHome(mux, p)
	} else {
		mux.Handle("GET /{$}", p.signedIn(p.games))
	}
	mux.Handle("GET /link", p.signedIn(p.linkForm))
	mux.Handle("POST /link", p.signedIn(p.link))
	mux.Handle("GET /games/{id}", p.signedIn(p.game))
	mux.Handle("GET /games/{id}/upload", p.signedIn(p.uploadForm))
	mux.Handle("POST /games/{id}/upload", p.signedIn(p.upload))
	mux.Handle("POST /conflicts/{id}/resolve", p.signedIn(p.resolve))
	mux.Handle("POST /snapshots/{id}/restore", p.signedIn(p.restore))
	mux.Handle("POST /snapshots/{id}/pin", p.signedIn(p.pin))
	mux.Handle("GET /snapshots/{id}/download", p.signedIn(p.download))
	mux.Handle("GET /devices", p.signedIn(p.devices))
	mux.Handle("GET /devices/retroarch", p.signedIn(p.retroarchForm))
	mux.Handle("POST /devices/retroarch", p.signedIn(p.createRetroArch))
	mux.Handle("POST /devices/{id}/revoke", p.signedIn(p.revoke))
	mux.Handle("GET /devices/{id}/rename", p.signedIn(p.renameForm))
	mux.Handle("POST /devices/{id}/rename", p.signedIn(p.rename))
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

func (p *panel) games(w http.ResponseWriter, r *http.Request, a store.Account) {
	ctx := r.Context()
	lines, err := p.Store.Lines(ctx, a.ID)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	players, err := p.Store.Players(ctx, a.ID)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	// Games that need a choice go first, until it's made.
	slices.SortStableFunc(lines, func(x, y store.Line) int {
		return cmp.Compare(min(y.OpenConflicts, 1), min(x.OpenConflicts, 1))
	})
	p.render(w, r, gamesPage(lines, len(players) > 1))
}

func (p *panel) game(w http.ResponseWriter, r *http.Request, a store.Account) {
	id, err := pathID(r)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	ctx := r.Context()
	g := gameView{}
	if g.Line, err = p.Store.LineByID(ctx, a.ID, id); err != nil {
		p.fail(w, r, err)
		return
	}
	players, err := p.Store.Players(ctx, a.ID)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	g.Multi = len(players) > 1
	conflicts, err := p.Store.OpenConflicts(ctx, a.ID, id)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	if g.History, err = p.Store.History(ctx, a.ID, id); err != nil {
		p.fail(w, r, err)
		return
	}
	for _, c := range conflicts {
		ch, err := p.choice(ctx, a, g.Line, c)
		if err != nil {
			p.fail(w, r, err)
			return
		}
		g.Choices = append(g.Choices, ch)
	}
	nodes := make([]graphNode, len(g.History))
	for i, s := range g.History {
		nodes[i] = graphNode{ID: s.ID}
		if s.ParentID != nil {
			nodes[i].Parent = *s.ParentID
		}
		if s.MergeParentID != nil {
			nodes[i].MergeParent = *s.MergeParentID
		}
	}
	var headID int64
	if g.Line.Head != nil {
		headID = g.Line.Head.ID
	}
	g.Graph = layoutGraph(nodes, headID)
	// One width for every row, so the versions line up beside the graph.
	width := 0
	for _, row := range g.Graph {
		width = max(width, row.Width)
	}
	for i := range g.Graph {
		g.Graph[i].Width = width
	}
	g.Undo = p.undoBar(r, a, g.Line)
	if g.Formats, err = lineFormats(ctx, p.Store, a.ID, g.Line); err != nil {
		p.fail(w, r, err)
		return
	}
	p.render(w, r, gamePage(g))
}

// choice gathers what the choice box shows for one conflict: both sides,
// and how many files each changed since the version they share.
func (p *panel) choice(ctx context.Context, a store.Account, l store.Line, c store.Conflict) (choice, error) {
	ch := choice{ID: c.ID, Device: c.DeviceName, Branch: c.Branch}
	if l.Head == nil {
		return ch, nil
	}
	head, err := p.Store.Snapshot(ctx, a.ID, l.Head.ID)
	if err != nil {
		return ch, err
	}
	head.DeviceName, head.ProfileLabel = l.Head.DeviceName, l.Head.ProfileLabel
	ch.Head = head
	branch, err := p.Store.Snapshot(ctx, a.ID, c.Branch.ID)
	if err != nil {
		return ch, err
	}
	branch.DeviceName, branch.ProfileLabel = c.Branch.DeviceName, c.Branch.ProfileLabel
	ch.Branch = branch
	if branch.ParentID != nil {
		base, err := p.Store.Snapshot(ctx, a.ID, *branch.ParentID)
		if err != nil {
			return ch, err
		}
		ch.HeadDiff = changed(base.Manifest, head.Manifest)
		ch.BranchDiff = changed(base.Manifest, branch.Manifest)
	}
	return ch, nil
}

// changed says how many files differ between two versions.
func changed(from, to manifest.Manifest) string {
	before := map[string]string{}
	for _, e := range from.Entries() {
		before[e.Path] = e.SHA256
	}
	n := 0
	for _, e := range to.Entries() {
		if h, ok := before[e.Path]; !ok || h != e.SHA256 {
			n++
		}
		delete(before, e.Path)
	}
	n += len(before) // removed
	if n == 0 {
		return "no files changed"
	}
	return plural(n, "file", "files") + " changed"
}

// undoBar describes what the last change did, from the parameters the
// restore and choose handlers redirect with: ?did=…&undo=<version>.
func (p *panel) undoBar(r *http.Request, a store.Account, l store.Line) *undoBar {
	q := r.URL.Query()
	title, device := l.DisplayTitle(), q.Get("device")
	bar := &undoBar{}
	if id, err := strconv.ParseInt(q.Get("undo"), 10, 64); err == nil {
		if s, err := p.Store.Snapshot(r.Context(), a.ID, id); err == nil && s.LineID == l.ID {
			bar.UndoID = s.ID
		}
	}
	switch q.Get("did") {
	case "restored":
		// Undo goes back to the save that was current.
		bar.Message, bar.Then = title+" now uses an earlier version.", "undone"
	case "kept-current":
		// The current save stays; Undo takes the device's instead.
		bar.Message, bar.Then, bar.Device = "Kept the current save of "+title+".", "switched", device
	case "kept-device", "switched":
		// The device's save is current; Undo goes back to the other.
		bar.Message, bar.Then = title+" now uses the "+device+" save.", "undone"
	case "undone":
		return &undoBar{Message: title + " is back to the save it had before."}
	case "uploaded":
		bar.Message, bar.Then = title+" now uses the save you uploaded.", "undone"
		if name, ok := transfer.Names[q.Get("from")]; ok && q.Get("from") != "plain" {
			bar.Message = title + " now uses the save you uploaded, read as " + name + "."
		}
	case "same":
		return &undoBar{Message: "That's the save " + title + " already has."}
	default:
		return nil
	}
	if bar.UndoID == 0 {
		bar.Then = ""
	}
	return bar
}

func (p *panel) resolve(w http.ResponseWriter, r *http.Request, a store.Account) {
	id, err := pathID(r)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	ctx := r.Context()
	keepBranch := r.FormValue("keep") == "branch"
	// Find both sides before choosing, so the undo bar can offer the
	// one that wasn't kept.
	var other int64
	var device string
	if cs, err := p.Store.OpenConflicts(ctx, a.ID, 0); err == nil {
		for _, c := range cs {
			if c.ID != id {
				continue
			}
			device = c.DeviceName
			other = c.Branch.ID
			if keepBranch {
				if l, err := p.Store.LineByID(ctx, a.ID, c.LineID); err == nil && l.Head != nil {
					other = l.Head.ID
				}
			}
		}
	}
	snap, err := p.Store.ResolveConflict(ctx, a.ID, id, keepBranch)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	p.Log.Info("conflict resolved", "conflict", id, "keep", r.FormValue("keep"), "snapshot", snap.ID)
	q := url.Values{"did": {"kept-current"}, "undo": {strconv.FormatInt(other, 10)}, "device": {device}}
	if keepBranch {
		q.Set("did", "kept-device")
	}
	http.Redirect(w, r, fmt.Sprintf("/games/%d?%s", snap.LineID, q.Encode()), http.StatusSeeOther)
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
	q := url.Values{"did": {"restored"}}
	switch r.FormValue("then") {
	case "undone":
		q.Set("did", "undone")
	case "switched":
		// Undoing "keep the current save": the device's save is now
		// current, and Undo again goes back.
		q.Set("did", "switched")
		q.Set("device", r.FormValue("device"))
		if snap.ParentID != nil {
			q.Set("undo", strconv.FormatInt(*snap.ParentID, 10))
		}
	default:
		if snap.ParentID != nil {
			q.Set("undo", strconv.FormatInt(*snap.ParentID, 10))
		}
	}
	http.Redirect(w, r, fmt.Sprintf("/games/%d?%s", snap.LineID, q.Encode()), http.StatusSeeOther)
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
	http.Redirect(w, r, fmt.Sprintf("/games/%d", snap.LineID), http.StatusSeeOther)
}

// download streams a snapshot as a zip, laid out with account/ and device/
// folders. Useful for importing by hand with JKSV or SaveMii.
// lineFormats lists the download layouts for a game, made for the
// profiles bound to its player on linked devices.
func lineFormats(ctx context.Context, st *store.Store, accountID int64, l store.Line) ([]transfer.Format, error) {
	devices, err := st.Devices(ctx, accountID)
	if err != nil {
		return nil, err
	}
	var profiles []transfer.Profile
	for _, d := range devices {
		if d.Revoked {
			continue
		}
		ps, err := st.Profiles(ctx, accountID, d.ID)
		if err != nil {
			return nil, err
		}
		for _, pr := range ps {
			if pr.PlayerID != nil && *pr.PlayerID == l.PlayerID {
				profiles = append(profiles, transfer.Profile{LocalID: pr.LocalID, Label: pr.Label})
			}
		}
	}
	return transfer.Formats(l.GameID, profiles), nil
}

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
	if err := writeDownload(w, r, p.Blobs, p.Log, l, snap, r.URL.Query().Get("for")); errors.Is(err, errNoFormat) {
		p.fail(w, r, store.ErrNotFound)
	}
}

var errNoFormat = errors.New("server: no such download format")

// writeDownload sends a version as a zip, laid out in format (see
// transfer.Export). It returns errNoFormat, having written nothing, for a
// format the game doesn't have.
func writeDownload(w http.ResponseWriter, r *http.Request, blobs *blobstore.Store, log *slog.Logger, l store.Line, snap store.Snapshot, format string) error {
	layout, err := transfer.Export(format, l.GameID)
	if err != nil {
		return errNoFormat
	}
	// The name starts with the game id, so an upload of it to the wrong
	// game is caught (transfer.CheckName).
	name := fmt.Sprintf("%s-%s-%d", strings.ReplaceAll(l.GameID, ":", "-"), l.PlayerName, snap.ID)
	kind, _, _ := strings.Cut(format, ":")
	if suffix := map[string]string{"jksv": "-jksv", "yuzu": "-eden", "cemu": "-cemu", "retroarch": "-retroarch"}[kind]; suffix != "" {
		name += suffix
	}
	w.Header().Set("Content-Type", "application/zip")
	name = strings.NewReplacer("/", "-", "\\", "-").Replace(name)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name + ".zip"}))

	zw := zip.NewWriter(w)
	for _, e := range snap.Manifest.Entries() {
		for _, path := range layout(e.Path) {
			if err := copyBlob(blobs, zw, path, e.SHA256, snap.CreatedAt); err != nil {
				// Headers are gone; the best we can do is log and cut the
				// stream, which leaves the client with an invalid zip.
				log.Error("download", "snapshot", snap.ID, "path", e.Path, "error", err)
				return nil
			}
		}
	}
	return zw.Close()
}

func copyBlob(blobs *blobstore.Store, zw *zip.Writer, name, hash string, mod time.Time) error {
	f, _, err := blobs.Open(hash)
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

func (p *panel) base(r *http.Request) string {
	if p.BaseURL != "" {
		return p.BaseURL
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (p *panel) retroarchForm(w http.ResponseWriter, r *http.Request, a store.Account) {
	players, err := p.Store.Players(r.Context(), a.ID)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	var selected int64
	if len(players) > 0 {
		selected = players[0].ID
	}
	p.render(w, r, retroarchFormPage("", selected, players, ""))
}

func (p *panel) createRetroArch(w http.ResponseWriter, r *http.Request, a store.Account) {
	players, err := p.Store.Players(r.Context(), a.ID)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	name := r.FormValue("name")
	var playerID int64
	if v := r.FormValue("player"); v != "" {
		playerID, err = strconv.ParseInt(v, 10, 64)
		if err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			p.render(w, r, retroarchFormPage(name, 0, players, "Choose a player."))
			return
		}
	}
	dev, _, token, err := p.Store.CreateWebDAVDevice(r.Context(), a.ID, name, playerID)
	if errors.Is(err, store.ErrBadName) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		p.render(w, r, retroarchFormPage(name, playerID, players, "Use a name of up to 64 characters."))
		return
	}
	if err != nil {
		p.fail(w, r, err)
		return
	}
	p.Log.Info("retroarch webdav device created", "device", dev.ID, "name", dev.Name)
	w.Header().Set("Cache-Control", "no-store")
	p.render(w, r, retroarchCreatedPage(dev.Name, p.base(r)+webdavPrefix+"/", token))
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

func (p *panel) renameForm(w http.ResponseWriter, r *http.Request, a store.Account) {
	d, err := p.linkedDevice(r, a)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	p.render(w, r, renamePage(d, d.Name, ""))
}

func (p *panel) rename(w http.ResponseWriter, r *http.Request, a store.Account) {
	d, err := p.linkedDevice(r, a)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	name := r.FormValue("name")
	err = p.Store.RenameDevice(r.Context(), a.ID, d.ID, name)
	if errors.Is(err, store.ErrBadName) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		p.render(w, r, renamePage(d, name, "Use a name of up to 64 characters."))
		return
	}
	if err != nil {
		p.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/devices", http.StatusSeeOther)
}

// linkedDevice is the account's device in the path, if it's still linked.
func (p *panel) linkedDevice(r *http.Request, a store.Account) (store.Device, error) {
	id, err := pathID(r)
	if err != nil {
		return store.Device{}, err
	}
	devices, err := p.Store.Devices(r.Context(), a.ID)
	if err != nil {
		return store.Device{}, err
	}
	for _, d := range devices {
		if d.ID == id && !d.Revoked {
			return d, nil
		}
	}
	return store.Device{}, store.ErrNotFound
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
	_, err := p.Store.CreatePlayer(r.Context(), a.ID, r.FormValue("name"))
	if errors.Is(err, store.ErrBadName) {
		w.WriteHeader(http.StatusBadRequest)
		p.render(w, r, messagePage("Could not add player", "Use a name of up to 64 characters."))
		return
	}
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		p.render(w, r, messagePage("Could not add player", err.Error()))
		return
	}
	http.Redirect(w, r, "/devices", http.StatusSeeOther)
}

// Helpers used by the templates.

// size is a file size in the units people know from their phones.
func size(n int64) string {
	switch {
	case n < 1000:
		return fmt.Sprintf("%d bytes", n)
	case n < 1000*1000:
		return fmt.Sprintf("%.0f KB", float64(n)/1000)
	case n < 10*1000*1000:
		return fmt.Sprintf("%.1f MB", float64(n)/(1000*1000))
	default:
		return fmt.Sprintf("%.0f MB", float64(n)/(1000*1000))
	}
}

// sentFrom says where a version came from, in the panel's words.
func sentFrom(s store.Snapshot) string {
	switch {
	case s.Origin == store.OriginChoice:
		return "Chosen in the panel"
	case s.Origin == store.OriginRestore:
		return "Earlier version used again"
	case s.Origin == store.OriginUpload:
		return "Uploaded in the panel"
	case s.Origin == store.OriginAPI:
		return "Uploaded with an access token"
	case s.ProfileLabel != "":
		return s.DeviceName + " · " + s.ProfileLabel
	default:
		return s.DeviceName
	}
}

// scopeList says what a token can do: "Read saves, upload saves".
func scopeList(scopes []string) string {
	out := ""
	for i, sc := range scopes {
		w := scopeWords[sc]
		if i > 0 {
			out += ", " + strings.ToLower(w[:1]) + w[1:]
		} else {
			out = w
		}
	}
	return out
}

func providerName(id string) string {
	switch id {
	case "google":
		return "Google"
	case "github":
		return "GitHub"
	default:
		return id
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
