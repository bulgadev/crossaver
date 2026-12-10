package server

import (
	"context"
	_ "embed"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bulgadev/crossaver/internal/blobstore"
	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/store"
	"github.com/bulgadev/crossaver/internal/transfer"
)

// Public serves the public API under /api/public/v1: games, versions,
// downloads and uploads for people's own programs, authenticated with
// access tokens. docs/public-api.md describes it, and openapi.yaml is its
// reference.
type Public struct {
	Store *store.Store
	Blobs *blobstore.Store
	Log   *slog.Logger
	Quota int64 // see Config.AccountQuota
}

//go:embed openapi.yaml
var openAPI []byte

const publicPrefix = "/api/public/v1"

type publicRoute struct {
	pattern string // method and path under publicPrefix
	scope   string
	handle  func(http.ResponseWriter, *http.Request, store.AccessToken)
}

// routes is every endpoint that takes a token. openapi.yaml documents
// each; TestOpenAPICoversRoutes checks it.
func (p *Public) routes() []publicRoute {
	return []publicRoute{
		{"GET /games", store.ScopeSavesRead, p.games},
		{"GET /games/{id}", store.ScopeSavesRead, p.game},
		{"GET /games/{id}/snapshots", store.ScopeSavesRead, p.snapshots},
		{"POST /games/{id}/upload", store.ScopeSavesWrite, p.upload},
		{"GET /snapshots/{id}", store.ScopeSavesRead, p.snapshot},
		{"GET /snapshots/{id}/download", store.ScopeSavesRead, p.download},
		{"GET /devices", store.ScopeDevicesRead, p.devices},
	}
}

// Register adds the public API's routes to mux.
func (p *Public) Register(mux *http.ServeMux) {
	for _, rt := range p.routes() {
		method, path, _ := strings.Cut(rt.pattern, " ")
		mux.Handle(method+" "+publicPrefix+path, cors(p.token(rt.scope, rt.handle)))
	}
	mux.Handle("GET "+publicPrefix+"/openapi.yaml", cors(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		w.Write(openAPI)
	})))
	mux.Handle("OPTIONS "+publicPrefix+"/", cors(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})))
}

// cors lets web apps on other sites call the API. That's safe because the
// API reads no cookies: a request carries its own token or nothing.
func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
		h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		h.Set("Access-Control-Expose-Headers", "Content-Disposition")
		h.Set("Access-Control-Max-Age", "86400")
		next.ServeHTTP(w, r)
	})
}

// Error codes of the public API.
const (
	codeUnauthorized = "unauthorized"       // no token, or not a live one
	codeScope        = "insufficient_scope" // the token lacks the scope
	codeNotFound     = "not_found"
	codeBadRequest   = "bad_request"
	codeNotCurrent   = "not_current" // the upload's base isn't the current version
	codeBadUpload    = "bad_upload"  // the upload isn't a save for this game
	codeTooLarge     = "too_large"   // the account's storage is full
	codeInternal     = "internal"
)

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Scope   string `json:"scope,omitempty"`   // for insufficient_scope
	Current *int64 `json:"current,omitempty"` // for not_current
}

