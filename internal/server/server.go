package server

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/bulgadev/transaver/internal/blobstore"
	"github.com/bulgadev/transaver/internal/store"
)

// Config wires the server's dependencies.
type Config struct {
	Store   *store.Store
	Blobs   *blobstore.Store
	Log     *slog.Logger
	Version string
}

// Handler returns the server's full HTTP handler: the device API and the
// web panel.
func Handler(cfg Config) http.Handler {
	mux := http.NewServeMux()
	api := &API{Store: cfg.Store, Blobs: cfg.Blobs, Log: cfg.Log, Version: cfg.Version}
	api.Register(mux)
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
