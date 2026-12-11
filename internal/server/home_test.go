package server

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeGitHub answers the latest-release request with status and body, and
// counts the requests.
func fakeGitHub(t *testing.T, status *atomic.Int32, body string) *atomic.Int32 {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(int(status.Load()))
		fmt.Fprint(w, body)
	}))
	old := releasesAPI
	releasesAPI = srv.URL
	t.Cleanup(func() { releasesAPI = old; srv.Close() })
	return &hits
}

func statusOf(code int) *atomic.Int32 {
	var s atomic.Int32
	s.Store(int32(code))
	return &s
}

// A release with every file docs/releasing.md lists, in GitHub's order
// (alphabetical), plus one the page doesn't know.
var releaseJSON = func() string {
	names := []string{
		"SHA256SUMS",
		"crossaver-0.1.0-android.apk",
		"crossaver-0.1.0-linux-amd64.tar.gz",
		"crossaver-0.1.0-linux-arm64.tar.gz",
		"crossaver-0.1.0-macos.dmg",
		"crossaver-0.1.0-macos.tar.gz",
		"crossaver-0.1.0-windows-amd64-setup.exe",
		"crossaver-0.1.0-windows-amd64.zip",
		"crossaver-server-0.1.0-linux-amd64.tar.gz",
		"crossaver-server-0.1.0-linux-arm64.tar.gz",
		"crossaver.nro",
		"crossaver.wps",
		"crossaver_0.1.0_amd64.deb",
		"crossaver_0.1.0_arm64.deb",
		"notes.txt",
	}
	var assets []string
	for i, n := range names {
		assets = append(assets, fmt.Sprintf(`{"name": %q, "size": %d, "browser_download_url": "https://github.com/bulgadev/crossaver/releases/download/v0.1.0/%s"}`, n, (i+1)*1_000_000, n))
	}
	return `{"tag_name": "v0.1.0", "html_url": "https://github.com/bulgadev/crossaver/releases/tag/v0.1.0",
		"published_at": "2026-12-03T18:00:00Z", "assets": [` + strings.Join(assets, ",") + `]}`
}()

func homeSite(t *testing.T, registration bool) *site {
	return startSite(t, func(c *Config) { c.Homepage, c.Registration = true, registration })
}

func TestHomepageForSignedOutVisitors(t *testing.T) {
	s := homeSite(t, false)
	b := s.browser()
	resp, _ := s.get(b, "/")
	wantRedirect(t, resp, "/setup") // setup still comes first

	owner := s.setUp("me@example.com")
	resp, body := s.get(b, "/")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "<h1>Switch and Wii U saves") {
		t.Fatalf("signed out: %d, no homepage", resp.StatusCode)
	}
	if !strings.Contains(body, "when sign-ups open") || strings.Contains(body, "Create an account") {
		t.Fatal("sign-ups are closed, but the homepage doesn't say so")
	}
	if strings.Contains(body, "noindex") {
		t.Fatal("the homepage asks not to be indexed")
	}

	_, body = s.get(owner, "/")
	if !strings.Contains(body, "<title>Games · crossaver</title>") {
		t.Fatal("signed in, / isn't the games list")
	}
	_, body = s.get(b, "/login")
	if !strings.Contains(body, `<meta name="robots" content="noindex">`) {
		t.Fatal("the sign-in page can be indexed")
	}
}

func TestHomepageWithOpenSignUps(t *testing.T) {
	s := homeSite(t, true)
	s.setUp("me@example.com")
	_, body := s.get(s.browser(), "/")
	if !strings.Contains(body, `href="/signup">Create an account</a>`) {
		t.Fatal("no way to create an account")
	}
}

func TestNoHomepageByDefault(t *testing.T) {
	s := newSite(t, false)
	s.setUp("me@example.com")
	b := s.browser()
	resp, _ := s.get(b, "/")
	wantRedirect(t, resp, "/login?next=%2F")
	for _, path := range []string{"/download", "/robots.txt", "/sitemap.xml"} {
		if resp, _ := s.get(b, path); resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s without the homepage: %d", path, resp.StatusCode)
		}
	}
}

