package server

// Signing in with Google or GitHub.
//
// This is the OAuth 2.0 authorization code flow with PKCE (RFC 7636),
// written out rather than taken from a library because it's short:
//
//  1. GET /login/{provider} makes a random state and PKCE verifier, keeps
//     them in a cookie, and sends the browser to the provider.
//  2. The provider sends the browser back to /login/{provider}/callback
//     with a code and the state. The state must match the cookie, which
//     stops another site from finishing a sign-in in this browser.
//  3. The server trades the code (and the verifier) for an access token,
//     server to server, then asks the provider's API for the user's id and
//     a verified email address.
//
// Nothing the browser carries back is trusted for identity: the id and
// email come from the provider's API over TLS, with a token only this
// server could get. So there are no ID token signatures to check.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/bulgadev/crossaver/internal/store"
)

// OAuthProvider is a sign-in provider configured with this server's
// client id and secret.
type OAuthProvider struct {
	ID   string // in URLs and the database: "google", "github"
	Name string // on the button: "Google"

	ClientID, ClientSecret string

	authURL, tokenURL string
	scope             string
	extraAuth         url.Values // provider-specific parameters for step 1
	// identify fetches the user's id and a verified email address.
	identify func(ctx context.Context, c *http.Client, token string) (subject, email string, err error)
}

// Google returns the Google provider. Create the client at
// console.cloud.google.com under APIs & Services, Credentials, as a "Web
// application", with <CROSSAVER_URL>/login/google/callback as its
// redirect URI.
func Google(clientID, clientSecret string) *OAuthProvider {
	return &OAuthProvider{
		ID: "google", Name: "Google", ClientID: clientID, ClientSecret: clientSecret,
		authURL:  "https://accounts.google.com/o/oauth2/v2/auth",
		tokenURL: "https://oauth2.googleapis.com/token",
		scope:    "openid email",
		// Let people with several Google accounts pick one, rather than
		// silently using whichever is signed in.
		extraAuth: url.Values{"prompt": {"select_account"}},
		identify:  googleUser("https://openidconnect.googleapis.com/v1/userinfo"),
	}
}

func googleUser(userinfoURL string) func(context.Context, *http.Client, string) (string, string, error) {
	return func(ctx context.Context, c *http.Client, token string) (string, string, error) {
		var u struct {
			Sub           string `json:"sub"`
			Email         string `json:"email"`
			EmailVerified bool   `json:"email_verified"`
		}
		if err := getJSON(ctx, c, userinfoURL, token, &u); err != nil {
			return "", "", err
		}
		if !u.EmailVerified {
			return "", "", errUnverified
		}
		return u.Sub, u.Email, nil
	}
}

// GitHub returns the GitHub provider. Create an OAuth app at
// github.com/settings/developers with <CROSSAVER_URL>/login/github/callback
// as its callback URL.
func GitHub(clientID, clientSecret string) *OAuthProvider {
	return &OAuthProvider{
		ID: "github", Name: "GitHub", ClientID: clientID, ClientSecret: clientSecret,
		authURL:  "https://github.com/login/oauth/authorize",
		tokenURL: "https://github.com/login/oauth/access_token",
		scope:    "user:email",
		identify: githubUser("https://api.github.com"),
	}
}

func githubUser(api string) func(context.Context, *http.Client, string) (string, string, error) {
	return func(ctx context.Context, c *http.Client, token string) (string, string, error) {
		var u struct {
			ID int64 `json:"id"`
		}
		if err := getJSON(ctx, c, api+"/user", token, &u); err != nil {
			return "", "", err
		}
		// A GitHub user's public email is optional and unverified; the
		// emails endpoint says which addresses GitHub has verified.
		var emails []struct {
			Email    string `json:"email"`
			Primary  bool   `json:"primary"`
			Verified bool   `json:"verified"`
		}
		if err := getJSON(ctx, c, api+"/user/emails", token, &emails); err != nil {
			return "", "", err
		}
		for _, e := range emails {
			if e.Primary && e.Verified && u.ID != 0 {
				return strconv.FormatInt(u.ID, 10), e.Email, nil
			}
		}
		return "", "", errUnverified
	}
}

var errUnverified = errors.New("the provider has no verified email address for this user")

