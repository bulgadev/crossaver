// Command crossaver-server stores save histories and serves the web panel.
//
//	crossaver-server [-addr :8420] [-data ./data] [-url https://saves.example.com]
//	crossaver-server login-link [-data ./data] [-url ...] [email]
//	crossaver-server reset-password [-data ./data] [-url ...] [email]
//
// Settings also come from the environment: CROSSAVER_ADDR, CROSSAVER_DATA,
// CROSSAVER_URL, CROSSAVER_SMTP_URL, CROSSAVER_MAIL_FROM,
// CROSSAVER_REGISTRATION (open or closed), CROSSAVER_GOOGLE_CLIENT_ID and
// _SECRET, CROSSAVER_GITHUB_CLIENT_ID and _SECRET, CROSSAVER_HOMEPAGE,
// CROSSAVER_DOWNLOADS, CROSSAVER_TRUST_PROXY, CROSSAVER_ACCOUNT_QUOTA and
// CROSSAVER_DEBUG.
// See docs/server.md.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/bulgadev/crossaver/internal/blobstore"
	"github.com/bulgadev/crossaver/internal/mail"
	"github.com/bulgadev/crossaver/internal/server"
	"github.com/bulgadev/crossaver/internal/store"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "crossaver-server:", err)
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
	if len(args) > 0 && (args[0] == "login-link" || args[0] == "reset-password") {
		cmd, args = args[0], args[1:]
	}

	fs := flag.NewFlagSet("crossaver-server", flag.ContinueOnError)
	addr := fs.String("addr", env("CROSSAVER_ADDR", ":8420"), "address to listen on")
	dataDir := fs.String("data", env("CROSSAVER_DATA", "data"), "directory for the database and blobs")
	baseURL := fs.String("url", env("CROSSAVER_URL", ""), "address people reach the server at, for links in emails and logs")
	debug := fs.Bool("debug", os.Getenv("CROSSAVER_DEBUG") != "", "log every request")
	downloads := fs.String("downloads", os.Getenv("CROSSAVER_DOWNLOADS"), "folder of release files the downloads page offers from this server (with -homepage)")
	homepage := fs.Bool("homepage", os.Getenv("CROSSAVER_HOMEPAGE") != "", "show signed-out visitors the project's homepage and downloads, as the public server does")
	trustProxy := fs.Bool("trust-proxy", os.Getenv("CROSSAVER_TRUST_PROXY") != "", "take client IPs for rate limits from the reverse proxy's headers")
	quotaFlag := fs.String("account-quota", os.Getenv("CROSSAVER_ACCOUNT_QUOTA"), "most each account may store, in bytes or with a K, M or G suffix (default 1G with open registration, 0 otherwise)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var quota int64
	if *quotaFlag != "" {
		var err error
		quota, err = parseSize(*quotaFlag)
		if err != nil {
			return fmt.Errorf("-account-quota / CROSSAVER_ACCOUNT_QUOTA: %w", err)
		}
	}
	*baseURL = strings.TrimRight(*baseURL, "/")
	if *baseURL != "" {
		if u, err := url.Parse(*baseURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("-url / CROSSAVER_URL must look like https://saves.example.com, not %q", *baseURL)
		}
	}

	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	if err := os.MkdirAll(*dataDir, 0o750); err != nil {
		return err
	}
	st, err := store.Open(filepath.Join(*dataDir, "crossaver.db"))
	if err != nil {
		return err
	}
	defer st.Close()

	// Where to tell people to go when the server doesn't know its own
	// address.
	shownURL := *baseURL
	if shownURL == "" {
		shownURL = "http://<this server>" + listenPort(*addr)
	}

	ctx := context.Background()
	if cmd == "login-link" {
		return loginLink(ctx, st, shownURL, fs.Arg(0))
	}
	if cmd == "reset-password" {
		return resetPasswordLink(ctx, st, shownURL, fs.Arg(0))
	}

	var mailer mail.Sender
	if smtpURL := os.Getenv("CROSSAVER_SMTP_URL"); smtpURL != "" {
		if *baseURL == "" {
			return errors.New("sending email needs the server's address for the links in it: set CROSSAVER_URL or -url")
		}
		from := os.Getenv("CROSSAVER_MAIL_FROM")
		if from == "" {
			return errors.New("CROSSAVER_SMTP_URL is set, so CROSSAVER_MAIL_FROM must be too, e.g. \"crossaver <noreply@example.com>\"")
		}
		s, err := mail.NewSMTP(smtpURL, from)
		if err != nil {
			return err
		}
		mailer = s
	}
	providers, err := signInProviders(*baseURL)
	if err != nil {
		return err
	}
	var registration bool
	switch r := env("CROSSAVER_REGISTRATION", "closed"); r {
	case "open":
		registration = true
		if mailer == nil && len(providers) == 0 {
			return errors.New("CROSSAVER_REGISTRATION=open needs a way to verify new accounts' email: set CROSSAVER_SMTP_URL, or Google or GitHub sign-in")
		}
	case "closed":
	default:
		return fmt.Errorf("CROSSAVER_REGISTRATION is %q; use open or closed", r)
	}
	if *quotaFlag == "" && registration {
		quota = 1 << 30
	}

	if need, err := st.NeedsSetup(ctx); err != nil {
		return err
	} else if need {
		code, err := st.NewSetupCode(ctx)
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "\n  This server has no owner yet. To create the owner account, open:\n\n"+
			"    %s/setup?code=%s\n\n  The code changes each time the server starts.\n\n", shownURL, code)
	}

	blobs, err := blobstore.Open(filepath.Join(*dataDir, "blobs"))
	if err != nil {
		return err
	}

	handler := server.Handler(server.Config{
		Store: st, Blobs: blobs, Log: log, Version: version,
		BaseURL: *baseURL, Mail: mailer, Registration: registration, Providers: providers,
		Homepage: *homepage, Downloads: *downloads, TrustProxy: *trustProxy, AccountQuota: quota,
	})
	srv := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       5 * time.Minute,
		WriteTimeout:      5 * time.Minute,
		IdleTimeout:       2 * time.Minute,
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	maintained := make(chan struct{})
	go func() {
		maintain(ctx, st, blobs, log)
		close(maintained)
	}()
	defer func() { stop(); <-maintained }()
	var names []string
	for _, p := range providers {
		names = append(names, p.ID)
	}
	log.Info("listening", "addr", *addr, "data", *dataDir, "version", version,
		"email", mailer != nil, "registration", registration, "providers", strings.Join(names, ","),
		"homepage", *homepage, "account_quota", quota)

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