func TestRobotsAndSitemap(t *testing.T) {
	s := homeSite(t, false)
	_, body := s.get(s.browser(), "/robots.txt")
	if !strings.Contains(body, "Sitemap: "+s.url+"/sitemap.xml") {
		t.Fatalf("robots.txt: %q", body)
	}
	_, body = s.get(s.browser(), "/sitemap.xml")
	if !strings.Contains(body, "<loc>"+s.url+"/download</loc>") {
		t.Fatalf("sitemap: %q", body)
	}
}

// getEventually fetches path until the page contains want, since the
// downloads page asks GitHub in the background.
func (s *site) getEventually(path, want string) string {
	s.t.Helper()
	var body string
	for range 100 {
		_, body = s.get(s.browser(), path)
		if strings.Contains(body, want) {
			return body
		}
		time.Sleep(20 * time.Millisecond)
	}
	s.t.Fatalf("%s never showed %q", path, want)
	return ""
}

func TestDownloadsFromGitHub(t *testing.T) {
	fakeGitHub(t, statusOf(http.StatusOK), releaseJSON)
	s := homeSite(t, false)
	body := s.getEventually("/download", "Version 0.1.0, released 3 Dec 2026.")
	for _, want := range []string{"releases/download/v0.1.0/crossaver-0.1.0-windows-amd64-setup.exe", "SHA256SUMS", "docker run", `data-os="mac"`} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q on the page", want)
		}
	}
	if strings.Contains(body, "notes.txt") {
		t.Error("a file the page doesn't know is listed")
	}
}

func TestDownloadsSortedByPlatform(t *testing.T) {
	var rel release
	if err := json.Unmarshal([]byte(releaseJSON), &rel); err != nil {
		t.Fatal(err)
	}
	d := downloadsFrom(localRelease{}, &rel, nil, true)
	var got []string
	for _, p := range d.Platforms {
		var names []string
		for _, f := range p.Files {
			names = append(names, f.Name)
		}
		got = append(got, p.Key+"="+strings.Join(names, ","))
	}
	want := []string{
		"windows=crossaver-0.1.0-windows-amd64-setup.exe,crossaver-0.1.0-windows-amd64.zip",
		"macos=crossaver-0.1.0-macos.dmg,crossaver-0.1.0-macos.tar.gz",
		"linux=crossaver_0.1.0_amd64.deb,crossaver_0.1.0_arm64.deb,crossaver-0.1.0-linux-amd64.tar.gz,crossaver-0.1.0-linux-arm64.tar.gz",
		"android=crossaver-0.1.0-android.apk",
		"switch=crossaver.nro",
		"wiiu=crossaver.wps",
		"server=crossaver-server-0.1.0-linux-amd64.tar.gz,crossaver-server-0.1.0-linux-arm64.tar.gz",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !strings.HasSuffix(d.Sums, "/SHA256SUMS") {
		t.Errorf("checksums: %q", d.Sums)
	}
	for key, want := range map[string]string{"windows": "-setup.exe", "mac": ".dmg", "linux": "_amd64.deb", "linux-arm64": "_arm64.deb", "android": ".apk"} {
		if !strings.HasSuffix(d.For[key].Name, want) {
			t.Errorf("button for %s offers %q", key, d.For[key].Name)
		}
	}
}

func TestNoReleaseYet(t *testing.T) {
	fakeGitHub(t, statusOf(http.StatusNotFound), `{"message": "Not Found"}`)
	s := homeSite(t, false)
	body := s.getEventually("/download", "nothing to download yet")
	if !strings.Contains(body, "No build yet.") {
		t.Fatal("cards without files don't say so")
	}
}

func TestGitHubDown(t *testing.T) {
	fakeGitHub(t, statusOf(http.StatusBadGateway), "")
	s := homeSite(t, false)
	s.getEventually("/download", "GitHub couldn't be reached")
}

// downloadsSite is a homepage server with a downloads folder holding files.
func downloadsSite(t *testing.T, files ...string) (*site, string) {
	t.Helper()
	dir := t.TempDir()
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("contents of "+f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(dir, "version"), []byte("0.2.0-dev\n"), 0o644)
	s := startSite(t, func(c *Config) { c.Homepage, c.Downloads = true, dir })
	return s, dir
}

var allLocal = []string{
	"crossaver-0.2.0-windows-amd64-setup.exe", "crossaver-0.2.0-macos.dmg", "crossaver_0.2.0_amd64.deb",
	"crossaver-0.2.0-android.apk", "crossaver.nro", "crossaver.wps", "SHA256SUMS", "secret.txt",
}

func TestDownloadsFromThisServer(t *testing.T) {
	hits := fakeGitHub(t, statusOf(http.StatusOK), releaseJSON)
	s, dir := downloadsSite(t, allLocal...)
	_, body := s.get(s.browser(), "/download")
	for _, want := range []string{"Version 0.2.0-dev, built", `href="/download/files/crossaver-0.2.0-windows-amd64-setup.exe"`, `href="/download/files/SHA256SUMS"`} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q on the page", want)
		}
	}
	if strings.Contains(body, "secret.txt") || strings.Contains(body, "github.com/bulgadev/crossaver/releases/download") {
		t.Error("lists a file it shouldn't")
	}
	time.Sleep(50 * time.Millisecond)
	if hits.Load() != 0 {
		t.Errorf("asked GitHub %d times with every platform here", hits.Load())
	}

	resp, got := s.get(s.browser(), "/download/files/crossaver.nro")
	if resp.StatusCode != http.StatusOK || got != "contents of crossaver.nro" {
		t.Fatalf("file: %d %q", resp.StatusCode, got)
	}
	if !strings.Contains(resp.Header.Get("Content-Disposition"), "attachment") {
		t.Error("not offered as a download")
	}
	os.WriteFile(filepath.Join(filepath.Dir(dir), "outside.nro"), []byte("no"), 0o644)
	for _, path := range []string{"secret.txt", "version", "..%2Foutside.nro", "missing.wps"} {
		if resp, _ := s.get(s.browser(), "/download/files/"+path); resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d", path, resp.StatusCode)
		}
	}
}