func (p *Public) fail(w http.ResponseWriter, r *http.Request, status int, e apiError) {
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer realm="crossaver"`)
	}
	writeJSON(w, status, e)
}

func (p *Public) failStore(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		p.fail(w, r, http.StatusNotFound, apiError{Code: codeNotFound, Message: "no such game, version or device"})
		return
	}
	p.Log.Error("public api", "path", r.URL.Path, "error", err)
	p.fail(w, r, http.StatusInternalServerError, apiError{Code: codeInternal, Message: "internal error"})
}

// token authenticates the request's access token and checks its scope.
func (p *Public) token(scope string, next func(http.ResponseWriter, *http.Request, store.AccessToken)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secret, ok := bearer(r)
		if !ok {
			p.fail(w, r, http.StatusUnauthorized, apiError{Code: codeUnauthorized, Message: "missing bearer token"})
			return
		}
		t, err := p.Store.AccessTokenBySecret(r.Context(), secret)
		if errors.Is(err, store.ErrNotFound) {
			p.fail(w, r, http.StatusUnauthorized, apiError{Code: codeUnauthorized, Message: "unknown, deleted or expired token"})
			return
		}
		if err != nil {
			p.failStore(w, r, err)
			return
		}
		if !t.Has(scope) {
			p.fail(w, r, http.StatusForbidden, apiError{Code: codeScope, Message: "the token lacks " + scope, Scope: scope})
			return
		}
		next(w, r, t)
	})
}

// The API's JSON. Field names are documented in openapi.yaml.

type apiGame struct {
	ID          int64       `json:"id"`
	Game        string      `json:"game"`
	Title       string      `json:"title"`
	Player      string      `json:"player"`
	Current     *int64      `json:"current_snapshot"`
	Snapshots   int         `json:"snapshots"`
	NeedsChoice bool        `json:"needs_choice"`
	Formats     []apiFormat `json:"formats"`
}

type apiFormat struct {
	Format string `json:"format"`
	Name   string `json:"name"`
}

type apiSnapshot struct {
	ID          int64     `json:"id"`
	Game        int64     `json:"game"`
	Parent      *int64    `json:"parent"`
	MergeParent *int64    `json:"merge_parent"`
	CreatedAt   time.Time `json:"created_at"`
	Origin      string    `json:"origin"`
	Device      string    `json:"device,omitempty"`
	Profile     string    `json:"profile,omitempty"`
	GameVersion string    `json:"game_version,omitempty"`
	Files       int       `json:"files"`
	Size        int64     `json:"size"`
	ContentHash string    `json:"content_hash"`
	Current     bool      `json:"current"`
	Pinned      bool      `json:"pinned"`
}

type apiDevice struct {
	ID         int64        `json:"id"`
	Name       string       `json:"name"`
	Kind       string       `json:"kind"`
	LastSeenAt *time.Time   `json:"last_seen_at"`
	Linked     bool         `json:"linked"`
	Profiles   []apiProfile `json:"profiles"`
}

type apiProfile struct {
	ID     string  `json:"id"`
	Label  string  `json:"label"`
	Player *string `json:"player"`
}

func (p *Public) gameJSON(ctx context.Context, accountID int64, l store.Line) (apiGame, error) {
	g := apiGame{ID: l.ID, Game: l.GameID, Title: l.DisplayTitle(), Player: l.PlayerName,
		Snapshots: l.Snapshots, NeedsChoice: l.OpenConflicts > 0, Formats: []apiFormat{{"", "crossaver"}}}
	if l.Head != nil {
		g.Current = &l.Head.ID
	}
	formats, err := lineFormats(ctx, p.Store, accountID, l)
	if err != nil {
		return apiGame{}, err
	}
	for _, f := range formats {
		g.Formats = append(g.Formats, apiFormat{f.Key, f.Name})
	}
	return g, nil
}

func snapshotJSON(s store.Snapshot, head *store.Snapshot) apiSnapshot {
	return apiSnapshot{
		ID: s.ID, Game: s.LineID, Parent: s.ParentID, MergeParent: s.MergeParentID,
		CreatedAt: s.CreatedAt.UTC(), Origin: s.Origin, Device: s.DeviceName, Profile: s.ProfileLabel,
		GameVersion: s.GameVersion, Files: s.FileCount, Size: s.TotalSize, ContentHash: s.ContentHash,
		Current: head != nil && head.ID == s.ID, Pinned: s.Pinned,
	}
}

func (p *Public) games(w http.ResponseWriter, r *http.Request, t store.AccessToken) {
	lines, err := p.Store.Lines(r.Context(), t.AccountID)
	if err != nil {
		p.failStore(w, r, err)
		return
	}
	out := []apiGame{}
	for _, l := range lines {
		g, err := p.gameJSON(r.Context(), t.AccountID, l)
		if err != nil {
			p.failStore(w, r, err)
			return
		}
		out = append(out, g)
	}
	writeJSON(w, http.StatusOK, map[string]any{"games": out})
}

func (p *Public) line(r *http.Request, t store.AccessToken) (store.Line, error) {
	id, err := pathID(r)
	if err != nil {
		return store.Line{}, err
	}
	return p.Store.LineByID(r.Context(), t.AccountID, id)
}

func (p *Public) game(w http.ResponseWriter, r *http.Request, t store.AccessToken) {
	l, err := p.line(r, t)
	if err != nil {
		p.failStore(w, r, err)
		return
	}
	g, err := p.gameJSON(r.Context(), t.AccountID, l)
	if err != nil {
		p.failStore(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

func (p *Public) snapshots(w http.ResponseWriter, r *http.Request, t store.AccessToken) {
	l, err := p.line(r, t)
	if err != nil {
		p.failStore(w, r, err)
		return
	}
	history, err := p.Store.History(r.Context(), t.AccountID, l.ID)
	if err != nil {
		p.failStore(w, r, err)
		return
	}
	out := make([]apiSnapshot, len(history))
	for i, s := range history {
		out[i] = snapshotJSON(s, l.Head)
	}
	writeJSON(w, http.StatusOK, map[string]any{"snapshots": out})
}

// snapshotAndLine loads the version in the path and its game.
func (p *Public) snapshotAndLine(r *http.Request, t store.AccessToken) (store.Snapshot, store.Line, error) {
	id, err := pathID(r)
	if err != nil {
		return store.Snapshot{}, store.Line{}, err
	}
	snap, err := p.Store.Snapshot(r.Context(), t.AccountID, id)
	if err != nil {
		return store.Snapshot{}, store.Line{}, err
	}
	l, err := p.Store.LineByID(r.Context(), t.AccountID, snap.LineID)
	return snap, l, err
}

func (p *Public) snapshot(w http.ResponseWriter, r *http.Request, t store.AccessToken) {
	snap, l, err := p.snapshotAndLine(r, t)
	if err != nil {
		p.failStore(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, snapshotJSON(snap, l.Head))
}

func (p *Public) download(w http.ResponseWriter, r *http.Request, t store.AccessToken) {
	snap, l, err := p.snapshotAndLine(r, t)
	if err != nil {
		p.failStore(w, r, err)
		return
	}
	format := r.URL.Query().Get("format")
	if err := writeDownload(w, r, p.Blobs, p.Log, l, snap, format); errors.Is(err, errNoFormat) {
		p.fail(w, r, http.StatusBadRequest, apiError{Code: codeBadRequest,
			Message: "no format " + strconv.Quote(format) + " for this game; see the game's formats"})
	}
}

// upload makes a zip the game's current save, if base is still the
// current version. The zip can be in any layout the panel's upload
// recognises.
func (p *Public) upload(w http.ResponseWriter, r *http.Request, t store.AccessToken) {
	l, err := p.line(r, t)
	if err != nil {
		p.failStore(w, r, err)
		return
	}
	base, err := strconv.ParseInt(r.URL.Query().Get("base"), 10, 64)
	if err != nil {
		p.fail(w, r, http.StatusBadRequest, apiError{Code: codeBadRequest,
			Message: "base is required: the id of the version this save was made from, usually the game's current_snapshot"})
		return
	}
	// Checked before reading the body, so a stale upload costs nothing.
	if l.Head == nil || l.Head.ID != base {
		p.notCurrent(w, r, l)
		return
	}
	var current manifest.Manifest
	if head, err := p.Store.Snapshot(r.Context(), t.AccountID, l.Head.ID); err == nil {
		current = head.Manifest
	}
	err = storageFull(r.Context(), p.Store, t.AccountID, p.Quota)
	var files []transfer.File
	if err == nil {
		files, err = receiveZip(w, r, p.Blobs)
	}
	var res transfer.Result
	if err == nil {
		res, err = transfer.Detect(l.GameID, current, files)
	}
	if err == nil {
		err = p.Store.ClaimBlobs(r.Context(), t.AccountID, p.Quota, res.Manifest.Entries()...)
	}
	if err != nil {
		var problem transfer.Problem
		switch {
		case errors.As(err, &problem) || errors.Is(err, transfer.ErrOtherGame):
			p.fail(w, r, http.StatusUnprocessableEntity, apiError{Code: codeBadUpload, Message: err.Error()})
		case errors.Is(err, store.ErrQuotaExceeded):
			p.fail(w, r, http.StatusRequestEntityTooLarge, apiError{Code: codeTooLarge, Message: "the account's storage is full"})
		default:
			p.failStore(w, r, err)
		}
		return
	}
	snap, changed, err := p.Store.Upload(r.Context(), t.AccountID, l.ID, res.Manifest, store.OriginAPI, &base)
	if errors.Is(err, store.ErrNotCurrent) {
		// Someone else got there while the body was coming in.
		if l, err = p.Store.LineByID(r.Context(), t.AccountID, l.ID); err == nil {
			p.notCurrent(w, r, l)
			return
		}
	}
	if err != nil {
		p.failStore(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"changed":  changed,
		"layout":   res.Kind,
		"snapshot": snapshotJSON(snap, &snap),
	})
}

func (p *Public) notCurrent(w http.ResponseWriter, r *http.Request, l store.Line) {
	e := apiError{Code: codeNotCurrent, Message: "base isn't the current version; download the current one and upload again from it"}
	if l.Head != nil {
		e.Current = &l.Head.ID
	}
	p.fail(w, r, http.StatusConflict, e)
}

func (p *Public) devices(w http.ResponseWriter, r *http.Request, t store.AccessToken) {
	ctx := r.Context()
	devices, err := p.Store.Devices(ctx, t.AccountID)
	if err != nil {
		p.failStore(w, r, err)
		return
	}
	players, err := p.Store.Players(ctx, t.AccountID)
	if err != nil {
		p.failStore(w, r, err)
		return
	}
	names := map[int64]string{}
	for _, pl := range players {
		names[pl.ID] = pl.Name
	}
	out := []apiDevice{}
	for _, d := range devices {
		dev := apiDevice{ID: d.ID, Name: d.Name, Kind: d.Kind, Linked: !d.Revoked, Profiles: []apiProfile{}}
		if d.LastSeenAt != nil {
			seen := d.LastSeenAt.UTC()
			dev.LastSeenAt = &seen
		}
		profiles, err := p.Store.Profiles(ctx, t.AccountID, d.ID)
		if err != nil {
			p.failStore(w, r, err)
			return
		}
		for _, pr := range profiles {
			ap := apiProfile{ID: pr.LocalID, Label: pr.Label}
			if pr.PlayerID != nil {
				name := names[*pr.PlayerID]
				ap.Player = &name
			}
			dev.Profiles = append(dev.Profiles, ap)
		}
		out = append(out, dev)
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": out})
}
