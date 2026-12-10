package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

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
	return s.setUpWithPassword(email, "correct horse battery staple")
}

func (s *site) setUpWithPassword(email, password string) *http.Client {
	s.t.Helper()
	code, err := s.store.NewSetupCode(context.Background())
	if err != nil {
		s.t.Fatal(err)
	}
	b := s.browser()
	resp, _ := s.post(b, "/setup", url.Values{"code": {code}, "email": {email}, "password": {password}})
	wantRedirect(s.t, resp, "/")
	return b
}

var codeInEmail = regexp.MustCompile(`code on the (?:sign-in|confirmation|reset) page: (\d{3}) (\d{3})`)
var linkInEmail = regexp.MustCompile(`/(?:login|signup|login/reset)/verify\?t=([A-Za-z0-9_-]+)`)

func TestEverythingWaitsForSetup(t *testing.T) {
	s := newSite(t, false)
	b := s.browser()
	resp, _ := s.get(b, "/")
	wantRedirect(t, resp, "/setup")
	resp, _ = s.get(b, "/login")
	wantRedirect(t, resp, "/setup")

	resp, body := s.post(b, "/setup", url.Values{"code": {"AAAA-AAAA"}, "email": {"me@example.com"}, "password": {"longpassword"}})
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(body, "setup code isn&#39;t right") {
		t.Fatalf("wrong setup code: %d", resp.StatusCode)
	}

	code, _ := s.store.NewSetupCode(context.Background())
	resp, body = s.post(b, "/setup", url.Values{"code": {code}, "email": {"me@example.com"}, "password": {"short"}})
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, "at least 8 characters") {
		t.Fatalf("short setup password: %d", resp.StatusCode)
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

	_, body := s.post(b, "/login/email", url.Values{"email": {"Me@Example.com"}, "next": {"/devices"}})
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
	s.post(s.browser(), "/login/email", url.Values{"email": {"me@example.com"}})
	m := codeInEmail.FindStringSubmatch(s.mail.last(t, "me@example.com"))
	resp, _ := s.post(s.browser(), "/login/code", url.Values{"code": {m[1] + m[2]}})
	if resp.StatusCode == http.StatusSeeOther {
		t.Fatal("a code worked in a browser that didn't ask for it")
	}
}

func TestSignInWithTheLinkInAnotherBrowser(t *testing.T) {
	s := newSite(t, false)
	s.setUp("me@example.com")
	s.post(s.browser(), "/login/email", url.Values{"email": {"me@example.com"}})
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
	_, body := s.post(b, "/login/email", url.Values{"email": {"stranger@example.com"}})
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
	s.post(b, "/login/email", url.Values{"email": {"new@example.com"}})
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
	s.post(other, "/login/email", url.Values{"email": {"other@example.com"}})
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

func TestSignInWithPassword(t *testing.T) {
	s := newSite(t, false)
	s.setUpWithPassword("me@example.com", "hunter2222")

	b := s.browser()
	resp, body := s.post(b, "/login", url.Values{"email": {"me@example.com"}, "password": {"wrongpass"}})
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(body, "Incorrect email or password.") {
		t.Fatalf("wrong password: %d", resp.StatusCode)
	}

	resp, _ = s.post(b, "/login", url.Values{"email": {"Me@Example.com"}, "password": {"hunter2222"}, "next": {"/devices"}})
	wantRedirect(t, resp, "/devices")
	if resp, _ := s.get(b, "/devices"); resp.StatusCode != http.StatusOK {
		t.Fatalf("after password sign-in: %d", resp.StatusCode)
	}
}

func TestPasswordSignInRateLimit(t *testing.T) {
	s := newSite(t, false)
	s.setUpWithPassword("me@example.com", "hunter2222")

	b := s.browser()
	for range maxPasswordFailures {
		resp, _ := s.post(b, "/login", url.Values{"email": {"me@example.com"}, "password": {"wrongpass"}})
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 before limit, got %d", resp.StatusCode)
		}
	}
	resp, body := s.post(b, "/login", url.Values{"email": {"me@example.com"}, "password": {"hunter2222"}})
	if resp.StatusCode != http.StatusTooManyRequests || !strings.Contains(body, "Too many failed attempts") {
		t.Fatalf("over limit: %d", resp.StatusCode)
	}
}

