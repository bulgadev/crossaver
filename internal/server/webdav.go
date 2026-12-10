package server

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bulgadev/crossaver/internal/blobstore"
	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/retroarch"
	"github.com/bulgadev/crossaver/internal/store"
)

const webdavPrefix = "/webdav/retroarch"

// WebDAV serves RetroArch's built-in Cloud Sync WebDAV driver
// (network/cloud_sync/webdav.c and tasks/task_cloudsync.c).
//
// Saves under saves/ are stored as ordinary crossaver lines (retroarch:<id>)
// with full snapshot history, rollback, and PC agent interoperability. Other
// RetroArch Cloud Sync files (states/, config/, thumbnails/, system/) are
// stored per player in webdav_files backed by the same blob store so
// RetroArch's 3-way manifest sync works smoothly regardless of which toggles
// the user enabled.
type WebDAV struct {
	Store *store.Store
	Blobs *blobstore.Store
	Log   *slog.Logger
	Quota int64 // see Config.AccountQuota
}

// Register mounts the RetroArch WebDAV endpoint on mux.
func (d *WebDAV) Register(mux *http.ServeMux) {
	mux.Handle(webdavPrefix, d)
	mux.Handle(webdavPrefix+"/", d)
}

func (d *WebDAV) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	dev, prof, ok := d.authenticate(w, r)
	if !ok {
		return
	}
	playerID := *prof.PlayerID

	rel, isDir, ok := parseWebDAVPath(r.URL.Path)
	if !ok {
		http.Error(w, "invalid path", http.StatusBadRequest)
		return
	}

	switch r.Method {
	case http.MethodOptions:
		w.Header().Set("DAV", "1")
		w.Header().Set("Allow", "OPTIONS, GET, HEAD, PUT, DELETE, MKCOL, COPY, MOVE, PROPFIND")
		w.Header().Set("Content-Length", "0")
		w.WriteHeader(http.StatusOK)

	case "MKCOL":
		w.Header().Set("Content-Length", "0")
		w.WriteHeader(http.StatusCreated)

	case http.MethodGet, http.MethodHead:
		d.handleGet(w, r, prof, playerID, rel, isDir)

	case http.MethodPut:
		if rel == "" || isDir {
			http.Error(w, "cannot PUT a collection", http.StatusMethodNotAllowed)
			return
		}
		d.handlePut(w, r, dev, prof, playerID, rel)

	case http.MethodDelete:
		d.handleDelete(w, r, prof, playerID, rel)

	case "COPY":
		d.handleCopy(w, r, playerID, rel)

	case "MOVE":
		// RetroArch sends MOVE to deleted/<path>-<ts> when cloud_sync_destructive
		// is off. Treat it as a delete of the source path; crossaver already keeps
		// save history as immutable snapshots.
		d.handleDelete(w, r, prof, playerID, rel)

	case "PROPFIND":
		d.handlePropfind(w, r, playerID, rel)

	default:
		w.Header().Set("Allow", "OPTIONS, GET, HEAD, PUT, DELETE, MKCOL, COPY, MOVE, PROPFIND")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (d *WebDAV) authenticate(w http.ResponseWriter, r *http.Request) (store.Device, store.Profile, bool) {
	token := webdavToken(r)
	if token == "" {
		w.Header().Set("WWW-Authenticate", `Basic realm="crossaver"`)
		http.Error(w, "authentication required", http.StatusUnauthorized)
		return store.Device{}, store.Profile{}, false
	}
	dev, err := d.Store.DeviceByToken(r.Context(), token)
	if errors.Is(err, store.ErrNotFound) {
		w.Header().Set("WWW-Authenticate", `Basic realm="crossaver"`)
		http.Error(w, "invalid or revoked credentials", http.StatusUnauthorized)
		return store.Device{}, store.Profile{}, false
	}
	if err != nil {
		d.Log.Error("webdav auth", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return store.Device{}, store.Profile{}, false
	}
	if dev.Kind != "retroarch" {
		http.Error(w, "device token is not for RetroArch WebDAV", http.StatusForbidden)
		return store.Device{}, store.Profile{}, false
	}
	prof, err := d.Store.WebDAVProfile(r.Context(), dev.ID)
	if errors.Is(err, store.ErrUnbound) {
		http.Error(w, "RetroArch profile is not bound to a player in the crossaver panel", http.StatusForbidden)
		return store.Device{}, store.Profile{}, false
	}
	if err != nil {
		d.Log.Error("webdav profile", "device", dev.ID, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return store.Device{}, store.Profile{}, false
	}
	return dev, prof, true
}

func webdavToken(r *http.Request) string {
	if user, pass, ok := r.BasicAuth(); ok {
		if pass != "" {
			return pass
		}
		if strings.HasPrefix(user, "cxd_") {
			return user
		}
	}
	if tok, ok := bearer(r); ok {
		return tok
	}
	return ""
}

// parseWebDAVPath extracts the relative path beneath /webdav/retroarch/.
func parseWebDAVPath(urlPath string) (rel string, isDir bool, ok bool) {
	rest, cut := strings.CutPrefix(urlPath, webdavPrefix)
	if !cut {
		return "", false, false
	}
	if rest == "" || rest == "/" {
		return "", true, true
	}
	if !strings.HasPrefix(rest, "/") {
		return "", false, false
	}
	isDir = strings.HasSuffix(rest, "/")
	rest = strings.Trim(rest, "/")
	if rest == "" {
		return "", true, true
	}
	if !utf8.ValidString(rest) {
		return "", false, false
	}
	for _, r := range rest {
		if r < 0x20 || r == 0x7f || r == '\\' {
			return "", false, false
		}
	}
	for _, seg := range strings.Split(rest, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", false, false
		}
	}
	return rest, isDir, true
}

type retroarchManifestEntry struct {
	Path string `json:"path"`
	Hash string `json:"hash"`
}

type webdavResource struct {
	Path    string
	SHA256  string
	MD5     string
	Size    int64
	ModTime time.Time

	// For a save: its game and the snapshot it's from.
	Game     string
	Snapshot int64
}

func (d *WebDAV) blobMD5(ctx context.Context, sha256Hash string) (string, error) {
	if sum, err := d.Store.BlobMD5(ctx, sha256Hash); err == nil {
		return sum, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return "", err
	}
	f, _, err := d.Blobs.Open(sha256Hash)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := md5.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if err := d.Store.SetBlobMD5(ctx, sha256Hash, sum); err != nil {
		d.Log.Warn("webdav cache md5", "hash", sha256Hash, "error", err)
	}
	return sum, nil
}

// listResources gathers every file currently exposed under /webdav/retroarch/
// for playerID: saves/<relpath> from retroarch: game lines plus non-save files
// from webdav_files.
func (d *WebDAV) listResources(ctx context.Context, playerID int64) ([]webdavResource, error) {
	lines, err := d.Store.RetroArchLines(ctx, playerID)
	if err != nil {
		return nil, err
	}
	var out []webdavResource
	seen := map[string]bool{}
	for _, l := range lines {
		for _, e := range l.Head.Manifest.Entries() {
			saveRel, ok := strings.CutPrefix(e.Path, manifest.AreaAccount+"/")
			if !ok {
				continue
			}
			md5Hex, err := d.blobMD5(ctx, e.SHA256)
			if err != nil {
				return nil, err
			}
			p := "saves/" + saveRel
			seen[strings.ToLower(p)] = true
			out = append(out, webdavResource{
				Path:    p,
				SHA256:  e.SHA256,
				MD5:     md5Hex,
				Size:    e.Size,
				ModTime: l.Head.CreatedAt,
			})
		}
	}
	files, err := d.Store.WebDAVFiles(ctx, playerID)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		if seen[strings.ToLower(f.Path)] {
			continue
		}
		out = append(out, webdavResource{
			Path:    f.Path,
			SHA256:  f.SHA256,
			MD5:     f.MD5,
			Size:    f.Size,
			ModTime: f.UpdatedAt,
		})
	}
	slices.SortFunc(out, func(a, b webdavResource) int {
		if c := strings.Compare(strings.ToLower(a.Path), strings.ToLower(b.Path)); c != 0 {
			return c
		}
		return strings.Compare(a.Path, b.Path)
	})
	return out, nil
}

func (d *WebDAV) buildManifestJSON(ctx context.Context, playerID int64) ([]byte, time.Time, bool, error) {
	res, err := d.listResources(ctx, playerID)
	if err != nil {
		return nil, time.Time{}, false, err
	}
	if len(res) == 0 {
		return nil, time.Time{}, false, nil
	}
	entries := make([]retroarchManifestEntry, len(res))
	var latest time.Time
	for i, r := range res {
		entries[i] = retroarchManifestEntry{Path: r.Path, Hash: r.MD5}
		if r.ModTime.After(latest) {
			latest = r.ModTime
		}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(entries); err != nil {
		return nil, time.Time{}, false, err
	}
	return buf.Bytes(), latest, true, nil
}

func (d *WebDAV) lookupFile(ctx context.Context, playerID int64, rel string) (webdavResource, bool, error) {
	if saveRel, ok := strings.CutPrefix(rel, "saves/"); ok {
		if info, ok := retroarch.ParseSavePath(saveRel); ok {
			head, err := d.Store.RetroArchHead(ctx, playerID, info.GameID)
			if err == nil {
				for _, e := range head.Manifest.Entries() {
					if strings.EqualFold(e.Path, info.ManifestPath) {
						md5Hex, err := d.blobMD5(ctx, e.SHA256)
						if err != nil {
							return webdavResource{}, false, err
						}
						return webdavResource{
							Path:     rel,
							SHA256:   e.SHA256,
							MD5:      md5Hex,
							Size:     e.Size,
							ModTime:  head.CreatedAt,
							Game:     info.GameID,
							Snapshot: head.ID,
						}, true, nil
					}
				}
			} else if !errors.Is(err, store.ErrNotFound) {
				return webdavResource{}, false, err
			}
		}
	}
	wf, err := d.Store.WebDAVFile(ctx, playerID, rel)
	if errors.Is(err, store.ErrNotFound) {
		return webdavResource{}, false, nil
	}
	if err != nil {
		return webdavResource{}, false, err
	}
	return webdavResource{
		Path:    wf.Path,
		SHA256:  wf.SHA256,
		MD5:     wf.MD5,
		Size:    wf.Size,
		ModTime: wf.UpdatedAt,
	}, true, nil
}

func (d *WebDAV) handleGet(w http.ResponseWriter, r *http.Request, prof store.Profile, playerID int64, rel string, isDir bool) {
	ctx := r.Context()
	if rel == "manifest.server" {
		body, mod, ok, err := d.buildManifestJSON(ctx, playerID)
		if err != nil {
			d.Log.Error("webdav manifest", "error", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		sum := md5.Sum(body)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:])+`"`)
		if !mod.IsZero() {
			w.Header().Set("Last-Modified", mod.UTC().Format(http.TimeFormat))
		}
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(body)
		}
		return
	}
	if rel == "" || isDir {
		http.NotFound(w, r)
		return
	}
	res, ok, err := d.lookupFile(ctx, playerID, rel)
	if err != nil {
		d.Log.Error("webdav lookup", "path", rel, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	f, sz, err := d.Blobs.Open(res.SHA256)
	if errors.Is(err, blobstore.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		d.Log.Error("webdav open blob", "hash", res.SHA256, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	defer f.Close()

	// RetroArch checks net_http_body_is_framed(), so always send an explicit
	// Content-Length.
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(sz, 10))
	if res.MD5 != "" {
		w.Header().Set("ETag", `"`+res.MD5+`"`)
	}
	if !res.ModTime.IsZero() {
		w.Header().Set("Last-Modified", res.ModTime.UTC().Format(http.TimeFormat))
	}
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodGet {
		return
	}
	if _, err := io.Copy(w, f); err != nil || res.Snapshot == 0 {
		return
	}
	// RetroArch now holds this version, so its next upload of the save
	// is built on it rather than on what it had before.
	if err := d.Store.AckRetroArchRead(ctx, prof.ID, res.Game, res.Snapshot); err != nil {
		d.Log.Warn("webdav ack read", "path", rel, "error", err)
	}
}

func (d *WebDAV) handlePut(w http.ResponseWriter, r *http.Request, dev store.Device, prof store.Profile, playerID int64, rel string) {
	ctx := r.Context()
	// manifest.server is synthesized dynamically from crossaver's database, and
	// deleted/ backups are redundant with crossaver's immutable snapshot history.
	if rel == "manifest.server" || strings.HasPrefix(rel, "deleted/") {
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 16<<20))
		w.Header().Set("Content-Length", "0")
		w.WriteHeader(http.StatusNoContent)
		return
	}

	md5h := md5.New()
	var sha256Hash string
	var size int64
	err := storageFull(ctx, d.Store, dev.AccountID, d.Quota)
	if err == nil {
		sha256Hash, size, err = d.Blobs.Add(io.TeeReader(r.Body, md5h), manifest.MaxFileSize)
	}
	if err == nil {
		err = d.Store.ClaimBlob(ctx, dev.AccountID, sha256Hash, size, d.Quota)
	}
	if !d.putOK(w, rel, err) {
		return
	}
	md5Hex := hex.EncodeToString(md5h.Sum(nil))
	if err := d.Store.SetBlobMD5(ctx, sha256Hash, md5Hex); err != nil {
		d.Log.Warn("webdav cache md5", "error", err)
	}

	if saveRel, ok := strings.CutPrefix(rel, "saves/"); ok {
		if info, ok := retroarch.ParseSavePath(saveRel); ok {
			snap, changed, err := d.Store.PutRetroArchSave(ctx, prof.ID, info.GameID, info.Title, manifest.Entry{
				Path:   info.ManifestPath,
				Size:   size,
				SHA256: sha256Hash,
			})
			if !d.putOK(w, rel, err) {
				return
			}
			if changed {
				d.Log.Info("retroarch webdav save stored", "device", dev.Name, "game", info.GameID,
					"title", info.Title, "snapshot", snap.ID, "bytes", snap.TotalSize)
			}
			w.Header().Set("ETag", `"`+md5Hex+`"`)
			w.Header().Set("Content-Length", "0")
			w.WriteHeader(http.StatusCreated)
			return
		}
	}

	err = d.Store.UpsertWebDAVFile(ctx, playerID, rel, sha256Hash, md5Hex, size)
	if !d.putOK(w, rel, err) {
		return
	}
	w.Header().Set("ETag", `"`+md5Hex+`"`)
	w.Header().Set("Content-Length", "0")
	w.WriteHeader(http.StatusCreated)
}

// putOK answers a PUT that failed with err and reports whether err was nil.
func (d *WebDAV) putOK(w http.ResponseWriter, rel string, err error) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, blobstore.ErrTooLarge):
		http.Error(w, "file too large", http.StatusRequestEntityTooLarge)
	case errors.Is(err, store.ErrQuotaExceeded):
		http.Error(w, "account storage is full", http.StatusInsufficientStorage)
	case errors.Is(err, store.ErrBadGameID):
		http.Error(w, err.Error(), http.StatusBadRequest)
	default:
		d.Log.Error("webdav put", "path", rel, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	}
	return false
}

