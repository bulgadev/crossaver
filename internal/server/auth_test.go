package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/bulgadev/crossaver/internal/blobstore"
	"github.com/bulgadev/crossaver/internal/protocol"
	"github.com/bulgadev/crossaver/internal/store"
)

// outbox is a mail.Sender that keeps messages.
type outbox struct {
	mu   sync.Mutex
	sent map[string][]string // address → bodies
}

func (o *outbox) Send(_ context.Context, to, _, body string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.sent == nil {
		o.sent = map[string][]string{}
	}
	o.sent[to] = append(o.sent[to], body)
	return nil
}

func (o *outbox) last(t *testing.T, to string) string {
	t.Helper()
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.sent[to]) == 0 {
		t.Fatalf("no email to %s", to)
	}
	return o.sent[to][len(o.sent[to])-1]
}

type site struct {
	t     *testing.T
	srv   *httptest.Server
	url   string // the server's address as browsers use it
	store *store.Store
	mail  *outbox
}

// newSite starts a server at http://127.0.0.1:port. Browsers don't allow
// passkeys at an IP address, so it has none.
func newSite(t *testing.T, registration bool) *site {
	return startSite(t, func(c *Config) { c.Registration, c.BaseURL = registration, "" })
}

// newPasskeySite starts a server at http://localhost:port, where browsers
// allow passkeys over plain HTTP.
func newPasskeySite(t *testing.T) *site { return startSite(t, nil) }

// startSite starts a server at http://localhost:port, configured by
// setup. A setup that sets BaseURL to "" gets the 127.0.0.1 address.
func startSite(t *testing.T, setup func(*Config)) *site {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	blobs, _ := blobstore.Open(filepath.Join(dir, "blobs"))
	box := &outbox{}
	s := &site{t: t, store: st, mail: box}
	// The handler needs the server's URL for links in emails, which only
	// exists once the server does.
	var h http.Handler
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.ServeHTTP(w, r) }))
	cfg := Config{
		Store: st, Blobs: blobs, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		BaseURL: strings.Replace(s.srv.URL, "127.0.0.1", "localhost", 1), Mail: box,
	}
	if setup != nil {
		setup(&cfg)
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = s.srv.URL
	}
	s.url = cfg.BaseURL
	h = Handler(cfg)
	t.Cleanup(func() { s.srv.Close(); st.Close() })
	return s
}

// browser is a client with its own cookies that doesn't follow redirects,
// so tests can see where each step sends it.
func (s *site) browser() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

func (s *site) get(c *http.Client, path string) (*http.Response, string) {
	s.t.Helper()
	resp, err := c.Get(s.url + path)
	if err != nil {
		s.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func (s *site) post(c *http.Client, path string, form url.Values) (*http.Response, string) {
	s.t.Helper()
	req, _ := http.NewRequest("POST", s.url+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", s.url)
	resp, err := c.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func wantRedirect(t *testing.T, resp *http.Response, prefix string) {
	t.Helper()
	if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), prefix) {
		t.Fatalf("got %d to %q, want a redirect to %s", resp.StatusCode, resp.Header.Get("Location"), prefix)
	}
}

// setUp runs first-run setup and returns the owner's signed-in browser.
func (s *site) setUp(email string) *http.Client {
	s.t.Helper()
	code, err := s.store.NewSetupCode(context.Background())
	if err != nil {
		s.t.Fatal(err)
	}
	b := s.browser()
	resp, _ := s.post(b, "/setup", url.Values{"code": {code}, "email": {email}})
	wantRedirect(s.t, resp, "/")
	return b
}

var codeInEmail = regexp.MustCompile(`code on the sign-in page: (\d{3}) (\d{3})`)
var linkInEmail = regexp.MustCompile(`/login/verify\?t=([A-Za-z0-9_-]+)`)

func TestEverythingWaitsForSetup(t *testing.T) {
	s := newSite(t, false)
	b := s.browser()
	resp, _ := s.get(b, "/")
	wantRedirect(t, resp, "/setup")
	resp, _ = s.get(b, "/login")
	wantRedirect(t, resp, "/setup")

	resp, body := s.post(b, "/setup", url.Values{"code": {"AAAA-AAAA"}, "email": {"me@example.com"}})
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(body, "setup code isn&#39;t right") {
		t.Fatalf("wrong setup code: %d", resp.StatusCode)
	}

	owner := s.setUp("me@example.com")
	resp, _ = s.get(owner, "/")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("owner's panel: %d", resp.StatusCode)
	}
	resp, _ = s.get(s.browser(), "/setup")
	wantRedirect(t, resp, "/")
}

func TestSignInWithTheCode(t *testing.T) {
	s := newSite(t, false)
	s.setUp("me@example.com")
	b := s.browser()

	resp, _ := s.get(b, "/devices")
	wantRedirect(t, resp, "/login?next=%2Fdevices")

	_, body := s.post(b, "/login", url.Values{"email": {"Me@Example.com"}, "next": {"/devices"}})
	if !strings.Contains(body, "Check your email") {
		t.Fatal("no code page after asking for an email")
	}
	m := codeInEmail.FindStringSubmatch(s.mail.last(t, "me@example.com"))
	if m == nil {
		t.Fatal("no code in the email")
	}
	resp, _ = s.post(b, "/login/code", url.Values{"code": {"000 000"}, "next": {"/devices"}})
	if m[1]+m[2] != "000000" && resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong code: %d", resp.StatusCode)
	}
	resp, _ = s.post(b, "/login/code", url.Values{"code": {m[1] + " " + m[2]}, "next": {"/devices"}})
	wantRedirect(t, resp, "/devices")
	resp, _ = s.get(b, "/devices")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("after signing in: %d", resp.StatusCode)
	}

	// Signing out ends the session.
	resp, _ = s.post(b, "/logout", nil)
	wantRedirect(t, resp, "/login")
	resp, _ = s.get(b, "/devices")
	wantRedirect(t, resp, "/login")
}

