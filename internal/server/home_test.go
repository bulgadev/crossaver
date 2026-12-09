package server

import (
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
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
	if !strings.Contains(body, `href="/login">Create an account</a>`) {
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

func TestDownloadsPage(t *testing.T) {
	fakeGitHub(t, statusOf(http.StatusOK), releaseJSON)
	s := homeSite(t, false)
	resp, body := s.get(s.browser(), "/download")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	for _, want := range []string{"Version 0.1.0, released 3 Dec 2026.", "crossaver-0.1.0-windows-amd64-setup.exe", "SHA256SUMS", "docker run"} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q on the page", want)
		}
	}
	if strings.Contains(body, "notes.txt") {
		t.Error("a file the page doesn't know is listed")
	}
}

func TestDownloadsSortedByPlatform(t *testing.T) {
	fakeGitHub(t, statusOf(http.StatusOK), releaseJSON)
	rs := &releases{api: releasesAPI, client: http.DefaultClient}
	rel, err := rs.latest()
	if err != nil {
		t.Fatal(err)
	}
	d := downloadsFrom(rel, nil)
	var got []string
	for _, p := range d.Platforms {
		var names []string
		for _, f := range p.Files {
			names = append(names, f.Name)
		}
		got = append(got, p.Name+"="+strings.Join(names, ","))
	}
	want := []string{
		"Windows=crossaver-0.1.0-windows-amd64-setup.exe,crossaver-0.1.0-windows-amd64.zip",
		"macOS=crossaver-0.1.0-macos.dmg,crossaver-0.1.0-macos.tar.gz",
		"Linux=crossaver_0.1.0_amd64.deb,crossaver_0.1.0_arm64.deb,crossaver-0.1.0-linux-amd64.tar.gz,crossaver-0.1.0-linux-arm64.tar.gz",
		"Nintendo Switch=crossaver.nro",
		"Wii U=crossaver.wps",
		"Server=crossaver-server-0.1.0-linux-amd64.tar.gz,crossaver-server-0.1.0-linux-arm64.tar.gz",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !strings.HasSuffix(d.Sums, "/SHA256SUMS") {
		t.Errorf("checksums: %q", d.Sums)
	}
}

func TestNoReleaseYet(t *testing.T) {
	fakeGitHub(t, statusOf(http.StatusNotFound), `{"message": "Not Found"}`)
	s := homeSite(t, false)
	_, body := s.get(s.browser(), "/download")
	if !strings.Contains(body, "no release yet") {
		t.Fatal("no empty state")
	}
}

func TestGitHubDown(t *testing.T) {
	fakeGitHub(t, statusOf(http.StatusBadGateway), "")
	s := homeSite(t, false)
	_, body := s.get(s.browser(), "/download")
	if !strings.Contains(body, "GitHub couldn't be reached") {
		t.Fatal("no error state")
	}
}

func TestReleasesCache(t *testing.T) {
	status := statusOf(http.StatusOK)
	hits := fakeGitHub(t, status, releaseJSON)
	rs := &releases{api: releasesAPI, client: http.DefaultClient}
	for range 3 {
		if rel, err := rs.latest(); err != nil || rel == nil {
			t.Fatalf("latest: %v, %v", rel, err)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("asked GitHub %d times within the hour", hits.Load())
	}

	// An hour on, GitHub fails: the release it already has stays.
	status.Store(http.StatusInternalServerError)
	rs.checked = rs.checked.Add(-releasesFresh)
	rel, err := rs.latest()
	if err != nil || rel == nil || rel.Tag != "v0.1.0" {
		t.Fatalf("after a failure: %v, %v", rel, err)
	}
	if hits.Load() != 2 {
		t.Fatalf("hits %d", hits.Load())
	}

	// Without one, the failure is retried after five minutes, not an hour.
	fresh := &releases{api: releasesAPI, client: http.DefaultClient}
	if _, err := fresh.latest(); err == nil {
		t.Fatal("no error from a failing GitHub")
	}
	fresh.checked = time.Now().Add(-releasesRetry)
	status.Store(http.StatusOK)
	if rel, err := fresh.latest(); err != nil || rel == nil {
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
		for _, path := range []string{"/", "/download"} {
			_, body := s.get(s.browser(), path)
			pages[fmt.Sprintf("%s (sign-ups %v)", path, reg)] = visibleText(body)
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
		if i := strings.IndexAny(text, "—–‘’“”→"); i >= 0 {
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