func TestSignupWithEmailVerification(t *testing.T) {
	s := newSite(t, true)
	s.setUpWithPassword("owner@example.com", "owner-password")

	// The first step only asks for the address; the account does not exist
	// until it's confirmed.
	b := s.browser()
	resp, body := s.post(b, "/signup", url.Values{"email": {"New@Example.com"}, "next": {"/devices"}})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Check your email") || !strings.Contains(body, `name="password"`) {
		t.Fatalf("signup submit: %d\n%s", resp.StatusCode, body)
	}
	if _, err := s.store.AccountByEmail(context.Background(), "new@example.com"); err == nil {
		t.Fatal("account created before email confirmation")
	}

	// Token cannot be reused on the login endpoint.
	mailBody := s.mail.last(t, "new@example.com")
	linkMatch := linkInEmail.FindStringSubmatch(mailBody)
	if linkMatch == nil {
		t.Fatalf("no confirmation link in:\n%s", mailBody)
	}
	resp, _ = s.post(s.browser(), "/login/verify", url.Values{"t": {linkMatch[1]}})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("signup token accepted by login/verify: %d", resp.StatusCode)
	}

	// Confirm via 6-digit code in the asking browser. A too-short password
	// doesn't use the code up.
	codeMatch := codeInEmail.FindStringSubmatch(mailBody)
	if codeMatch == nil {
		t.Fatalf("no confirmation code in:\n%s", mailBody)
	}
	code := codeMatch[1] + codeMatch[2]
	resp, body = s.post(b, "/signup/code", url.Values{"code": {code}, "password": {"short"}, "next": {"/devices"}})
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, "at least 8 characters") {
		t.Fatalf("short signup password: %d", resp.StatusCode)
	}
	resp, _ = s.post(b, "/signup/code", url.Values{"code": {code}, "password": {"secret-pass"}, "next": {"/devices"}})
	wantRedirect(t, resp, "/devices")

	// Signing out and signing back in with the chosen password works.
	s.post(b, "/logout", nil)
	resp, _ = s.post(b, "/login", url.Values{"email": {"new@example.com"}, "password": {"secret-pass"}})
	wantRedirect(t, resp, "/")
}

// Signing up with someone else's address can't choose their password: the
// first step takes no password, and the address's owner picks it when they
// confirm.
func TestSignupCannotPresetAPassword(t *testing.T) {
	s := newSite(t, true)
	s.setUp("owner@example.com")

	if _, body := s.get(s.browser(), "/signup"); strings.Contains(body, `type="password"`) {
		t.Fatal("the sign-up form asks for a password before the address is confirmed")
	}
	attacker := s.browser()
	resp, _ := s.post(attacker, "/signup", url.Values{"email": {"victim@example.com"}, "password": {"attacker-password"}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("signup: %d", resp.StatusCode)
	}

	link := linkInEmail.FindStringSubmatch(s.mail.last(t, "victim@example.com"))
	victim := s.browser()
	if _, body := s.get(victim, "/signup/verify?t="+link[1]); !strings.Contains(body, `name="password"`) {
		t.Fatal("the confirmation page doesn't ask for a password")
	}
	resp, _ = s.post(victim, "/signup/verify", url.Values{"t": {link[1]}, "password": {"short"}})
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("short password: %d", resp.StatusCode)
	}
	resp, _ = s.post(victim, "/signup/verify", url.Values{"t": {link[1]}, "password": {"victim-password"}})
	wantRedirect(t, resp, "/")

	resp, _ = s.post(s.browser(), "/login", url.Values{"email": {"victim@example.com"}, "password": {"attacker-password"}})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("attacker's password worked: %d", resp.StatusCode)
	}
	resp, _ = s.post(s.browser(), "/login", url.Values{"email": {"victim@example.com"}, "password": {"victim-password"}})
	wantRedirect(t, resp, "/")
}

func TestSignupDoesNotOverwriteExistingPassword(t *testing.T) {
	s := newSite(t, true)
	s.setUpWithPassword("owner@example.com", "original-password")

	attacker := s.browser()
	resp, body := s.post(attacker, "/signup", url.Values{"email": {"owner@example.com"}})
	// Same page as for a new address (no enumeration).
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Check your email") {
		t.Fatalf("existing account signup: %d", resp.StatusCode)
	}
	// The owner is told to sign in instead; there's nothing to confirm.
	mailBody := s.mail.last(t, "owner@example.com")
	if codeInEmail.MatchString(mailBody) || linkInEmail.MatchString(mailBody) || !strings.Contains(mailBody, s.url+"/login/reset") {
		t.Fatalf("existing account email:\n%s", mailBody)
	}
	for _, code := range []string{"000000", "123456"} {
		resp, _ = s.post(attacker, "/signup/code", url.Values{"code": {code}, "password": {"attacker-password"}})
		if resp.StatusCode == http.StatusSeeOther {
			t.Fatal("a guessed code signed in")
		}
	}

	resp, _ = s.post(s.browser(), "/login", url.Values{"email": {"owner@example.com"}, "password": {"attacker-password"}})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("attacker password worked: %d", resp.StatusCode)
	}
	resp, _ = s.post(s.browser(), "/login", url.Values{"email": {"owner@example.com"}, "password": {"original-password"}})
	wantRedirect(t, resp, "/")
}