func TestTheCodeOnlyWorksInTheBrowserThatAsked(t *testing.T) {
	s := newSite(t, false)
	s.setUp("me@example.com")
	s.post(s.browser(), "/login", url.Values{"email": {"me@example.com"}})
	m := codeInEmail.FindStringSubmatch(s.mail.last(t, "me@example.com"))
	resp, _ := s.post(s.browser(), "/login/code", url.Values{"code": {m[1] + m[2]}})
	if resp.StatusCode == http.StatusSeeOther {
		t.Fatal("a code worked in a browser that didn't ask for it")
	}
}

func TestSignInWithTheLinkInAnotherBrowser(t *testing.T) {
	s := newSite(t, false)
	s.setUp("me@example.com")
	s.post(s.browser(), "/login", url.Values{"email": {"me@example.com"}})
	m := linkInEmail.FindStringSubmatch(s.mail.last(t, "me@example.com"))
	if m == nil {
		t.Fatal("no link in the email")
	}
	phone := s.browser()
	// Opening the link only shows a button; a link scanner that fetches it
	// doesn't use it up.
	resp, _ := s.get(phone, "/login/verify?t="+m[1])
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("link page: %d", resp.StatusCode)
	}
	s.get(phone, "/login/verify?t="+m[1])
	resp, _ = s.post(phone, "/login/verify", url.Values{"t": {m[1]}})
	wantRedirect(t, resp, "/")
	resp, _ = s.post(s.browser(), "/login/verify", url.Values{"t": {m[1]}})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("link used twice: %d", resp.StatusCode)
	}
}

func TestClosedRegistration(t *testing.T) {
	s := newSite(t, false)
	s.setUp("me@example.com")
	b := s.browser()
	_, body := s.post(b, "/login", url.Values{"email": {"stranger@example.com"}})
	// Same page as for a real account, but no email goes out.
	if !strings.Contains(body, "Check your email") {
		t.Fatal("the page differs for unknown addresses")
	}
	if len(s.mail.sent["stranger@example.com"]) != 0 {
		t.Fatal("an email went to an address without an account")
	}
}

func TestOpenRegistration(t *testing.T) {
	s := newSite(t, true)
	s.setUp("me@example.com")
	b := s.browser()
	s.post(b, "/login", url.Values{"email": {"new@example.com"}})
	m := codeInEmail.FindStringSubmatch(s.mail.last(t, "new@example.com"))
	resp, _ := s.post(b, "/login/code", url.Values{"code": {m[1] + m[2]}})
	wantRedirect(t, resp, "/")
	a, err := s.store.AccountByEmail(context.Background(), "new@example.com")
	if err != nil || a.Owner {
		t.Fatalf("new account: %+v, %v", a, err)
	}
}

