package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// fakeProvider is an OAuth provider for tests: it issues codes, checks
// the token request the way Google and GitHub do, and answers userinfo.
type fakeProvider struct {
	t   *testing.T
	srv *httptest.Server

	mu    sync.Mutex
	codes map[string]fakeGrant // code → grant
	users map[string]fakeGrant // access token → grant
}

type fakeGrant struct {
	challenge, redirect string
	sub, email          string
	verified            bool
}

func newFakeProvider(t *testing.T) *fakeProvider {
	f := &fakeProvider{t: t, codes: map[string]fakeGrant{}, users: map[string]fakeGrant{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		g, ok := f.codes[r.FormValue("code")]
		delete(f.codes, r.FormValue("code"))
		switch {
		case !ok:
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
		case r.FormValue("client_id") != "id" || r.FormValue("client_secret") != "secret":
			http.Error(w, `{"error":"invalid_client"}`, http.StatusUnauthorized)
		case r.FormValue("redirect_uri") != g.redirect:
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
		case pkceChallenge(r.FormValue("code_verifier")) != g.challenge:
			http.Error(w, `{"error":"invalid_grant","error_description":"PKCE"}`, http.StatusBadRequest)
		default:
			token := "tok-" + g.sub
			f.users[token] = g
			json.NewEncoder(w).Encode(map[string]string{"access_token": token, "token_type": "Bearer"})
		}
	})
	mux.HandleFunc("GET /userinfo", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		g, ok := f.users[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
		if !ok {
			http.Error(w, "", http.StatusUnauthorized)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"sub": g.sub, "email": g.email, "email_verified": g.verified})
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeProvider) provider() *OAuthProvider {
	return &OAuthProvider{
		ID: "google", Name: "Google", ClientID: "id", ClientSecret: "secret",
		authURL: f.srv.URL + "/authorize", tokenURL: f.srv.URL + "/token", scope: "openid email",
		identify: googleUser(f.srv.URL + "/userinfo"),
	}
}

// approve plays the person signing in at the provider: it reads the
// authorization request and returns the redirect back to crossaver.
func (f *fakeProvider) approve(authorize string, sub, email string, verified bool) string {
	f.t.Helper()
	u, err := url.Parse(authorize)
	if err != nil || !strings.HasPrefix(authorize, f.srv.URL+"/authorize?") {
		f.t.Fatalf("not sent to the provider: %q", authorize)
	}
	q := u.Query()
	if q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || q.Get("client_id") != "id" {
		f.t.Fatalf("authorization request: %v", q)
	}
	code := "code-" + sub
	f.mu.Lock()
	f.codes[code] = fakeGrant{challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri"), sub: sub, email: email, verified: verified}
	f.mu.Unlock()
	return q.Get("redirect_uri") + "?" + url.Values{"code": {code}, "state": {q.Get("state")}}.Encode()
}

func newOAuthSite(t *testing.T, registration bool) (*site, *fakeProvider) {
	f := newFakeProvider(t)
	s := startSite(t, func(c *Config) {
		c.Registration, c.Providers = registration, []*OAuthProvider{f.provider()}
	})
	return s, f
}

// signInWithGoogle runs the whole round trip in browser b and returns the
// final response from crossaver.
func (s *site) signInWithGoogle(b *http.Client, f *fakeProvider, sub, email, next string) (*http.Response, string) {
	s.t.Helper()
	resp, _ := s.get(b, "/login/google?next="+url.QueryEscape(next))
	if resp.StatusCode != http.StatusSeeOther {
		s.t.Fatalf("start: %d", resp.StatusCode)
	}
	back := f.approve(resp.Header.Get("Location"), sub, email, true)
	return s.get(b, strings.TrimPrefix(back, s.url))
}

func TestSignInWithGoogle(t *testing.T) {
	s, f := newOAuthSite(t, false)
	s.setUp("me@example.com")

	if _, page := s.get(s.browser(), "/login"); !strings.Contains(page, "Continue with Google") {
		t.Fatal("the sign-in page has no Google button")
	}

	// The owner's Google account has the same address: it signs in, to
	// where they were going, and with no passkey offer in between.
	b := s.browser()
	resp, _ := s.signInWithGoogle(b, f, "g-owner", "Me@Example.com", "/devices")
	wantRedirect(t, resp, "/devices")
	if resp.Header.Get("Location") != "/devices" {
		t.Fatalf("went to %s", resp.Header.Get("Location"))
	}
	if resp, _ := s.get(b, "/devices"); resp.StatusCode != http.StatusOK {
		t.Fatalf("after Google sign-in: %d", resp.StatusCode)
	}

	// Registration is closed: someone else is turned away, with no account.
	resp, page := s.signInWithGoogle(s.browser(), f, "g-zoe", "zoe@example.com", "/")
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(page, "no account for zoe@example.com") {
		t.Fatalf("stranger: %d", resp.StatusCode)
	}
	if _, err := s.store.AccountByEmail(context.Background(), "zoe@example.com"); err == nil {
		t.Fatal("an account was made with registration closed")
	}
}

func TestGoogleSignInOpensAccounts(t *testing.T) {
	s, f := newOAuthSite(t, true)
	s.setUp("me@example.com")
	b := s.browser()
	resp, _ := s.signInWithGoogle(b, f, "g-zoe", "zoe@example.com", "/")
	wantRedirect(t, resp, "/")
	a, err := s.store.AccountByEmail(context.Background(), "zoe@example.com")
	if err != nil || a.Owner {
		t.Fatalf("new account: %+v, %v", a, err)
	}
}

func TestGoogleSignInRefusals(t *testing.T) {
	s, f := newOAuthSite(t, true)
	s.setUp("me@example.com")

	// A callback with a state this browser didn't start: someone trying
	// to sign the victim's browser in to the attacker's account.
	b := s.browser()
	resp, _ := s.get(b, "/login/google")
	back := f.approve(resp.Header.Get("Location"), "g-1", "me@example.com", true)
	if resp, _ := s.get(s.browser(), strings.TrimPrefix(back, s.url)); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("callback in another browser: %d", resp.StatusCode)
	}
	forged := strings.Replace(back, "state=", "state=x", 1)
	if resp, _ := s.get(b, strings.TrimPrefix(forged, s.url)); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("wrong state: %d", resp.StatusCode)
	}

	// Cancelling at Google.
	b = s.browser()
	s.get(b, "/login/google")
	if resp, page := s.get(b, "/login/google/callback?error=access_denied"); resp.StatusCode != http.StatusUnauthorized ||
		!strings.Contains(page, "Google sign-in was cancelled") {
		t.Fatalf("cancelled: %d", resp.StatusCode)
	}

	// An address Google hasn't verified proves nothing.
	b = s.browser()
	resp, _ = s.get(b, "/login/google")
	back = f.approve(resp.Header.Get("Location"), "g-2", "me@example.com", false)
	if resp, page := s.get(b, strings.TrimPrefix(back, s.url)); resp.StatusCode != http.StatusForbidden ||
		!strings.Contains(page, "verified email") {
		t.Fatalf("unverified email: %d", resp.StatusCode)
	}

	// A code alone is useless without the verifier, which never left the
	// server: the provider refuses the exchange.
	b = s.browser()
	resp, _ = s.get(b, "/login/google")
	back = f.approve(resp.Header.Get("Location"), "g-3", "me@example.com", true)
	f.mu.Lock()
	g := f.codes["code-g-3"]
	g.challenge = pkceChallenge("someone else's verifier")
	f.codes["code-g-3"] = g
	f.mu.Unlock()
	if resp, _ := s.get(b, strings.TrimPrefix(back, s.url)); resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("code without its verifier: %d", resp.StatusCode)
	}

	if resp, _ := s.get(b, "/login/gitlab"); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unconfigured provider: %d", resp.StatusCode)
	}
}

func TestGitHubUser(t *testing.T) {
	var emails string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/user":
			w.Write([]byte(`{"id": 583231, "login": "octocat", "email": "public@example.com"}`))
		case "/user/emails":
			w.Write([]byte(emails))
		}
	}))
	defer api.Close()
	identify := githubUser(api.URL)

	emails = `[{"email":"old@example.com","primary":false,"verified":true},
	           {"email":"octo@example.com","primary":true,"verified":true}]`
	sub, email, err := identify(context.Background(), api.Client(), "tok")
	if err != nil || sub != "583231" || email != "octo@example.com" {
		t.Fatalf("got %q %q %v", sub, email, err)
	}

	emails = `[{"email":"octo@example.com","primary":true,"verified":false}]`
	if _, _, err := identify(context.Background(), api.Client(), "tok"); !errors.Is(err, errUnverified) {
		t.Fatalf("unverified primary: %v", err)
	}
}