func TestPasswordResetFlow(t *testing.T) {
	s := newSite(t, false)
	owner := s.setUpWithPassword("me@example.com", "old-password")

	// Unknown address looks identical and sends no email.
	_, body := s.post(s.browser(), "/login/reset", url.Values{"email": {"nobody@example.com"}})
	if !strings.Contains(body, "Check your email") {
		t.Fatal("reset page differs for unknown address")
	}
	if len(s.mail.sent["nobody@example.com"]) != 0 {
		t.Fatal("reset email sent for unknown address")
	}

	// Known address gets a reset link; a too-short password doesn't burn the link.
	b := s.browser()
	s.post(b, "/login/reset", url.Values{"email": {"me@example.com"}})
	mailBody := s.mail.last(t, "me@example.com")
	linkMatch := linkInEmail.FindStringSubmatch(mailBody)
	if linkMatch == nil {
		t.Fatalf("no reset link in:\n%s", mailBody)
	}
	resp, _ := s.get(b, "/login/reset/verify?t="+linkMatch[1])
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reset verify form: %d", resp.StatusCode)
	}
	resp, _ = s.post(b, "/login/reset/verify", url.Values{"t": {linkMatch[1]}, "password": {"short"}})
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("short reset password: %d", resp.StatusCode)
	}
	resp, _ = s.post(b, "/login/reset/verify", url.Values{"t": {linkMatch[1]}, "password": {"brand-new-password"}})
	wantRedirect(t, resp, "/")

	// Old session was revoked; new password works, old password fails.
	resp, _ = s.get(owner, "/devices")
	wantRedirect(t, resp, "/login")
	resp, _ = s.post(s.browser(), "/login", url.Values{"email": {"me@example.com"}, "password": {"old-password"}})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("old password still works: %d", resp.StatusCode)
	}
	resp, _ = s.post(s.browser(), "/login", url.Values{"email": {"me@example.com"}, "password": {"brand-new-password"}})
	wantRedirect(t, resp, "/")
}

func TestSettingsChangePassword(t *testing.T) {
	s := newSite(t, false)
	owner := s.setUpWithPassword("me@example.com", "first-password")
	other := s.browser()
	resp, _ := s.post(other, "/login", url.Values{"email": {"me@example.com"}, "password": {"first-password"}})
	wantRedirect(t, resp, "/")

	// Wrong current password is rejected.
	resp, body := s.post(owner, "/settings/password", url.Values{"current": {"wrong-pass"}, "password": {"second-password"}})
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(body, "Current password") {
		t.Fatalf("wrong current password: %d", resp.StatusCode)
	}

	// Valid change keeps this browser signed in and signs out other browsers.
	resp, _ = s.post(owner, "/settings/password", url.Values{"current": {"first-password"}, "password": {"second-password"}})
	wantRedirect(t, resp, "/settings?did=password")
	resp, body = s.get(owner, "/settings?did=password")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Password updated.") {
		t.Fatalf("settings after password update: %d", resp.StatusCode)
	}
	resp, _ = s.get(other, "/devices")
	wantRedirect(t, resp, "/login")
}

// A flood of made-up keys can't stop the limiter counting a real one.
func TestRateLimiterEvictsTheQuietestKey(t *testing.T) {
	l := newRateLimiter(3, time.Minute, 100)
	for i := range 100 {
		l.add(fmt.Sprint("made-up-", i))
	}
	for range 3 {
		l.add("victim")
	}
	if !l.blocked("victim") {
		t.Fatal("the victim's failures went uncounted once the limiter was full")
	}
	if len(l.hits) > 100 {
		t.Fatalf("tracking %d keys, cap is 100", len(l.hits))
	}
	if _, ok := l.hits["made-up-0"]; ok {
		t.Fatal("the quietest key wasn't the one evicted")
	}
	for i := range 200 {
		l.add(fmt.Sprint("more-", i))
		l.add("victim") // the victim keeps trying, so it stays recent
	}
	if !l.blocked("victim") {
		t.Fatal("the victim was evicted while active")
	}

	if !l.allow("x") || !l.allow("x") || !l.allow("x") || l.allow("x") {
		t.Fatal("allow should let three through, then refuse")
	}
	l.reset("x")
	if l.blocked("x") {
		t.Fatal("reset didn't forget")
	}
}

