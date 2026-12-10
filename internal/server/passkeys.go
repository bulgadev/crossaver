package server

// Passkeys.
//
// A passkey signs someone in with their device's screen lock (a
// fingerprint, a face, a PIN) instead of an email. Adding one happens on
// the account page, or on the page offered after an email sign-in.
//
// The WebAuthn checks (attestation parsing, signatures, origins, flags)
// are github.com/go-webauthn/webauthn. This file holds what's specific to
// crossaver: which server address passkeys are tied to, the short-lived
// state between a ceremony's two requests, and storage.
//
// Browsers only offer passkeys to a page served over HTTPS, or from
// localhost, and a passkey is tied to the domain it was made on. So the
// server offers them only when it knows its own address (CROSSAVER_URL),
// and that address is HTTPS or localhost.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/bulgadev/crossaver/internal/store"
)

const (
	// ceremonyTTL is how long someone has between asking to add or use a
	// passkey and their device answering.
	ceremonyTTL = 5 * time.Minute
	// maxCeremonies caps the ceremonies held in memory. Starting a sign-in
	// needs no account, so without a cap anyone could fill memory. Past
	// it, the oldest ceremony makes room (see begin).
	maxCeremonies = 10_000
)

type passkeys struct {
	wa *webauthn.WebAuthn

	mu         sync.Mutex
	ceremonies map[string]ceremony
}

// ceremony is the server's half of one passkey exchange: the challenge
// the device must sign, and for adding a passkey, whose it will be.
type ceremony struct {
	account int64 // 0 when signing in, before the account is known
	data    webauthn.SessionData
	expires time.Time
}

// passkeyRP works out the relying party (the domain passkeys are tied to)
// from the server's address. ok is false when browsers won't allow
// passkeys there.
func passkeyRP(baseURL string) (id, origin string, ok bool) {
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" {
		return "", "", false
	}
	host := u.Hostname()
	if u.Scheme != "https" && host != "localhost" {
		return "", "", false
	}
	return host, u.Scheme + "://" + u.Host, true
}

// newPasskeys returns nil when passkeys can't work at baseURL.
func newPasskeys(baseURL string) (*passkeys, error) {
	id, origin, ok := passkeyRP(baseURL)
	if !ok {
		return nil, nil
	}
	wa, err := webauthn.New(&webauthn.Config{
		RPID:          id,
		RPDisplayName: "crossaver",
		RPOrigins:     []string{origin},
	})
	if err != nil {
		return nil, err
	}
	return &passkeys{wa: wa, ceremonies: map[string]ceremony{}}, nil
}

func (k *passkeys) begin(account int64, data *webauthn.SessionData) string {
	k.mu.Lock()
	defer k.mu.Unlock()
	now := time.Now()
	for id, c := range k.ceremonies {
		if now.After(c.expires) {
			delete(k.ceremonies, id)
		}
	}
	if len(k.ceremonies) >= maxCeremonies {
		// Evict the oldest sign-in, so a flood of sign-in starts only
		// pushes out other sign-ins, never a signed-in account adding a
		// passkey. Only if every ceremony is an add does the oldest add go.
		var oldest, oldestSignIn string
		for id, c := range k.ceremonies {
			if oldest == "" || c.expires.Before(k.ceremonies[oldest].expires) {
				oldest = id
			}
			if c.account == 0 && (oldestSignIn == "" || c.expires.Before(k.ceremonies[oldestSignIn].expires)) {
				oldestSignIn = id
			}
		}
		if oldestSignIn != "" {
			oldest = oldestSignIn
		}
		delete(k.ceremonies, oldest)
	}
	id := rand.Text()
	k.ceremonies[id] = ceremony{account: account, data: *data, expires: now.Add(ceremonyTTL)}
	return id
}

// take returns a ceremony and forgets it: each challenge is answered once.
func (k *passkeys) take(id string, account int64) (webauthn.SessionData, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	c, ok := k.ceremonies[id]
	delete(k.ceremonies, id)
	if !ok || time.Now().After(c.expires) || c.account != account {
		return webauthn.SessionData{}, false
	}
	return c.data, true
}

// passkeyUser is an account as go-webauthn sees it.
type passkeyUser struct {
	account store.Account
	handle  []byte
	creds   []webauthn.Credential
}

func (u *passkeyUser) WebAuthnID() []byte                         { return u.handle }
func (u *passkeyUser) WebAuthnName() string                       { return u.account.Email }
func (u *passkeyUser) WebAuthnDisplayName() string                { return u.account.Email }
func (u *passkeyUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }

