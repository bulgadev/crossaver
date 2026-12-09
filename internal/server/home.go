package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// The homepage and the downloads page are for the public server: a server
// started with Config.Homepage shows them to signed-out visitors. Others
// send everyone at / straight to sign-in, as before. docs/homepage.md has
// the rules for the words on these pages.

const repoURL = "https://github.com/bulgadev/crossaver"

// releasesAPI is where the downloads page asks for the latest release.
// Tests point it at a fake.
var releasesAPI = "https://api.github.com/repos/bulgadev/crossaver/releases/latest"

func registerHome(mux *http.ServeMux, p *panel) {
	p.releases = &releases{api: releasesAPI, client: &http.Client{Timeout: 10 * time.Second}}
	mux.HandleFunc("GET /{$}", p.home)
	mux.HandleFunc("GET /download", p.downloadPage)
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

func (p *panel) downloadPage(w http.ResponseWriter, r *http.Request) {
	rel, err := p.releases.latest()
	if err != nil {
		p.Log.Warn("latest release", "error", err)
	}
	p.render(w, r, downloadsPage(p.site(), downloadsFrom(rel, err)))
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

// ----- The latest release, from GitHub -----

type release struct {
	Tag       string    `json:"tag_name"`
	URL       string    `json:"html_url"`
	Published time.Time `json:"published_at"`
	Assets    []struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

// releases asks GitHub for the latest release at most once an hour, and
// once every five minutes while GitHub is failing. An answer it already
// has is kept through failures. Unauthenticated, GitHub allows 60 requests
// an hour.
type releases struct {
	api    string
	client *http.Client

	mu      sync.Mutex
	checked time.Time
	rel     *release // nil until there is a release
	err     error    // the last failure, while rel is nil
}

const (
	releasesFresh = time.Hour
	releasesRetry = 5 * time.Minute
)

// latest is the newest published release. Nil with no error means the
// project has no release yet.
func (rs *releases) latest() (*release, error) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	wait := releasesFresh
	if rs.err != nil {
		wait = releasesRetry
	}
	if !rs.checked.IsZero() && time.Since(rs.checked) < wait {
		return rs.rel, rs.err
	}
	rs.checked = time.Now()
	rel, err := rs.fetch()
	if err != nil {
		if rs.rel != nil {
			return rs.rel, nil
		}
		rs.err = err
		return nil, err
	}
	rs.rel, rs.err = rel, nil
	return rel, nil
}

func (rs *releases) fetch() (*release, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rs.api, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "crossaver-server")
	resp, err := rs.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		// No published release, or the repository isn't public yet.
		return nil, nil
	default:
		return nil, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	var rel release
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return nil, err
	}
	return &rel, nil
}

// ----- What the downloads page shows -----

type downloads struct {
	Version   string
	Published time.Time
	URL       string // the release's page
	Sums      string // SHA256SUMS, if the release has it
	Platforms []platform
	Missing   bool // no release yet
	Failed    bool // GitHub couldn't be reached
}

type platform struct {
	Name  string
	Files []downloadFile
}

type downloadFile struct {
	What string
	Name string
	URL  string
	Size int64
}

// assetKinds maps the file names in docs/releasing.md to a platform and
// a description. The first match wins, so the server's Linux tarballs come
// before the agent's.
var assetKinds = []struct {
	platform, what string
	match          func(name string) bool
}{
	{"Windows", "Installer", suffix("-windows-amd64-setup.exe")},
	{"Windows", "Zip, without the installer", suffix("-windows-amd64.zip")},
	{"macOS", "App, for macOS 13 or later", suffix("-macos.dmg")},
	{"macOS", "Command line only", suffix("-macos.tar.gz")},
	{"Server", "Linux, x86-64, without Docker", both("crossaver-server-", "-linux-amd64.tar.gz")},
	{"Server", "Linux, ARM64, without Docker", both("crossaver-server-", "-linux-arm64.tar.gz")},
	{"Linux", "Debian and Ubuntu, x86-64", suffix("_amd64.deb")},
	{"Linux", "Debian and Ubuntu, ARM64", suffix("_arm64.deb")},
	{"Linux", "Any distribution, x86-64", suffix("-linux-amd64.tar.gz")},
	{"Linux", "Any distribution, ARM64", suffix("-linux-arm64.tar.gz")},
	{"Nintendo Switch", "Homebrew app", suffix(".nro")},
	{"Wii U", "Aroma plugin", suffix(".wps")},
}

var platformOrder = []string{"Windows", "macOS", "Linux", "Nintendo Switch", "Wii U", "Server"}

func suffix(s string) func(string) bool {
	return func(name string) bool { return strings.HasSuffix(name, s) }
}

func both(prefix, end string) func(string) bool {
	return func(name string) bool { return strings.HasPrefix(name, prefix) && strings.HasSuffix(name, end) }
}

func downloadsFrom(rel *release, err error) downloads {
	if rel == nil {
		return downloads{Missing: err == nil, Failed: err != nil}
	}
	d := downloads{Version: strings.TrimPrefix(rel.Tag, "v"), Published: rel.Published, URL: rel.URL}
	files := map[string][]downloadFile{}
	taken := map[string]bool{}
	for _, k := range assetKinds {
		for _, a := range rel.Assets {
			if !taken[a.Name] && k.match(a.Name) {
				taken[a.Name] = true
				files[k.platform] = append(files[k.platform], downloadFile{What: k.what, Name: a.Name, URL: a.URL, Size: a.Size})
			}
		}
	}
	for _, a := range rel.Assets {
		if a.Name == "SHA256SUMS" {
			d.Sums = a.URL
		}
	}
	for _, name := range platformOrder {
		// The server is also an image, so it gets a section without files.
		if len(files[name]) > 0 || name == "Server" {
			d.Platforms = append(d.Platforms, platform{Name: name, Files: files[name]})
		}
	}
	return d
}

// releaseDate is "3 Dec 2026".
func releaseDate(t time.Time) string { return t.UTC().Format("2 Jan 2006") }
