// Command transaver-server stores save histories and serves the web panel.
//
//	transaver-server [-addr :8420] [-data ./data] [-url https://saves.example.com]
//	transaver-server login-link [-data ./data] [-url ...] [email]
//
// Settings also come from the environment: TRANSAVER_ADDR, TRANSAVER_DATA,
// TRANSAVER_URL, TRANSAVER_SMTP_URL, TRANSAVER_MAIL_FROM,
// TRANSAVER_REGISTRATION (open or closed), TRANSAVER_GOOGLE_CLIENT_ID and
// _SECRET, TRANSAVER_GITHUB_CLIENT_ID and _SECRET, and TRANSAVER_DEBUG.
// See docs/server.md.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/bulgadev/transaver/internal/blobstore"
	"github.com/bulgadev/transaver/internal/mail"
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
	if len(args) > 0 && args[0] == "login-link" {
		cmd, args = args[0], args[1:]
	}

	fs := flag.NewFlagSet("transaver-server", flag.ContinueOnError)
	addr := fs.String("addr", env("TRANSAVER_ADDR", ":8420"), "address to listen on")
	dataDir := fs.String("data", env("TRANSAVER_DATA", "data"), "directory for the database and blobs")
	baseURL := fs.String("url", env("TRANSAVER_URL", ""), "address people reach the server at, for links in emails and logs")
	debug := fs.Bool("debug", os.Getenv("TRANSAVER_DEBUG") != "", "log every request")
	if err := fs.Parse(args); err != nil {
		return err
	}
	*baseURL = strings.TrimRight(*baseURL, "/")
	if *baseURL != "" {
		if u, err := url.Parse(*baseURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("-url / TRANSAVER_URL must look like https://saves.example.com, not %q", *baseURL)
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
	st, err := store.Open(filepath.Join(*dataDir, "transaver.db"))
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

	var mailer mail.Sender
	if smtpURL := os.Getenv("TRANSAVER_SMTP_URL"); smtpURL != "" {
		if *baseURL == "" {
			return errors.New("sending email needs the server's address for the links in it: set TRANSAVER_URL or -url")
		}
		from := os.Getenv("TRANSAVER_MAIL_FROM")
		if from == "" {
			return errors.New("TRANSAVER_SMTP_URL is set, so TRANSAVER_MAIL_FROM must be too, e.g. \"transaver <noreply@example.com>\"")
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
	switch r := env("TRANSAVER_REGISTRATION", "closed"); r {
	case "open":
		registration = true
		if mailer == nil && len(providers) == 0 {
			return errors.New("TRANSAVER_REGISTRATION=open needs a way to verify new accounts' email: set TRANSAVER_SMTP_URL, or Google or GitHub sign-in")
		}
	case "closed":
	default:
		return fmt.Errorf("TRANSAVER_REGISTRATION is %q; use open or closed", r)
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
	})
	srv := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	var names []string
	for _, p := range providers {
		names = append(names, p.ID)
	}
	log.Info("listening", "addr", *addr, "data", *dataDir, "version", version,
		"email", mailer != nil, "registration", registration, "providers", strings.Join(names, ","))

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
		id, secret := os.Getenv("TRANSAVER_"+p.env+"_CLIENT_ID"), os.Getenv("TRANSAVER_"+p.env+"_CLIENT_SECRET")
		if id == "" && secret == "" {
			continue
		}
		if id == "" || secret == "" {
			return nil, fmt.Errorf("set both TRANSAVER_%s_CLIENT_ID and TRANSAVER_%[1]s_CLIENT_SECRET", p.env)
		}
		pr := p.make(id, secret)
		if baseURL == "" {
			return nil, fmt.Errorf("%s sign-in needs the server's address for its callback: set TRANSAVER_URL or -url", pr.Name)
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
