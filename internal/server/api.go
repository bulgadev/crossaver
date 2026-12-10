// Package server is the HTTP side: the device API under /api/v1 and the
// web panel.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/bulgadev/crossaver/internal/blobstore"
	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/protocol"
	"github.com/bulgadev/crossaver/internal/store"
	"github.com/bulgadev/crossaver/internal/syncrule"
)

// maxJSON bounds request bodies. A manifest at its entry limit with long
// paths is about 2 MiB.
const maxJSON = 4 << 20

// Pairings a client IP may start in pairingWindow. Starting one needs no
// account, so this is what stops anyone from filling the database.
const (
	pairingsPerIP = 20
	pairingWindow = 15 * time.Minute
)

// API serves the device protocol.
type API struct {
	Store      *store.Store
	Blobs      *blobstore.Store
	Log        *slog.Logger
	Version    string
	BaseURL    string // see Config.BaseURL
	Quota      int64  // see Config.AccountQuota
	TrustProxy bool   // see Config.TrustProxy

	pairings *rateLimiter
}

// Register adds the API routes to mux.
func (a *API) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/info", a.info)
	mux.HandleFunc("POST /api/v1/pair", a.pair)
	mux.HandleFunc("POST /api/v1/pair/poll", a.pairPoll)
	mux.Handle("PUT /api/v1/profiles", a.device(a.profiles))
	mux.Handle("POST /api/v1/sync", a.device(a.sync))
	mux.Handle("POST /api/v1/commit", a.device(a.commit))
	mux.Handle("POST /api/v1/ack", a.device(a.ack))
	mux.Handle("GET /api/v1/lines", a.device(a.lines))
	mux.Handle("HEAD /api/v1/blobs/{hash}", a.device(a.blobHead))
	mux.Handle("GET /api/v1/blobs/{hash}", a.device(a.blobGet))
	mux.Handle("PUT /api/v1/blobs/{hash}", a.device(a.blobPut))
}

// device authenticates the bearer token and checks the protocol version.
func (a *API) device(next func(http.ResponseWriter, *http.Request, store.Device)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if v := r.Header.Get(protocol.HeaderProtocol); v != "" && v != strconv.Itoa(protocol.Version) {
			a.fail(w, r, http.StatusBadRequest, protocol.ErrProtocol,
				fmt.Sprintf("server speaks protocol %d, client sent %s", protocol.Version, v))
			return
		}
		token, ok := bearer(r)
		if !ok {
			a.fail(w, r, http.StatusUnauthorized, protocol.ErrUnauthorized, "missing bearer token")
			return
		}
		dev, err := a.Store.DeviceByToken(r.Context(), token)
		if errors.Is(err, store.ErrNotFound) {
			a.fail(w, r, http.StatusUnauthorized, protocol.ErrUnauthorized, "unknown or revoked token")
			return
		}
		if err != nil {
			a.internal(w, r, err)
			return
		}
		next(w, r, dev)
	})
}

func bearer(r *http.Request) (string, bool) {
	const prefix = "Bearer "
	h := r.Header.Get("Authorization")
	if len(h) <= len(prefix) || h[:len(prefix)] != prefix {
		return "", false
	}
	return h[len(prefix):], true
}

func (a *API) info(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, protocol.Info{Server: "crossaver", Version: a.Version, Protocol: protocol.Version})
}

func (a *API) pair(w http.ResponseWriter, r *http.Request) {
	var req protocol.PairRequest
	if !a.decode(w, r, &req) {
		return
	}
	if len(req.Name) > 64 || len(req.Kind) > 16 {
		a.fail(w, r, http.StatusBadRequest, protocol.ErrBadRequest, "name or kind too long")
		return
	}
	if a.pairings != nil && !a.pairings.allow(rateKey(r, a.TrustProxy)) {
		a.fail(w, r, http.StatusTooManyRequests, protocol.ErrRateLimited, "too many pairings started; try again later")
		return
	}
	code, poll, expires, err := a.Store.StartPairing(r.Context(), req.Name, req.Kind)
	if errors.Is(err, store.ErrRateLimited) {
		a.fail(w, r, http.StatusTooManyRequests, protocol.ErrRateLimited, "too many pairings waiting; try again later")
		return
	}
	if err != nil {
		a.fail(w, r, http.StatusBadRequest, protocol.ErrBadRequest, err.Error())
		return
	}
	a.Log.Info("pairing started", "code", code, "name", req.Name, "kind", req.Kind)
	writeJSON(w, http.StatusOK, protocol.PairResponse{
		Code:       code,
		PollSecret: poll,
		ExpiresIn:  int(time.Until(expires).Seconds()),
		Interval:   3,
		LinkURL:    a.base(r) + "/link?code=" + url.QueryEscape(code),
	})
}

