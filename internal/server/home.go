package server

import (
	"fmt"
	"net/http"
	"time"
)

// The homepage and the downloads page are for the public server: a server
// started with Config.Homepage shows them to signed-out visitors. Others
// send everyone at / straight to sign-in, as before. docs/homepage.md has
// the rules for the words on these pages.

const repoURL = "https://github.com/bulgadev/crossaver"

func registerHome(mux *http.ServeMux, p *panel) {
	p.releases = &releases{api: releasesAPI, client: &http.Client{Timeout: 10 * time.Second}}
	mux.HandleFunc("GET /{$}", p.home)
	mux.HandleFunc("GET /download", p.downloadPage)
	mux.HandleFunc("GET /download/files/{name}", p.downloadFile)
	mux.HandleFunc("GET /robots.txt", p.robots)
	mux.HandleFunc("GET /sitemap.xml", p.sitemap)
}

// home is the games list for someone signed in, and the homepage for
// everyone else. A server with no owner still sends everyone to setup.
func (p *panel) home(w http.ResponseWriter, r *http.Request) {
	need, err := p.Store.NeedsSetup(r.Context())
	if err != nil {
		p.fail(w, r, err)
		return
	}
	_, signedIn, err := p.session(r)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	if need || signedIn {
		p.signedIn(p.games).ServeHTTP(w, r)
		return
	}
	p.render(w, r, homePage(p.site()))
}

func (p *panel) robots(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprint(w, "User-agent: *\nAllow: /\n")
	if p.BaseURL != "" {
		fmt.Fprintf(w, "Sitemap: %s/sitemap.xml\n", p.BaseURL)
	}
}

func (p *panel) sitemap(w http.ResponseWriter, r *http.Request) {
	if p.BaseURL == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
<url><loc>%[1]s/</loc></url>
<url><loc>%[1]s/download</loc></url>
</urlset>
`, p.BaseURL)
}

// siteInfo is what the public pages need from the server's settings.
type siteInfo struct {
	BaseURL      string // for canonical links; empty when unknown
	Registration bool
}

func (p *panel) site() siteInfo {
	return siteInfo{BaseURL: p.BaseURL, Registration: p.Registration}
}
