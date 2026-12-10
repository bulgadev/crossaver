package server

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/bulgadev/crossaver/internal/blobstore"
	"github.com/bulgadev/crossaver/internal/mail"
	"github.com/bulgadev/crossaver/internal/store"
)

// Config wires the server's dependencies.
type Config struct {
	Store   *store.Store
	Blobs   *blobstore.Store
	Log     *slog.Logger
	Version string

	// BaseURL is the address people reach the server at, without a
	// trailing slash, such as "https://saves.example.com". Links in emails
	// use it; it must be set when Mail is.
	BaseURL string
	// Mail sends sign-in emails. Nil means the server can't send email,
	// and people sign in with links from "crossaver-server login-link".
	Mail mail.Sender
	// Registration lets anyone with an email address create an account.
	// Off, only the owner and accounts that already exist can sign in.
	Registration bool
	// Providers are the sign-in providers configured, such as Google and
	// GitHub. Their callbacks are under BaseURL, which must be set.
	Providers []*OAuthProvider
	// Homepage shows signed-out visitors a page about crossaver at /, and
	// adds /download, which lists the latest release's files. It's for the
	// public server; off, / sends everyone to sign-in.
	Homepage bool
	// Downloads is a folder of release files that /download offers from
	// this server, ahead of GitHub's. Empty means GitHub's only.
	Downloads string
	// TrustProxy takes the client's IP, for rate limits, from the headers
	// a reverse proxy sets (CF-Connecting-IP, X-Real-IP, X-Forwarded-For).
	// Set it only behind a proxy that overwrites them; otherwise anyone
	// can claim any IP.
	TrustProxy bool
	// AccountQuota is the most each account may store, in bytes, counting
	// each distinct file once. 0 is no limit.
	AccountQuota int64
}

// Handler returns the server's full HTTP handler: the device API, the
// public API and the web panel.
func Handler(cfg Config) http.Handler {
	mux := http.NewServeMux()
	api := &API{
		Store: cfg.Store, Blobs: cfg.Blobs, Log: cfg.Log, Version: cfg.Version, BaseURL: cfg.BaseURL,
		Quota: cfg.AccountQuota, TrustProxy: cfg.TrustProxy,
		pairings: newRateLimiter(pairingsPerIP, pairingWindow, maxTrackedKeys),
	}
	api.Register(mux)
	public := &Public{Store: cfg.Store, Blobs: cfg.Blobs, Log: cfg.Log, Quota: cfg.AccountQuota}
	public.Register(mux)
	webdav := &WebDAV{Store: cfg.Store, Blobs: cfg.Blobs, Log: cfg.Log, Quota: cfg.AccountQuota}
	webdav.Register(mux)
	registerPanel(mux, cfg)
	return logRequests(cfg.Log, mux)
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func logRequests(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		log.Debug("http", "method", r.Method, "path", r.URL.Path, "status", sw.status,
			"duration", time.Since(start).Round(time.Millisecond))
	})
}