// base is the server's address for links handed to devices: the
// configured one, or the one the device used to get here. The device
// reached the server at that address, so a phone on the same network
// usually can too. Emails never use this fallback; see auth.go.
func (a *API) base(r *http.Request) string {
	if a.BaseURL != "" {
		return a.BaseURL
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (a *API) pairPoll(w http.ResponseWriter, r *http.Request) {
	var req protocol.PollRequest
	if !a.decode(w, r, &req) {
		return
	}
	dev, token, err := a.Store.PollPairing(r.Context(), req.PollSecret)
	switch {
	case errors.Is(err, store.ErrPairingPending):
		writeJSON(w, http.StatusOK, protocol.PollResponse{Status: "pending"})
	case errors.Is(err, store.ErrNotFound):
		a.fail(w, r, http.StatusNotFound, protocol.ErrNotFound, "pairing expired or already used")
	case err != nil:
		a.internal(w, r, err)
	default:
		a.Log.Info("device paired", "device", dev.ID, "name", dev.Name)
		writeJSON(w, http.StatusOK, protocol.PollResponse{Status: "approved", Token: token, DeviceID: dev.ID})
	}
}

func (a *API) profiles(w http.ResponseWriter, r *http.Request, dev store.Device) {
	var req protocol.ProfilesRequest
	if !a.decode(w, r, &req) {
		return
	}
	if len(req.Profiles) > 64 {
		a.fail(w, r, http.StatusBadRequest, protocol.ErrBadRequest, "too many profiles")
		return
	}
	players, err := a.Store.Players(r.Context(), dev.AccountID)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	names := map[int64]string{}
	for _, p := range players {
		names[p.ID] = p.Name
	}
	var resp protocol.ProfilesResponse
	for _, p := range req.Profiles {
		prof, err := a.Store.UpsertProfile(r.Context(), dev.ID, p.ID, p.Label)
		if err != nil {
			a.fail(w, r, http.StatusBadRequest, protocol.ErrBadRequest, err.Error())
			return
		}
		st := protocol.ProfileState{ID: prof.LocalID, Bound: prof.PlayerID != nil}
		if prof.PlayerID != nil {
			st.Player = names[*prof.PlayerID]
		}
		resp.Profiles = append(resp.Profiles, st)
	}
	writeJSON(w, http.StatusOK, resp)
}

// syncRequest decodes and validates a SyncRequest into the store's form.
func (a *API) syncRequest(w http.ResponseWriter, r *http.Request, dev store.Device) (store.SyncRequest, bool) {
	var req protocol.SyncRequest
	if !a.decode(w, r, &req) {
		return store.SyncRequest{}, false
	}
	local, err := manifest.New(req.Manifest)
	if err == nil {
		err = store.ValidateGameID(req.Game)
	}
	if err != nil {
		a.fail(w, r, http.StatusBadRequest, protocol.ErrBadRequest, err.Error())
		return store.SyncRequest{}, false
	}
	// A device reports a profile the first time it syncs with it, so a
	// client does not have to call /profiles first.
	prof, err := a.Store.UpsertProfile(r.Context(), dev.ID, req.Profile, "")
	if err != nil {
		a.fail(w, r, http.StatusBadRequest, protocol.ErrBadRequest, err.Error())
		return store.SyncRequest{}, false
	}
	return store.SyncRequest{
		ProfileID:   prof.ID,
		GameID:      req.Game,
		GameTitle:   req.Title,
		Local:       local,
		GameVersion: req.GameVersion,
	}, true
}

func (a *API) sync(w http.ResponseWriter, r *http.Request, dev store.Device) {
	req, ok := a.syncRequest(w, r, dev)
	if !ok {
		return
	}
	plan, err := a.Store.PlanSync(r.Context(), req)
	if errors.Is(err, store.ErrUnbound) {
		writeJSON(w, http.StatusOK, protocol.SyncResponse{Action: protocol.ActionUnbound})
		return
	}
	if err != nil {
		a.internal(w, r, err)
		return
	}
	resp := protocol.SyncResponse{Action: string(plan.Action), Line: plan.LineID}
	switch plan.Action {
	case syncrule.Push, syncrule.Conflict:
		resp.Missing, err = a.missing(r, dev, req.Local)
		if err != nil {
			a.internal(w, r, err)
			return
		}
	case syncrule.Pull:
		resp.Snapshot = wireSnapshot(plan.Head, true)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (a *API) commit(w http.ResponseWriter, r *http.Request, dev store.Device) {
	req, ok := a.syncRequest(w, r, dev)
	if !ok {
		return
	}
	if req.Local.Empty() {
		a.fail(w, r, http.StatusBadRequest, protocol.ErrBadRequest, "nothing to commit")
		return
	}
	missing, err := a.missing(r, dev, req.Local)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	if len(missing) > 0 {
		writeJSON(w, http.StatusConflict, protocol.Error{
			Code: protocol.ErrMissingBlobs, Message: "upload these blobs first", Missing: missing,
		})
		return
	}
	req.RequireBlobs = true
	res, err := a.Store.Commit(r.Context(), req)
	switch {
	case errors.Is(err, store.ErrUnbound):
		writeJSON(w, http.StatusOK, protocol.CommitResponse{Action: protocol.ActionUnbound})
		return
	case errors.Is(err, store.ErrMissingBlobs):
		missing, merr := a.missing(r, dev, req.Local)
		if merr != nil {
			a.internal(w, r, merr)
			return
		}
		writeJSON(w, http.StatusConflict, protocol.Error{
			Code: protocol.ErrMissingBlobs, Message: "upload these blobs first", Missing: missing,
		})
		return
	case errors.Is(err, store.ErrRetry):
		a.fail(w, r, http.StatusConflict, protocol.ErrRetry, "the line changed; sync again")
		return
	case err != nil:
		a.internal(w, r, err)
		return
	}
	if res.Snapshot != nil {
		a.Log.Info("snapshot stored", "device", dev.Name, "game", req.GameID,
			"action", res.Action, "snapshot", res.Snapshot.ID, "bytes", res.Snapshot.TotalSize)
	}
	writeJSON(w, http.StatusOK, protocol.CommitResponse{
		Action: string(res.Action), Snapshot: wireSnapshot(res.Snapshot, false),
	})
}

func (a *API) ack(w http.ResponseWriter, r *http.Request, dev store.Device) {
	var req protocol.AckRequest
	if !a.decode(w, r, &req) {
		return
	}
	prof, err := a.Store.UpsertProfile(r.Context(), dev.ID, req.Profile, "")
	if err != nil {
		a.fail(w, r, http.StatusBadRequest, protocol.ErrBadRequest, err.Error())
		return
	}
	err = a.Store.Ack(r.Context(), prof.ID, req.Line, req.Snapshot, req.ContentHash)
	switch {
	case errors.Is(err, store.ErrNotFound):
		a.fail(w, r, http.StatusNotFound, protocol.ErrNotFound, "no such snapshot on a line of this profile")
	case err != nil:
		a.fail(w, r, http.StatusBadRequest, protocol.ErrBadRequest, err.Error())
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (a *API) lines(w http.ResponseWriter, r *http.Request, dev store.Device) {
	prof, err := a.Store.UpsertProfile(r.Context(), dev.ID, r.URL.Query().Get("profile"), "")
	if err != nil {
		a.fail(w, r, http.StatusBadRequest, protocol.ErrBadRequest, err.Error())
		return
	}
	lines, err := a.Store.LinesForProfile(r.Context(), prof.ID)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	resp := protocol.LinesResponse{Lines: []protocol.LineInfo{}}
	for _, l := range lines {
		resp.Lines = append(resp.Lines, protocol.LineInfo{
			Game: l.GameID, Title: l.GameTitle, Head: wireSnapshot(l.Head, false),
		})
	}
	writeJSON(w, http.StatusOK, resp)
}

// blobHead and blobGet answer only for blobs the device's account has
// uploaded. Another account's blob looks the same as a missing one, so a
// hash says nothing about what other accounts store.
func (a *API) blobHead(w http.ResponseWriter, r *http.Request, dev store.Device) {
	ok, err := a.Store.OwnsBlob(r.Context(), dev.AccountID, r.PathValue("hash"))
	if err != nil {
		a.internal(w, r, err)
		return
	}
	if ok && a.Blobs.Has(r.PathValue("hash")) {
		w.WriteHeader(http.StatusOK)
		return
	}
	w.WriteHeader(http.StatusNotFound)
}

func (a *API) blobGet(w http.ResponseWriter, r *http.Request, dev store.Device) {
	hash := r.PathValue("hash")
	ok, err := a.Store.OwnsBlob(r.Context(), dev.AccountID, hash)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	if !ok {
		a.fail(w, r, http.StatusNotFound, protocol.ErrNotFound, "no such blob")
		return
	}
	f, _, err := a.Blobs.Open(hash)
	if errors.Is(err, blobstore.ErrNotFound) {
		a.fail(w, r, http.StatusNotFound, protocol.ErrNotFound, "no such blob")
		return
	}
	if err != nil {
		a.internal(w, r, err)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("ETag", `"`+hash+`"`)
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeContent(w, r, "", time.Time{}, f)
}

// blobPut always reads the whole body and checks its hash, even when the
// blob is already on disk from another account. That check is what earns
// the account read access.
func (a *API) blobPut(w http.ResponseWriter, r *http.Request, dev store.Device) {
	hash := r.PathValue("hash")
	if !manifest.IsHash(hash) {
		a.fail(w, r, http.StatusBadRequest, protocol.ErrBadRequest, "bad hash")
		return
	}
	owned, err := a.Store.OwnsBlob(r.Context(), dev.AccountID, hash)
	if err == nil && !owned {
		err = storageFull(r.Context(), a.Store, dev.AccountID, a.Quota)
	}
	var size int64
	if err == nil {
		size, err = a.Blobs.Put(hash, r.Body, manifest.MaxFileSize)
	}
	if err == nil {
		err = a.Store.ClaimBlob(r.Context(), dev.AccountID, hash, size, a.Quota)
	}
	switch {
	case errors.Is(err, blobstore.ErrHashMismatch):
		a.fail(w, r, http.StatusBadRequest, protocol.ErrBadRequest, "content does not match hash")
	case errors.Is(err, blobstore.ErrTooLarge):
		a.fail(w, r, http.StatusRequestEntityTooLarge, protocol.ErrTooLarge, "blob too large")
	case errors.Is(err, store.ErrQuotaExceeded):
		a.fail(w, r, http.StatusRequestEntityTooLarge, protocol.ErrTooLarge, "the account's storage is full")
	case err != nil:
		a.internal(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// storageFull returns store.ErrQuotaExceeded when an account has already
// used all of quota (0 is no limit). Uploads check it before reading
// their body, so a full account's uploads cost no disk; the claim after
// the upload has the final say.
func storageFull(ctx context.Context, st *store.Store, accountID, quota int64) error {
	if quota <= 0 {
		return nil
	}
	used, err := st.StorageUsed(ctx, accountID)
	if err == nil && used >= quota {
		err = store.ErrQuotaExceeded
	}
	return err
}

// missing returns the distinct blob hashes in m that the device's account
// hasn't uploaded.
func (a *API) missing(r *http.Request, dev store.Device, m manifest.Manifest) ([]string, error) {
	hashes := make([]string, 0, len(m.Entries()))
	for _, e := range m.Entries() {
		hashes = append(hashes, e.SHA256)
	}
	return a.Store.MissingBlobs(r.Context(), dev.AccountID, hashes)
}

func wireSnapshot(s *store.Snapshot, withManifest bool) *protocol.Snapshot {
	if s == nil {
		return nil
	}
	out := &protocol.Snapshot{
		ID:          s.ID,
		ContentHash: s.ContentHash,
		GameVersion: s.GameVersion,
		CreatedAt:   s.CreatedAt.Unix(),
	}
	if withManifest {
		out.Manifest = s.Manifest.Entries()
	}
	return out
}

func (a *API) decode(w http.ResponseWriter, r *http.Request, v any) bool {
	// Unknown fields are ignored, so newer clients can add optional fields
	// without breaking older servers.
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSON)).Decode(v); err != nil {
		a.fail(w, r, http.StatusBadRequest, protocol.ErrBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	return true
}

func (a *API) fail(w http.ResponseWriter, r *http.Request, status int, code, msg string) {
	if status >= 500 {
		a.Log.Error("request failed", "path", r.URL.Path, "error", msg)
	}
	writeJSON(w, status, protocol.Error{Code: code, Message: msg})
}

func (a *API) internal(w http.ResponseWriter, r *http.Request, err error) {
	a.Log.Error("internal error", "path", r.URL.Path, "error", err)
	writeJSON(w, http.StatusInternalServerError, protocol.Error{Code: protocol.ErrInternal, Message: "internal error"})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