// maintain deletes what nobody can use any more, now and every hour until
// ctx ends: expired sessions and pairings, and blobs no snapshot or file
// uses. Anything newer than an hour stays, so an upload waiting for its
// commit isn't touched.
func maintain(ctx context.Context, st *store.Store, blobs *blobstore.Store, log *slog.Logger) {
	const every, grace = time.Hour, time.Hour
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		keep, err := st.Prune(ctx, grace)
		if err == nil {
			var n int
			n, err = blobs.GC(keep, grace)
			if n > 0 {
				log.Info("removed unused blobs", "count", n)
			}
		}
		if err != nil && ctx.Err() == nil {
			log.Error("maintenance", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// parseSize reads a size in bytes, optionally with a K, M or G suffix
// (powers of 1024).
func parseSize(s string) (int64, error) {
	num := strings.ToUpper(strings.TrimSpace(s))
	shift := 0
	if i := strings.LastIndexAny(num, "KMG"); i >= 0 && i == len(num)-1 {
		shift = 10 * (1 + strings.IndexByte("KMG", num[i]))
		num = num[:i]
	}
	n, err := strconv.ParseInt(num, 10, 64)
	if err != nil || n < 0 || n > math.MaxInt64>>shift {
		return 0, fmt.Errorf("%q is not a size like 1073741824, 512M or 1G", s)
	}
	return n << shift, nil
}

// signInProviders reads the Google and GitHub client settings. Each is on
// when both its id and secret are set.
func signInProviders(baseURL string) ([]*server.OAuthProvider, error) {
	var out []*server.OAuthProvider
	for _, p := range []struct {
		env  string
		make func(id, secret string) *server.OAuthProvider
	}{
		{"GOOGLE", server.Google},
		{"GITHUB", server.GitHub},
	} {
		id, secret := os.Getenv("CROSSAVER_"+p.env+"_CLIENT_ID"), os.Getenv("CROSSAVER_"+p.env+"_CLIENT_SECRET")
		if id == "" && secret == "" {
			continue
		}
		if id == "" || secret == "" {
			return nil, fmt.Errorf("set both CROSSAVER_%s_CLIENT_ID and CROSSAVER_%[1]s_CLIENT_SECRET", p.env)
		}
		pr := p.make(id, secret)
		if baseURL == "" {
			return nil, fmt.Errorf("%s sign-in needs the server's address for its callback: set CROSSAVER_URL or -url", pr.Name)
		}
		out = append(out, pr)
	}
	return out, nil
}

// loginLink prints a one-time sign-in link for an account: the owner's
// unless an address is given. It is how people sign in on a server that
// can't send email, and the way back in for an owner locked out.
func loginLink(ctx context.Context, st *store.Store, base, email string) error {
	if need, err := st.NeedsSetup(ctx); err != nil {
		return err
	} else if need {
		return errors.New("this server has no owner yet; start it and open the setup link it prints")
	}
	var a store.Account
	var err error
	if email != "" {
		a, err = st.AccountByEmail(ctx, email)
	} else {
		a, err = st.Owner(ctx)
	}
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("no account uses %s", email)
	}
	if err != nil {
		return err
	}
	l, err := st.StartLogin(ctx, a.Email)
	if err != nil {
		return err
	}
	fmt.Printf("Sign-in link for %s, good once for %d minutes:\n\n  %s/login/verify?t=%s\n\n",
		a.Email, int(store.LoginTTL/time.Minute), base, url.QueryEscape(l.Link))
	return nil
}

// resetPasswordLink prints a one-time password reset link for an account:
// the owner's unless an address is given.
func resetPasswordLink(ctx context.Context, st *store.Store, base, email string) error {
	if need, err := st.NeedsSetup(ctx); err != nil {
		return err
	} else if need {
		return errors.New("this server has no owner yet; start it and open the setup link it prints")
	}
	var a store.Account
	var err error
	if email != "" {
		a, err = st.AccountByEmail(ctx, email)
	} else {
		a, err = st.Owner(ctx)
	}
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("no account uses %s", email)
	}
	if err != nil {
		return err
	}
	l, err := st.StartPasswordReset(ctx, a.Email)
	if err != nil {
		return err
	}
	fmt.Printf("Password reset link for %s, good once for %d minutes:\n\n  %s/login/reset/verify?t=%s\n\n",
		a.Email, int(store.LoginTTL/time.Minute), base, url.QueryEscape(l.Link))
	return nil
}

// listenPort turns ":8420" or "0.0.0.0:8420" into ":8420" for messages.
func listenPort(addr string) string {
	if i := strings.LastIndexByte(addr, ':'); i >= 0 {
		if addr[i:] == ":80" {
			return ""
		}
		return addr[i:]
	}
	return ""
}