func (p *panel) passkeyUser(ctx context.Context, a store.Account) (*passkeyUser, error) {
	handle, err := p.Store.UserHandle(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	keys, err := p.Store.Passkeys(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	u := &passkeyUser{account: a, handle: handle}
	for _, k := range keys {
		var c webauthn.Credential
		if err := json.Unmarshal(k.Credential, &c); err != nil {
			return nil, err
		}
		u.creds = append(u.creds, c)
	}
	return u, nil
}

// passkeyAnswer is what the passkey endpoints send the page's script.
type passkeyAnswer struct {
	Ceremony  string `json:"ceremony,omitempty"`
	PublicKey any    `json:"publicKey,omitempty"`
	Next      string `json:"next,omitempty"`
	Message   string `json:"message,omitempty"`
}

func (p *panel) passkeyFail(w http.ResponseWriter, r *http.Request, status int, message string, err error) {
	if err != nil {
		p.Log.Warn("passkey", "path", r.URL.Path, "error", err)
	}
	writeJSON(w, status, passkeyAnswer{Message: message})
}

const (
	passkeyRetry   = "That didn't work. Try again, or use your password."
	passkeyExpired = "That took too long. Try again."
)

// addPasskeyStart begins adding a passkey to the signed-in account.
func (p *panel) addPasskeyStart(w http.ResponseWriter, r *http.Request, a store.Account) {
	if p.keys == nil {
		http.NotFound(w, r)
		return
	}
	u, err := p.passkeyUser(r.Context(), a)
	if err != nil {
		p.passkeyFail(w, r, http.StatusInternalServerError, "Something went wrong. The server's log has the details.", err)
		return
	}
	var exclude []protocol.CredentialDescriptor
	for _, c := range u.creds {
		exclude = append(exclude, c.Descriptor())
	}
	creation, data, err := p.keys.wa.BeginRegistration(u,
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			ResidentKey:      protocol.ResidentKeyRequirementRequired,
			UserVerification: protocol.VerificationRequired,
		}),
		webauthn.WithExclusions(exclude),
	)
	if err != nil {
		p.passkeyFail(w, r, http.StatusServiceUnavailable, passkeyRetry, err)
		return
	}
	writeJSON(w, http.StatusOK, passkeyAnswer{Ceremony: p.keys.begin(a.ID, data), PublicKey: creation.Response})
}

