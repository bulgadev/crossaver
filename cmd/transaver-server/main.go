// Command transaver-server stores save histories and serves the web panel.
//
//	transaver-server [-addr :8420] [-data ./data]
//	transaver-server reset-admin-token [-data ./data]
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/bulgadev/transaver/internal/blobstore"
	"github.com/bulgadev/transaver/internal/server"
	"github.com/bulgadev/transaver/internal/store"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "transaver-server:", err)
		os.Exit(1)
	}
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func run(args []string) error {
	cmd := "serve"
	if len(args) > 0 && args[0] == "reset-admin-token" {
		cmd, args = args[0], args[1:]
	}

	fs := flag.NewFlagSet("transaver-server", flag.ContinueOnError)
	addr := fs.String("addr", env("TRANSAVER_ADDR", ":8420"), "address to listen on")
	dataDir := fs.String("data", env("TRANSAVER_DATA", "data"), "directory for the database and blobs")
	debug := fs.Bool("debug", os.Getenv("TRANSAVER_DEBUG") != "", "log every request")
	if err := fs.Parse(args); err != nil {
		return err
	}

	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	if err := os.MkdirAll(*dataDir, 0o750); err != nil {
		return err
	}
	st, err := store.Open(filepath.Join(*dataDir, "transaver.db"))
	if err != nil {
		return err
	}
	defer st.Close()

	ctx := context.Background()
	if cmd == "reset-admin-token" {
		token, err := st.ResetAdminToken(ctx)
		if err != nil {
			return err
		}
		fmt.Println(token)
		return nil
	}

	if h, err := st.AdminTokenHash(ctx); err != nil {
		return err
	} else if h == "" {
		token, err := st.ResetAdminToken(ctx)
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "\n  Admin token for the web panel (shown once, keep it somewhere safe):\n\n    %s\n\n"+
			"  Lost it? Run: transaver-server reset-admin-token -data %s\n\n", token, *dataDir)
	}

	blobs, err := blobstore.Open(filepath.Join(*dataDir, "blobs"))
	if err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           server.Handler(server.Config{Store: st, Blobs: blobs, Log: log, Version: version}),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("listening", "addr", *addr, "data", *dataDir, "version", version)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