func TestRedirectsStayOnSite(t *testing.T) {
	for in, want := range map[string]string{
		"/devices":             "/devices",
		"//evil.example":       "/",
		"/\\evil.example":      "/",
		"https://evil.example": "/",
		"":                     "/",
	} {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCrossSiteFormsAreRefused(t *testing.T) {
	s := newSite(t, false)
	owner := s.setUp("me@example.com")
	req, _ := http.NewRequest("POST", s.srv.URL+"/players", strings.NewReader("name=x"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://evil.example")
	resp, err := owner.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site post: %d", resp.StatusCode)
	}
}

// pairOver runs a device's side of pairing and approves the code from a
// signed-in browser, through the link page.
func (s *site) pairOver(b *http.Client, name string) string {
	s.t.Helper()
	body, _ := json.Marshal(protocol.PairRequest{Name: name, Kind: "agent"})
	resp, err := http.Post(s.srv.URL+"/api/v1/pair", "application/json", bytes.NewReader(body))
	if err != nil {
		s.t.Fatal(err)
	}
	var start protocol.PairResponse
	json.NewDecoder(resp.Body).Decode(&start)
	resp.Body.Close()

	// The device gets a link with its code in it; opening it signed in
	// shows the device and a single button.
	if want := s.srv.URL + "/link?code=" + url.QueryEscape(start.Code); start.LinkURL != want {
		s.t.Fatalf("link_url = %q, want %q", start.LinkURL, want)
	}
	_, page := s.get(b, strings.TrimPrefix(start.LinkURL, s.srv.URL))
	if !strings.Contains(page, name) {
		s.t.Fatalf("the link page doesn't name the device:\n%s", page)
	}
	_, page = s.post(b, "/link", url.Values{"code": {start.Code}})
	if !strings.Contains(page, name+" is linked") {
		s.t.Fatalf("linking failed:\n%s", page)
	}

	body, _ = json.Marshal(protocol.PollRequest{PollSecret: start.PollSecret})
	resp, err = http.Post(s.srv.URL+"/api/v1/pair/poll", "application/json", bytes.NewReader(body))
	if err != nil {
		s.t.Fatal(err)
	}
	var poll protocol.PollResponse
	json.NewDecoder(resp.Body).Decode(&poll)
	resp.Body.Close()
	if poll.Status != "approved" {
		s.t.Fatalf("poll: %+v", poll)
	}
	return poll.Token
}

func blobRequest(t *testing.T, method, url, token string, body io.Reader) int {
	t.Helper()
	req, _ := http.NewRequest(method, url, body)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// One account's blob is invisible to another until that account uploads
// the same bytes itself.
func TestBlobsAreScopedToAccounts(t *testing.T) {
	s := newSite(t, true)
	owner := s.setUp("me@example.com")
	ownerToken := s.pairOver(owner, "My PC")

	other := s.browser()
	s.post(other, "/login", url.Values{"email": {"other@example.com"}})
	m := codeInEmail.FindStringSubmatch(s.mail.last(t, "other@example.com"))
	s.post(other, "/login/code", url.Values{"code": {m[1] + m[2]}})
	otherToken := s.pairOver(other, "Their PC")

	content := "my save file"
	sum := sha256.Sum256([]byte(content))
	hash := hex.EncodeToString(sum[:])
	blob := s.srv.URL + "/api/v1/blobs/" + hash

	if got := blobRequest(t, "PUT", blob, ownerToken, strings.NewReader(content)); got != http.StatusNoContent {
		t.Fatalf("owner upload: %d", got)
	}
	if got := blobRequest(t, "HEAD", blob, ownerToken, nil); got != http.StatusOK {
		t.Fatalf("owner HEAD: %d", got)
	}
	if got := blobRequest(t, "HEAD", blob, otherToken, nil); got != http.StatusNotFound {
		t.Fatalf("other account sees the blob: %d", got)
	}
	if got := blobRequest(t, "GET", blob, otherToken, nil); got != http.StatusNotFound {
		t.Fatalf("other account downloads the blob: %d", got)
	}
	// Knowing the hash isn't enough to claim it.
	if got := blobRequest(t, "PUT", blob, otherToken, strings.NewReader("")); got != http.StatusBadRequest {
		t.Fatalf("empty upload of a known hash: %d", got)
	}
	if got := blobRequest(t, "PUT", blob, otherToken, strings.NewReader(content)); got != http.StatusNoContent {
		t.Fatalf("other account's real upload: %d", got)
	}
	if got := blobRequest(t, "GET", blob, otherToken, nil); got != http.StatusOK {
		t.Fatalf("other account after uploading: %d", got)
	}
}

func TestAndroidPairingShowsAppReturnLink(t *testing.T) {
	s := newSite(t, false)
	owner := s.setUp("me@example.com")

	body, _ := json.Marshal(protocol.PairRequest{Name: "Pixel 9", Kind: "android"})
	resp, err := http.Post(s.srv.URL+"/api/v1/pair", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var start protocol.PairResponse
	json.NewDecoder(resp.Body).Decode(&start)
	resp.Body.Close()

	_, page := s.post(owner, "/link", url.Values{"code": {start.Code}})
	if !strings.Contains(page, `href="crossaver://paired"`) {
		t.Fatalf("android link page missing app return link:\n%s", page)
	}
}