func TestClientIP(t *testing.T) {
	for _, c := range []struct {
		remote  string
		headers map[string]string
		trust   bool
		want    string
	}{
		{"203.0.113.5:1234", nil, false, "203.0.113.5"},
		{"203.0.113.5:1234", map[string]string{"X-Forwarded-For": "198.51.100.1"}, false, "203.0.113.5"},
		{"[2001:db8::1]:443", nil, false, "2001:db8::1"},
		{"10.0.0.1:1", map[string]string{"CF-Connecting-IP": "198.51.100.1", "X-Real-IP": "198.51.100.2"}, true, "198.51.100.1"},
		{"10.0.0.1:1", map[string]string{"X-Real-IP": "198.51.100.2", "X-Forwarded-For": "198.51.100.3"}, true, "198.51.100.2"},
		{"10.0.0.1:1", map[string]string{"X-Forwarded-For": " 198.51.100.3 , 10.0.0.2"}, true, "198.51.100.3"},
		{"10.0.0.1:1", map[string]string{"X-Forwarded-For": "not-an-ip"}, true, "10.0.0.1"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		for k, v := range c.headers {
			r.Header.Set(k, v)
		}
		if got := clientIP(r, c.trust); got != c.want {
			t.Errorf("%s %v trust=%v: got %q, want %q", c.remote, c.headers, c.trust, got, c.want)
		}
	}
	// One IPv6 /64 counts as one client.
	a, b := httptest.NewRequest("GET", "/", nil), httptest.NewRequest("GET", "/", nil)
	a.RemoteAddr, b.RemoteAddr = "[2001:db8:1:2::1]:1", "[2001:db8:1:2:ffff::9]:1"
	if rateKey(a, false) != rateKey(b, false) {
		t.Fatalf("%s and %s count separately", rateKey(a, false), rateKey(b, false))
	}
}

// Guessing across many addresses from one IP runs into the per-IP limit.
func TestPasswordSignInRateLimitPerIP(t *testing.T) {
	s := newSite(t, false)
	s.setUpWithPassword("me@example.com", "hunter2222")
	b := s.browser()
	for i := range maxPasswordFailuresIP {
		resp, _ := s.post(b, "/login", url.Values{"email": {fmt.Sprintf("guess%d@example.com", i)}, "password": {"wrongpass"}})
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 before limit, got %d", resp.StatusCode)
		}
	}
	resp, body := s.post(b, "/login", url.Values{"email": {"me@example.com"}, "password": {"hunter2222"}})
	if resp.StatusCode != http.StatusTooManyRequests || !strings.Contains(body, "Too many failed attempts") {
		t.Fatalf("over the per-IP limit: %d", resp.StatusCode)
	}
}