func getJSON(ctx context.Context, c *http.Client, url, token string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

// oauthCookie carries the state and PKCE verifier from step 1 to step 2.
// It's scoped to /login, lives ten minutes, and SameSite=Lax still sends
// it on the provider's redirect back, which is a top-level GET.
const oauthCookie = "crossaver_oauth"

// oauthClient talks to providers. The timeout keeps a slow provider from
// holding a sign-in request open.
var oauthClient = &http.Client{Timeout: 15 * time.Second}

func (p *panel) provider(r *http.Request) *OAuthProvider {
	for _, pr := range p.Providers {
		if pr.ID == r.PathValue("provider") {
			return pr
		}
	}
	return nil
}

func (p *panel) callbackURL(pr *OAuthProvider) string {
	return p.BaseURL + "/login/" + pr.ID + "/callback"
}

func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// oauthStart is step 1.
func (p *panel) oauthStart(w http.ResponseWriter, r *http.Request) {
	pr := p.provider(r)
	if pr == nil {
		http.NotFound(w, r)
		return
	}
	state, verifier := rand.Text(), rand.Text()+rand.Text()
	next := safeNext(r.URL.Query().Get("next"))
	http.SetCookie(w, &http.Cookie{
		Name: oauthCookie, Value: strings.Join([]string{pr.ID, state, verifier, url.QueryEscape(next)}, "."),
		Path: "/login", MaxAge: 600, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: p.secure(r),
	})
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {pr.ClientID},
		"redirect_uri":          {p.callbackURL(pr)},
		"scope":                 {pr.scope},
		"state":                 {state},
		"code_challenge":        {pkceChallenge(verifier)},
		"code_challenge_method": {"S256"},
	}
	for k, v := range pr.extraAuth {
		q[k] = v
	}
	http.Redirect(w, r, pr.authURL+"?"+q.Encode(), http.StatusSeeOther)
}

// oauthCallback is steps 2 and 3.
func (p *panel) oauthCallback(w http.ResponseWriter, r *http.Request) {
	pr := p.provider(r)
	if pr == nil {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	q := r.URL.Query()
	http.SetCookie(w, &http.Cookie{Name: oauthCookie, Value: "", Path: "/login", MaxAge: -1})

	var state, verifier, next string
	if c, err := r.Cookie(oauthCookie); err == nil {
		parts := strings.Split(c.Value, ".")
		if len(parts) == 4 && parts[0] == pr.ID {
			state, verifier = parts[1], parts[2]
			next, _ = url.QueryUnescape(parts[3])
		}
	}
	next = safeNext(next)
	again := func(status int, message string) {
		w.WriteHeader(status)
		p.render(w, r, loginPage(p.loginOptions(), "", next, message))
	}

	if q.Get("error") != "" {
		// access_denied is someone pressing Cancel at the provider.
		again(http.StatusUnauthorized, pr.Name+" sign-in was cancelled. Try again, or use another way below.")
		return
	}
	if state == "" || subtle.ConstantTimeCompare([]byte(state), []byte(q.Get("state"))) != 1 {
		again(http.StatusBadRequest, "That sign-in didn't start in this browser, or took longer than ten minutes. Try again.")
		return
	}

	token, err := p.oauthToken(ctx, pr, q.Get("code"), verifier)
	var subject, email string
	if err == nil {
		subject, email, err = pr.identify(ctx, oauthClient, token)
	}
	if errors.Is(err, errUnverified) {
		again(http.StatusForbidden, pr.Name+" didn't give a verified email address for that account. Verify one there, or use your email here.")
		return
	}
	if err != nil {
		p.Log.Error("oauth", "provider", pr.ID, "error", err)
		again(http.StatusBadGateway, "Signing in with "+pr.Name+" didn't work just now. Try again, or use another way below.")
		return
	}

	a, err := p.Store.SignInWithIdentity(ctx, pr.ID, subject, email, p.Registration)
	if errors.Is(err, store.ErrNotFound) {
		again(http.StatusForbidden, "There's no account for "+email+" on this server, and it isn't taking new ones. Ask the person who runs it.")
		return
	}
	if err != nil {
		p.fail(w, r, err)
		return
	}
	if err := p.setSession(w, r, a); err != nil {
		p.fail(w, r, err)
		return
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (p *panel) oauthToken(ctx context.Context, pr *OAuthProvider, code, verifier string) (string, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {p.callbackURL(pr)},
		"client_id":     {pr.ClientID},
		"client_secret": {pr.ClientSecret},
		"code_verifier": {verifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, pr.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json") // GitHub answers form-encoded without it
	resp, err := oauthClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var t struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&t); err != nil {
		return "", fmt.Errorf("token response: %s: %w", resp.Status, err)
	}
	if t.AccessToken == "" {
		return "", fmt.Errorf("token response: %s: %q", resp.Status, t.Error)
	}
	return t.AccessToken, nil
}