// A platform with nothing in the folder gets GitHub's files, marked with
// their version.
func TestDownloadsFallBackToGitHub(t *testing.T) {
	fakeGitHub(t, statusOf(http.StatusOK), releaseJSON)
	s, _ := downloadsSite(t, "crossaver_0.2.0_amd64.deb", "crossaver.nro")
	body := s.getEventually("/download", "crossaver-0.1.0-macos.dmg")
	if !strings.Contains(body, `href="/download/files/crossaver_0.2.0_amd64.deb"`) {
		t.Error("the local Linux file lost to GitHub's")
	}
	if strings.Contains(body, "crossaver_0.1.0_amd64.deb") {
		t.Error("GitHub's Linux files listed next to local ones")
	}
	if !strings.Contains(body, "Version 0.1.0</p>") {
		t.Error("GitHub's files aren't marked with their version")
	}
}

func TestReleasesCache(t *testing.T) {
	status := statusOf(http.StatusOK)
	hits := fakeGitHub(t, status, releaseJSON)
	rs := &releases{api: releasesAPI, client: http.DefaultClient}
	settle := func() (*release, error) {
		t.Helper()
		for range 100 {
			rel, err, known := rs.latest()
			rs.mu.Lock()
			busy := rs.fetching
			rs.mu.Unlock()
			if known && !busy {
				return rel, err
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("GitHub never answered")
		return nil, nil
	}
	if _, _, known := rs.latest(); known {
		t.Fatal("known before GitHub answered")
	}
	for range 3 {
		if rel, err := settle(); err != nil || rel == nil {
			t.Fatalf("latest: %v, %v", rel, err)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("asked GitHub %d times within the hour", hits.Load())
	}

	// An hour on, GitHub fails: the release it already has stays.
	status.Store(http.StatusInternalServerError)
	rs.mu.Lock()
	rs.checked = rs.checked.Add(-releasesFresh)
	rs.mu.Unlock()
	rs.latest()
	if rel, err := settle(); err != nil || rel == nil || rel.Tag != "v0.1.0" {
		t.Fatalf("after a failure: %v, %v", rel, err)
	}
	if hits.Load() != 2 {
		t.Fatalf("hits %d", hits.Load())
	}

	// Without one, the failure is retried after five minutes, not an hour.
	fresh := &releases{api: releasesAPI, client: http.DefaultClient}
	fresh.latest()
	rs = fresh
	if _, err := settle(); err == nil {
		t.Fatal("no error from a failing GitHub")
	}
	status.Store(http.StatusOK)
	rs.mu.Lock()
	rs.checked = time.Now().Add(-releasesRetry)
	rs.mu.Unlock()
	rs.latest()
	if rel, err := settle(); err != nil || rel == nil {
		t.Fatalf("retry: %v, %v", rel, err)
	}
}

// The public pages follow the writing rules in docs/homepage.md. This
// catches the mechanical ones: colons inside sentences, dashes, curly
// quotes, and words that read as generated.
func TestPublicPagesWording(t *testing.T) {
	fakeGitHub(t, statusOf(http.StatusOK), releaseJSON)
	pages := map[string]string{"title": homeTitle, "description": homeDescription}
	for _, reg := range []bool{false, true} {
		s := homeSite(t, reg)
		s.setUp("me@example.com")
		s.getEventually("/download", "Version 0.1.0")
		for _, path := range []string{"/", "/download", "/login", "/login/email", "/login/reset"} {
			_, body := s.get(s.browser(), path)
			pages[fmt.Sprintf("%s (sign-ups %v)", path, reg)] = visibleText(body)
		}
		if reg {
			_, body := s.get(s.browser(), "/signup")
			pages["/signup"] = visibleText(body)
		}
	}
	banned := regexp.MustCompile(`(?i)\b(delve|seamless(ly)?|robust|effortless(ly)?|unlock|unleash|elevate|empower|leverage|harness|game.changer|cutting.edge|revolutioni[sz]e|supercharge|serves as|stands as|boasts?|testament|tapestry|landscape|realm|pivotal|crucial|meticulous(ly)?|additionally|whether you're|say goodbye|it's not just|not just)\b`)
	colon := regexp.MustCompile(`[^\d\s]:|:\s`) // allows 18:42, not "Note: this"
	for name, text := range pages {
		if m := banned.FindString(text); m != "" {
			t.Errorf("%s: %q", name, m)
		}
		if m := colon.FindString(text); m != "" {
			t.Errorf("%s: a colon in running text, near %q", name, m)
		}
		if i := strings.IndexAny(text, "\u2014\u2013\u2018\u2019\u201c\u201d\u2192"); i >= 0 {
			t.Errorf("%s: %q", name, text[i:min(len(text), i+20)])
		}
		if strings.Contains(text, " - ") {
			t.Errorf("%s: a hyphen used as a dash", name)
		}
	}
}

var (
	codeOrPre = regexp.MustCompile(`(?s)<(code|pre|head)\b.*?</(code|pre|head)>`)
	tag       = regexp.MustCompile(`(?s)<[^>]+>`)
)

// visibleText is a page's text without tags, head, code or commands.
func visibleText(page string) string {
	page = codeOrPre.ReplaceAllString(page, " ")
	page = tag.ReplaceAllString(page, " ")
	return html.UnescapeString(strings.Join(strings.Fields(page), " "))
}

// A browser that kept an old stylesheet showed the downloads page with giant
// pictures, so stylesheets and scripts are linked by a hash of their contents.
func TestStaticFilesAreVersioned(t *testing.T) {
	s, _ := downloadsSite(t, allLocal...)
	s.setUp("me@example.com")
	_, body := s.get(s.browser(), "/download")
	css := staticURL("home/home.css")
	if !strings.Contains(css, "?v=") || !strings.Contains(body, `href="`+css+`"`) {
		t.Fatalf("the page doesn't link %s", css)
	}
	if !strings.Contains(body, `height="72"`) {
		t.Fatal("card pictures have no height of their own")
	}
	for url, want := range map[string]string{
		css:                     "public, max-age=31536000, immutable",
		"/static/home/home.css": "public, max-age=3600",
		"/static/home/tux.svg":  "public, max-age=3600",
	} {
		resp, _ := s.get(s.browser(), url)
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != want {
			t.Errorf("%s: %d, Cache-Control %q, want %q", url, resp.StatusCode, resp.Header.Get("Cache-Control"), want)
		}
	}
}