func TestEmailLimits(t *testing.T) {
	s := startSite(t, func(c *Config) { c.Registration, c.TrustProxy = true, true })
	s.setUp("me@example.com")
	send := func(ip, path string, i int) (int, string) {
		form := url.Values{"email": {fmt.Sprintf("someone%d@example.com", i)}}
		req, _ := http.NewRequest("POST", s.url+path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", s.url)
		req.Header.Set("X-Real-IP", ip)
		resp, err := s.browser().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	paths := []string{"/login/email", "/login/reset", "/signup"}
	for i := range mailsPerIP {
		if code, _ := send("198.51.100.1", paths[i%len(paths)], i); code != http.StatusOK {
			t.Fatalf("email %d: %d", i, code)
		}
	}
	for _, path := range paths {
		if code, body := send("198.51.100.1", path, 0); code != http.StatusTooManyRequests || !strings.Contains(body, "from your network") {
			t.Fatalf("%s over the per-IP limit: %d", path, code)
		}
	}
	// Refused requests don't count, so the server has sent mailsPerIP.
	for i := mailsPerIP; i < mailsPerHour; i++ {
		if code, _ := send(fmt.Sprintf("203.0.113.%d", i), "/login/email", i); code != http.StatusOK {
			t.Fatalf("email %d: %d", i, code)
		}
	}
	if code, body := send("192.0.2.1", "/login/email", 0); code != http.StatusTooManyRequests || !strings.Contains(body, "too many emails this hour") {
		t.Fatalf("over the server's limit: %d", code)
	}
}

// signUp makes an account through the sign-up form and returns its
// signed-in browser.
func (s *site) signUp(email, password string) *http.Client {
	s.t.Helper()
	b := s.browser()
	s.post(b, "/signup", url.Values{"email": {email}})
	m := codeInEmail.FindStringSubmatch(s.mail.last(s.t, email))
	resp, _ := s.post(b, "/signup/code", url.Values{"code": {m[1] + m[2]}, "password": {password}})
	wantRedirect(s.t, resp, "/")
	return b
}

func TestDeleteAccount(t *testing.T) {
	s := newSite(t, true)
	owner := s.setUp("owner@example.com")
	if _, body := s.get(owner, "/settings"); strings.Contains(body, "/settings/delete") {
		t.Fatal("the owner is offered to delete their account")
	}
	resp, _ := s.post(owner, "/settings/delete", nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("deleting the owner: %d", resp.StatusCode)
	}

	b := s.signUp("leo@example.com", "leo-password")
	token := s.pairOver(b, "Leo PC")
	if _, body := s.get(b, "/settings"); !strings.Contains(body, "/settings/delete") {
		t.Fatal("no way to delete the account in settings")
	}
	resp, _ = s.post(b, "/settings/delete", url.Values{"current": {"wrong-password"}})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong password: %d", resp.StatusCode)
	}
	resp, _ = s.post(b, "/settings/delete", url.Values{"current": {"leo-password"}})
	wantRedirect(t, resp, "/login")

	if _, err := s.store.AccountByEmail(context.Background(), "leo@example.com"); err == nil {
		t.Fatal("the account is still there")
	}
	resp, _ = s.get(b, "/settings")
	wantRedirect(t, resp, "/login")
	if got := blobRequest(t, "HEAD", s.srv.URL+"/api/v1/blobs/"+strings.Repeat("0", 64), token, nil); got != http.StatusUnauthorized {
		t.Fatalf("the deleted account's device still works: %d", got)
	}
}

func TestChangingPasswordCanUnlinkDevices(t *testing.T) {
	s := newSite(t, false)
	owner := s.setUpWithPassword("me@example.com", "first-password")
	token := s.pairOver(owner, "My PC")
	blob := s.srv.URL + "/api/v1/blobs/" + strings.Repeat("0", 64)

	// Unchecked, the device stays linked.
	resp, _ := s.post(owner, "/settings/password", url.Values{"current": {"first-password"}, "password": {"second-password"}})
	wantRedirect(t, resp, "/settings?did=password")
	if got := blobRequest(t, "HEAD", blob, token, nil); got != http.StatusNotFound {
		t.Fatalf("device after a plain password change: %d", got)
	}
	resp, _ = s.post(owner, "/settings/password", url.Values{"current": {"second-password"}, "password": {"third-password"}, "revoke": {"1"}})
	wantRedirect(t, resp, "/settings?did=password")
	if got := blobRequest(t, "HEAD", blob, token, nil); got != http.StatusUnauthorized {
		t.Fatalf("device after unlinking: %d", got)
	}
}

func TestDownloadName(t *testing.T) {
	w := httptest.NewRecorder()
	l := store.Line{GameID: "switch:0100F2C0115B6000", PlayerName: `Zoë "a/b\c"`}
	if err := writeDownload(w, httptest.NewRequest("GET", "/", nil), nil, nil, l, store.Snapshot{ID: 3}, ""); err != nil {
		t.Fatal(err)
	}
	_, params, err := mime.ParseMediaType(w.Header().Get("Content-Disposition"))
	if want := `switch-0100F2C0115B6000-Zoë "a-b-c"-3.zip`; err != nil || params["filename"] != want {
		t.Fatalf("Content-Disposition %q: filename %q, %v", w.Header().Get("Content-Disposition"), params["filename"], err)
	}
}

func TestPlayerNames(t *testing.T) {
	s := newSite(t, false)
	owner := s.setUp("me@example.com")
	resp, body := s.post(owner, "/players", url.Values{"name": {"bell\a"}})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "up to 64 characters") {
		t.Fatalf("control character in a player name: %d", resp.StatusCode)
	}
	resp, _ = s.post(owner, "/players", url.Values{"name": {"Kid"}})
	wantRedirect(t, resp, "/devices")
}