// addPasskey checks the new passkey and keeps it.
func (p *panel) addPasskey(w http.ResponseWriter, r *http.Request, a store.Account) {
	if p.keys == nil {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	data, ok := p.keys.take(r.URL.Query().Get("ceremony"), a.ID)
	if !ok {
		p.passkeyFail(w, r, http.StatusBadRequest, passkeyExpired, nil)
		return
	}
	parsed, err := protocol.ParseCredentialCreationResponseBody(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil {
		p.passkeyFail(w, r, http.StatusBadRequest, passkeyRetry, err)
		return
	}
	u, err := p.passkeyUser(ctx, a)
	if err != nil {
		p.passkeyFail(w, r, http.StatusInternalServerError, passkeyRetry, err)
		return
	}
	cred, err := p.keys.wa.CreateCredential(u, data, parsed)
	if err != nil {
		p.passkeyFail(w, r, http.StatusBadRequest, passkeyRetry, err)
		return
	}
	blob, err := json.Marshal(cred)
	if err == nil {
		err = p.Store.AddPasskey(ctx, a.ID, cred.ID, passkeyName(r.UserAgent(), cred.Authenticator.Attachment), blob)
	}
	if errors.Is(err, store.ErrPasskeyExists) {
		p.passkeyFail(w, r, http.StatusConflict, "That passkey is already added.", nil)
		return
	}
	if err != nil {
		p.passkeyFail(w, r, http.StatusInternalServerError, passkeyRetry, err)
		return
	}
	p.Log.Info("passkey added", "account", a.ID)
	writeJSON(w, http.StatusOK, passkeyAnswer{Next: "/settings"})
}

// passkeyName labels a new passkey in the account's list. Passkeys have
// no name of their own, so it's the kind of device it was added on.
func passkeyName(userAgent string, attachment protocol.AuthenticatorAttachment) string {
	if attachment == protocol.CrossPlatform {
		return "Phone or security key"
	}
	for _, d := range []struct{ token, name string }{
		{"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Android", "Android"}, {"CrOS", "Chromebook"},
		{"Macintosh", "Mac"}, {"Windows", "Windows"}, {"Linux", "Linux"},
	} {
		if strings.Contains(userAgent, d.token) {
			return d.name
		}
	}
	return "Passkey"
}

// passkeySignInStart begins a sign-in. It asks for any passkey for this
// server, so nobody types an email first.
func (p *panel) passkeySignInStart(w http.ResponseWriter, r *http.Request) {
	if p.keys == nil {
		http.NotFound(w, r)
		return
	}
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	if !p.passkeyStarts.allow(rateKey(r, p.TrustProxy)) {
		p.passkeyFail(w, r, http.StatusTooManyRequests, "Too many tries. Wait a minute and try again.", nil)
		return
	}
	assertion, data, err := p.keys.wa.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		p.passkeyFail(w, r, http.StatusServiceUnavailable, passkeyRetry, err)
		return
	}
	writeJSON(w, http.StatusOK, passkeyAnswer{Ceremony: p.keys.begin(0, data), PublicKey: assertion.Response})
}

// passkeySignIn checks the device's answer and starts a session.
func (p *panel) passkeySignIn(w http.ResponseWriter, r *http.Request) {
	if p.keys == nil {
		http.NotFound(w, r)
		return
	}
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	ctx := r.Context()
	q := r.URL.Query()
	data, ok := p.keys.take(q.Get("ceremony"), 0)
	if !ok {
		p.passkeyFail(w, r, http.StatusBadRequest, passkeyExpired, nil)
		return
	}
	parsed, err := protocol.ParseCredentialRequestResponseBody(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil {
		p.passkeyFail(w, r, http.StatusBadRequest, passkeyRetry, err)
		return
	}

	// The passkey names itself (its credential id) and its account (the
	// user handle). Both must agree with what was stored when it was
	// added; the signature check that follows uses the stored public key.
	var account store.Account
	findUser := func(rawID, handle []byte) (webauthn.User, error) {
		k, err := p.Store.PasskeyByID(ctx, rawID)
		if err != nil {
			return nil, err
		}
		a, err := p.Store.AccountByUserHandle(ctx, handle)
		if err != nil || a.ID != k.AccountID {
			return nil, errors.New("the passkey's user handle doesn't match its account")
		}
		account = a
		return p.passkeyUser(ctx, a)
	}
	_, cred, err := p.keys.wa.ValidatePasskeyLogin(findUser, data, parsed)
	if errors.Is(err, store.ErrNotFound) || (err != nil && account.ID == 0) {
		p.passkeyFail(w, r, http.StatusUnauthorized,
			"This server doesn't know that passkey. It may have been removed from your account.", err)
		return
	}
	if err != nil {
		p.passkeyFail(w, r, http.StatusUnauthorized, passkeyRetry, err)
		return
	}
	// A signature counter that went backwards means two copies of a
	// hardware key's secret exist. Synced passkeys don't count, so this
	// only ever trips for security keys.
	if cred.Authenticator.CloneWarning {
		p.passkeyFail(w, r, http.StatusUnauthorized,
			"This security key looks like it was copied, so it wasn't accepted. Sign in another way, and remove the key from your account.",
			errors.New("signature counter went backwards"))
		return
	}
	blob, err := json.Marshal(cred)
	if err == nil {
		err = p.Store.UsePasskey(ctx, cred.ID, blob)
	}
	if err == nil {
		err = p.setSession(w, r, account)
	}
	if err != nil {
		p.passkeyFail(w, r, http.StatusInternalServerError, passkeyRetry, err)
		return
	}
	writeJSON(w, http.StatusOK, passkeyAnswer{Next: safeNext(q.Get("next"))})
}

// passkeyPathID and passkeyID put a credential id in a URL and back.
func passkeyPathID(k store.Passkey) string { return base64.RawURLEncoding.EncodeToString(k.ID) }

// passkeyID decodes the id in /passkeys/{id}/remove.
func passkeyID(r *http.Request) ([]byte, error) {
	id, err := base64.RawURLEncoding.DecodeString(r.PathValue("id"))
	if err != nil || len(id) == 0 {
		return nil, store.ErrNotFound
	}
	return id, nil
}

func (p *panel) removePasskey(w http.ResponseWriter, r *http.Request, a store.Account) {
	id, err := passkeyID(r)
	if err == nil {
		err = p.Store.RemovePasskey(r.Context(), a.ID, id)
	}
	if err != nil {
		p.fail(w, r, err)
		return
	}
	p.Log.Info("passkey removed", "account", a.ID)
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}

func (p *panel) settings(w http.ResponseWriter, r *http.Request, a store.Account) {
	keys, err := p.Store.Passkeys(r.Context(), a.ID)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	ids, err := p.Store.Identities(r.Context(), a.ID)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	tokens, err := p.Store.AccessTokens(r.Context(), a.ID)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	notice := ""
	if r.URL.Query().Get("did") == "password" {
		notice = "Password updated."
	}
	p.render(w, r, settingsPage(a, keys, p.keys != nil, ids, tokens, notice))
}