func (d *WebDAV) handleCopy(w http.ResponseWriter, r *http.Request, playerID int64, rel string) {
	ctx := r.Context()
	if rel == "manifest.server" {
		_, _, ok, err := d.buildManifestJSON(ctx, playerID)
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Length", "0")
		w.WriteHeader(http.StatusCreated)
		return
	}
	_, ok, err := d.lookupFile(ctx, playerID, rel)
	if err != nil {
		d.Log.Error("webdav copy lookup", "path", rel, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	// Crossaver keeps every previous version as an immutable snapshot, so no
	// separate deleted/ copy is needed.
	w.Header().Set("Content-Length", "0")
	w.WriteHeader(http.StatusCreated)
}

func (d *WebDAV) handleDelete(w http.ResponseWriter, r *http.Request, prof store.Profile, playerID int64, rel string) {
	ctx := r.Context()
	if rel == "" || rel == "manifest.server" || strings.HasPrefix(rel, "deleted/") {
		w.Header().Set("Content-Length", "0")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if saveRel, ok := strings.CutPrefix(rel, "saves/"); ok {
		if info, ok := retroarch.ParseSavePath(saveRel); ok {
			_, err := d.Store.DeleteRetroArchSaveFile(ctx, prof.ID, info.GameID, info.ManifestPath)
			if errors.Is(err, store.ErrBadGameID) {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if err != nil {
				d.Log.Error("webdav delete save", "path", rel, "error", err)
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Length", "0")
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	if _, err := d.Store.DeleteWebDAVFile(ctx, playerID, rel); err != nil {
		d.Log.Error("webdav delete file", "path", rel, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Length", "0")
	w.WriteHeader(http.StatusNoContent)
}

// PROPFIND XML types (RFC 4918).
type davMultistatus struct {
	XMLName   xml.Name      `xml:"D:multistatus"`
	XMLNS     string        `xml:"xmlns:D,attr"`
	Responses []davResponse `xml:"D:response"`
}

type davResponse struct {
	Href     string      `xml:"D:href"`
	Propstat davPropstat `xml:"D:propstat"`
}

type davPropstat struct {
	Prop   davProp `xml:"D:prop"`
	Status string  `xml:"D:status"`
}

type davProp struct {
	ResourceType  davResourceType `xml:"D:resourcetype"`
	ContentLength *int64          `xml:"D:getcontentlength,omitempty"`
	LastModified  string          `xml:"D:getlastmodified,omitempty"`
	ETag          string          `xml:"D:getetag,omitempty"`
}

type davResourceType struct {
	Collection *struct{} `xml:"D:collection,omitempty"`
}

func (d *WebDAV) handlePropfind(w http.ResponseWriter, r *http.Request, playerID int64, rel string) {
	ctx := r.Context()
	depth := r.Header.Get("Depth")
	if depth == "" {
		depth = "1"
	}

	resources, err := d.listResources(ctx, playerID)
	if err != nil {
		d.Log.Error("webdav propfind", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	manifestBody, manifestMod, hasManifest, err := d.buildManifestJSON(ctx, playerID)
	if err != nil {
		d.Log.Error("webdav propfind manifest", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	files := make(map[string]webdavResource, len(resources)+1)
	dirs := map[string]bool{"": true, "saves": true}
	if hasManifest {
		sum := md5.Sum(manifestBody)
		files["manifest.server"] = webdavResource{
			Path:    "manifest.server",
			MD5:     hex.EncodeToString(sum[:]),
			Size:    int64(len(manifestBody)),
			ModTime: manifestMod,
		}
	}
	for _, res := range resources {
		files[res.Path] = res
		for dir := path.Dir(res.Path); dir != "." && dir != "/"; dir = path.Dir(dir) {
			dirs[dir] = true
		}
	}

	var responses []davResponse
	if f, ok := files[rel]; ok {
		responses = append(responses, fileDAVResponse(f))
	} else if dirs[rel] {
		responses = append(responses, dirDAVResponse(rel))
		if depth != "0" {
			var childDirs []string
			for dir := range dirs {
				if dir == "" || dir == rel {
					continue
				}
				if parentDir(dir) == rel {
					childDirs = append(childDirs, dir)
				}
			}
			slices.Sort(childDirs)
			for _, dir := range childDirs {
				responses = append(responses, dirDAVResponse(dir))
			}
			var childFiles []webdavResource
			for _, f := range files {
				if parentDir(f.Path) == rel {
					childFiles = append(childFiles, f)
				}
			}
			slices.SortFunc(childFiles, func(a, b webdavResource) int {
				return strings.Compare(a.Path, b.Path)
			})
			for _, f := range childFiles {
				responses = append(responses, fileDAVResponse(f))
			}
		}
	} else {
		http.NotFound(w, r)
		return
	}

	body, err := xml.MarshalIndent(davMultistatus{XMLNS: "DAV:", Responses: responses}, "", "  ")
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	full := append([]byte(xml.Header), body...)
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(full)))
	w.WriteHeader(http.StatusMultiStatus)
	_, _ = w.Write(full)
}

func parentDir(p string) string {
	dir := path.Dir(p)
	if dir == "." {
		return ""
	}
	return dir
}

func webdavHref(rel string, dir bool) string {
	if rel == "" {
		return webdavPrefix + "/"
	}
	segs := strings.Split(rel, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	href := webdavPrefix + "/" + strings.Join(segs, "/")
	if dir {
		href += "/"
	}
	return href
}

func dirDAVResponse(rel string) davResponse {
	return davResponse{
		Href: webdavHref(rel, true),
		Propstat: davPropstat{
			Prop:   davProp{ResourceType: davResourceType{Collection: &struct{}{}}},
			Status: "HTTP/1.1 200 OK",
		},
	}
}

func fileDAVResponse(f webdavResource) davResponse {
	sz := f.Size
	prop := davProp{ContentLength: &sz}
	if f.MD5 != "" {
		prop.ETag = fmt.Sprintf("%q", f.MD5)
	}
	if !f.ModTime.IsZero() {
		prop.LastModified = f.ModTime.UTC().Format(http.TimeFormat)
	}
	return davResponse{
		Href: webdavHref(f.Path, false),
		Propstat: davPropstat{
			Prop:   prop,
			Status: "HTTP/1.1 200 OK",
		},
	}
}
