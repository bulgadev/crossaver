// Package linkpage is the page the tray opens when the computer isn't
// linked to a server yet: one field for the server's address. Submitting
// it starts pairing and sends the browser on to the server's /link page,
// where linking is one click for someone signed in.
//
// The page is served on 127.0.0.1 only, under a random secret path, and
// answers only requests whose Host (and, for the form, Origin) is that
// address. Without those locks, any website could post to it and link
// this computer to a server of its choosing.
package linkpage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/bulgadev/crossaver/internal/client"
	"github.com/bulgadev/crossaver/internal/protocol"
)

// Page serves the form until the computer is linked or ctx ends.
type Page struct {
	// Name is how the computer appears in the panel.
	Name string
	// Linked is called once, with the server and the device token, when
	// someone approves the code on the server.
	Linked func(server, token string)

	addr   string // 127.0.0.1:port
	secret string
	srv    *http.Server

	mu      sync.Mutex
	pending string // the code being approved, if any
	done    bool
}

// Start listens on a free port and returns the page's address.
func (p *Page) Start(ctx context.Context) (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	b := make([]byte, 16)
	rand.Read(b)
	p.secret = hex.EncodeToString(b)
	p.addr = ln.Addr().String()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /"+p.secret+"/{$}", p.form)
	mux.HandleFunc("POST /"+p.secret+"/{$}", p.submit)
	p.srv = &http.Server{Handler: p.guard(mux), ReadHeaderTimeout: 10 * time.Second}
	go p.srv.Serve(ln)
	go func() {
		<-ctx.Done()
		p.srv.Close()
	}()
	return p.URL(), nil
}

// URL is the page's address, secret included.
func (p *Page) URL() string { return "http://" + p.addr + "/" + p.secret + "/" }

// guard refuses requests that didn't come from a browser on this
// computer loading this page: another Host means DNS rebinding, and
// another Origin means a form on some website.
func (p *Page) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != p.addr {
			http.Error(w, "wrong host", http.StatusForbidden)
			return
		}
		if r.Method == http.MethodPost && r.Header.Get("Origin") != "http://"+p.addr {
			http.Error(w, "wrong origin", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self' http: https:")
		w.Header().Set("X-Frame-Options", "DENY")
		// same-origin, not no-referrer: under no-referrer a browser posts
		// the form with "Origin: null", which the check above refuses.
		// same-origin still keeps the secret path from other sites.
		w.Header().Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

type view struct {
	Server  string
	Problem string
	Code    string // shown when the server has no link page to send the browser to
	Done    bool
}

func (p *Page) form(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	v := view{Done: p.done, Code: p.pending}
	p.mu.Unlock()
	render(w, v)
}

func (p *Page) submit(w http.ResponseWriter, r *http.Request) {
	server, err := normalize(r.FormValue("server"))
	if err != nil {
		render(w, view{Server: r.FormValue("server"), Problem: err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if _, err := client.New(server, "").Info(ctx); err != nil {
		render(w, view{Server: r.FormValue("server"), Problem: "That address doesn't answer as a crossaver server. Check it, and that this computer can reach it."})
		return
	}
	start, err := client.StartPair(ctx, server, p.Name, "agent")
	if err != nil {
		render(w, view{Server: r.FormValue("server"), Problem: "The server didn't take the request: " + err.Error()})
		return
	}
	p.mu.Lock()
	p.pending = start.Code
	p.mu.Unlock()
	go p.wait(server, start)
	if start.LinkURL != "" {
		http.Redirect(w, r, start.LinkURL, http.StatusSeeOther)
		return
	}
	render(w, view{Code: start.Code})
}

// wait polls until the code is approved or expires.
func (p *Page) wait(server string, start protocol.PairResponse) {
	interval := time.Duration(max(start.Interval, 1)) * time.Second
	deadline := time.Now().Add(time.Duration(start.ExpiresIn) * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(interval)
		poll, err := client.PollPair(context.Background(), server, start.PollSecret)
		if err != nil {
			continue
		}
		if poll.Status == "approved" {
			p.mu.Lock()
			first := !p.done
			p.done, p.pending = true, ""
			p.mu.Unlock()
			if first {
				p.Linked(server, poll.Token)
			}
			return
		}
	}
	p.mu.Lock()
	if p.pending == start.Code {
		p.pending = ""
	}
	p.mu.Unlock()
}

// normalize turns what someone typed into a server's base URL: https://
// when no scheme is given, and no trailing slash.
func normalize(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", errors.New("Type the address of your crossaver server.")
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("That isn't a web address. It looks like saves.example.com.")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawQuery, u.Fragment = "", ""
	return u.String(), nil
}

var page = template.Must(template.New("").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Link this computer · crossaver</title>
<style>
  :root { color-scheme: light dark; --accent: #1f5fd6; }
  body { font: 15px/1.5 system-ui, sans-serif; margin: 0; display: grid; place-items: start center; padding: 64px 16px; }
  main { width: 100%; max-width: 400px; }
  h1 { font-size: 22px; margin: 0 0 16px; }
  label { display: block; font-weight: 600; margin-bottom: 6px; }
  input { box-sizing: border-box; width: 100%; font: inherit; padding: 8px 10px; border: 1px solid #8888; border-radius: 6px; }
  button { margin-top: 12px; width: 100%; font: inherit; font-weight: 600; padding: 9px; border: 0; border-radius: 6px; background: var(--accent); color: #fff; cursor: pointer; }
  .problem { color: #c62828; }
  .code { font: 600 22px ui-monospace, monospace; letter-spacing: 2px; }
</style>
</head>
<body><main>
{{if .Done}}
  <h1>Linked</h1>
  <p>This computer is linked, and crossaver will start when you log in. On the panel's Devices page, choose whose saves each profile holds.</p>
{{else if .Code}}
  <h1>Approve this code</h1>
  <p>Open the crossaver panel, go to Devices, choose Link a device, and type:</p>
  <p class="code">{{.Code}}</p>
{{else}}
  <h1>Link this computer</h1>
  <form method="post">
    <label for="server">Server address</label>
    <input id="server" name="server" value="{{.Server}}" placeholder="saves.example.com" autocomplete="url" autofocus required>
    {{if .Problem}}<p class="problem">{{.Problem}}</p>{{end}}
    <button>Link</button>
  </form>
{{end}}
</main></body>
</html>
`))

func render(w http.ResponseWriter, v view) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	page.Execute(w, v)
}
