package server

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/fxamacker/cbor/v2"
)

// authenticator is a software passkey: it makes the same bytes a phone or
// a security key would, so these tests exercise the real WebAuthn checks.
type authenticator struct {
	key    *ecdsa.PrivateKey
	id     []byte
	handle []byte // the account's user handle, given at registration
	rpID   string
	origin string // where the "browser" says the request came from
}

func newAuthenticator(t *testing.T, siteURL string) *authenticator {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(siteURL)
	id := make([]byte, 16)
	rand.Read(id)
	return &authenticator{key: key, id: id, rpID: u.Hostname(), origin: siteURL}
}

var b64 = base64.RawURLEncoding

// Flags: user present, user verified, backup eligible, backed up: a
// synced passkey, like the ones phones and password managers make.
const authFlags = 0x01 | 0x04 | 0x08 | 0x10

func (a *authenticator) authData(attested bool) []byte {
	rp := sha256.Sum256([]byte(a.rpID))
	d := append([]byte{}, rp[:]...)
	flags := byte(authFlags)
	if attested {
		flags |= 0x40
	}
	d = append(d, flags, 0, 0, 0, 0) // signature counter 0: synced passkeys don't count
	if attested {
		x, y := a.key.X.FillBytes(make([]byte, 32)), a.key.Y.FillBytes(make([]byte, 32))
		cose, _ := cbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: x, -3: y}) // EC2, ES256, P-256
		d = append(d, make([]byte, 16)...)                                     // AAGUID
		d = binary.BigEndian.AppendUint16(d, uint16(len(a.id)))
		d = append(d, a.id...)
		d = append(d, cose...)
	}
	return d
}

func (a *authenticator) clientData(kind, challenge string) []byte {
	b, _ := json.Marshal(map[string]any{"type": kind, "challenge": challenge, "origin": a.origin, "crossOrigin": false})
	return b
}

// create answers navigator.credentials.create().
func (a *authenticator) create(t *testing.T, options map[string]any) map[string]any {
	t.Helper()
	pk := options["publicKey"].(map[string]any)
	user := pk["user"].(map[string]any)
	handle, err := b64.DecodeString(user["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	a.handle = handle
	att, _ := cbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": a.authData(true)})
	return map[string]any{
		"id": b64.EncodeToString(a.id), "rawId": b64.EncodeToString(a.id), "type": "public-key",
		"authenticatorAttachment": "platform",
		"clientExtensionResults":  map[string]any{},
		"response": map[string]any{
			"clientDataJSON":    b64.EncodeToString(a.clientData("webauthn.create", pk["challenge"].(string))),
			"attestationObject": b64.EncodeToString(att),
			"transports":        []string{"internal"},
		},
	}
}

// get answers navigator.credentials.get().
func (a *authenticator) get(t *testing.T, options map[string]any) map[string]any {
	t.Helper()
	pk := options["publicKey"].(map[string]any)
	client := a.clientData("webauthn.get", pk["challenge"].(string))
	auth := a.authData(false)
	clientHash := sha256.Sum256(client)
	digest := sha256.Sum256(append(append([]byte{}, auth...), clientHash[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return map[string]any{
		"id": b64.EncodeToString(a.id), "rawId": b64.EncodeToString(a.id), "type": "public-key",
		"clientExtensionResults": map[string]any{},
		"response": map[string]any{
			"clientDataJSON":    b64.EncodeToString(client),
			"authenticatorData": b64.EncodeToString(auth),
			"signature":         b64.EncodeToString(sig),
			"userHandle":        b64.EncodeToString(a.handle),
		},
	}
}

// postJSON is the page script's fetch(): same origin, JSON both ways.
func (s *site) postJSON(c *http.Client, path string, body any) (int, map[string]any) {
	s.t.Helper()
	var r io.Reader = http.NoBody
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest("POST", s.url+path, r)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", s.url)
	resp, err := c.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// addPasskey runs the account page's "Add a passkey" for a signed-in browser.
func (s *site) addPasskey(b *http.Client, a *authenticator) {
	s.t.Helper()
	status, start := s.postJSON(b, "/passkeys/start", nil)
	if status != http.StatusOK {
		s.t.Fatalf("start adding: %d %v", status, start)
	}
	status, done := s.postJSON(b, "/passkeys?ceremony="+url.QueryEscape(start["ceremony"].(string)), a.create(s.t, start))
	if status != http.StatusOK {
		s.t.Fatalf("finish adding: %d %v", status, done)
	}
}

// signInWith runs the sign-in page's passkey button in a new browser.
func (s *site) signInWith(a *authenticator, next string) (*http.Client, int, map[string]any) {
	s.t.Helper()
	b := s.browser()
	status, start := s.postJSON(b, "/login/passkey/start", nil)
	if status != http.StatusOK {
		s.t.Fatalf("start sign-in: %d %v", status, start)
	}
	q := "?ceremony=" + url.QueryEscape(start["ceremony"].(string)) + "&next=" + url.QueryEscape(next)
	status, done := s.postJSON(b, "/login/passkey"+q, a.get(s.t, start))
	return b, status, done
}

func TestSignInWithAPasskey(t *testing.T) {
	s := newPasskeySite(t)
	owner := s.setUp("me@example.com")

	// After setup, an account with no passkey is offered one.
	s.post(owner, "/logout", nil)
	s.post(owner, "/login", url.Values{"email": {"me@example.com"}, "next": {"/devices"}})
	m := codeInEmail.FindStringSubmatch(s.mail.last(t, "me@example.com"))
	resp, _ := s.post(owner, "/login/code", url.Values{"code": {m[1] + m[2]}, "next": {"/devices"}})
	wantRedirect(t, resp, "/passkeys/offer?next=%2Fdevices")
	_, page := s.get(owner, "/passkeys/offer?next=%2Fdevices")
	if !strings.Contains(page, "Sign in faster next time") || !strings.Contains(page, `href="/devices"`) {
		t.Fatal("the offer page lacks its text or its way out")
	}

	key := newAuthenticator(t, s.url)
	s.addPasskey(owner, key)
	_, page = s.get(owner, "/account")
	if !strings.Contains(page, "<td>Passkey</td>") && !strings.Contains(page, "<td>Linux</td>") {
		// Go's client sends no browser User-Agent, so the name falls back.
		t.Fatalf("the account page doesn't list the passkey:\n%s", page)
	}

	b, status, done := s.signInWith(key, "/devices")
	if status != http.StatusOK || done["next"] != "/devices" {
		t.Fatalf("sign in: %d %v", status, done)
	}
	if resp, _ := s.get(b, "/devices"); resp.StatusCode != http.StatusOK {
		t.Fatalf("signed in with a passkey, the panel answers %d", resp.StatusCode)
	}

	// With a passkey, an email sign-in goes straight on.
	s.post(owner, "/logout", nil)
	s.post(owner, "/login", url.Values{"email": {"me@example.com"}})
	m = codeInEmail.FindStringSubmatch(s.mail.last(t, "me@example.com"))
	resp, _ = s.post(owner, "/login/code", url.Values{"code": {m[1] + m[2]}})
	wantRedirect(t, resp, "/")
	if loc := resp.Header.Get("Location"); loc != "/" {
		t.Fatalf("email sign-in with a passkey went to %s", loc)
	}
}

func TestPasskeyChallengesWorkOnce(t *testing.T) {
	s := newPasskeySite(t)
	key := newAuthenticator(t, s.url)
	s.addPasskey(s.setUp("me@example.com"), key)

	b := s.browser()
	_, start := s.postJSON(b, "/login/passkey/start", nil)
	answer := key.get(t, start)
	path := "/login/passkey?ceremony=" + url.QueryEscape(start["ceremony"].(string))
	if status, _ := s.postJSON(b, path, answer); status != http.StatusOK {
		t.Fatalf("first use: %d", status)
	}
	if status, _ := s.postJSON(s.browser(), path, answer); status != http.StatusBadRequest {
		t.Fatalf("replayed answer: %d", status)
	}
}

func TestPasskeysFromElsewhereAreRefused(t *testing.T) {
	s := newPasskeySite(t)
	key := newAuthenticator(t, s.url)
	owner := s.setUp("me@example.com")
	s.addPasskey(owner, key)

	// A phishing site relaying our challenge: the browser puts its own
	// origin in the signed data.
	phished := *key
	phished.origin = "https://transaver.example.net"
	if _, status, _ := s.signInWith(&phished, "/"); status != http.StatusUnauthorized {
		t.Fatalf("answer for another origin: %d", status)
	}

	// The same key pair under a credential id the server never saw.
	unknown := *key
	unknown.id = []byte("not-registered")
	if _, status, out := s.signInWith(&unknown, "/"); status != http.StatusUnauthorized ||
		!strings.Contains(out["message"].(string), "doesn't know that passkey") {
		t.Fatalf("unknown passkey: %d %v", status, out)
	}

	// A passkey that claims another account's user handle.
	s.store.CreateAccount(t.Context(), "ben@example.com")
	ben, _ := s.store.AccountByEmail(t.Context(), "ben@example.com")
	benHandle, _ := s.store.UserHandle(t.Context(), ben.ID)
	swapped := *key
	swapped.handle = benHandle
	if _, status, _ := s.signInWith(&swapped, "/"); status != http.StatusUnauthorized {
		t.Fatalf("passkey with another account's handle: %d", status)
	}

	// Removed passkeys stop working.
	keys, _ := s.store.Passkeys(t.Context(), 1)
	resp, _ := s.post(owner, "/passkeys/"+b64.EncodeToString(keys[0].ID)+"/remove", nil)
	wantRedirect(t, resp, "/account")
	if _, status, _ := s.signInWith(key, "/"); status != http.StatusUnauthorized {
		t.Fatalf("removed passkey: %d", status)
	}
}

func TestPasskeysNeedASecureAddress(t *testing.T) {
	for _, tc := range []struct {
		base, id string
		ok       bool
	}{
		{"https://saves.example.com", "saves.example.com", true},
		{"https://saves.example.com:8443", "saves.example.com", true},
		{"http://localhost:8420", "localhost", true},
		{"http://192.168.1.20:8420", "", false},
		{"http://saves.example.com", "", false},
		{"", "", false},
	} {
		id, _, ok := passkeyRP(tc.base)
		if id != tc.id || ok != tc.ok {
			t.Errorf("%q: %q %v, want %q %v", tc.base, id, ok, tc.id, tc.ok)
		}
	}

	// At an IP address over HTTP, the panel doesn't offer passkeys at all.
	s := newSite(t, false)
	b := s.setUp("me@example.com")
	if _, page := s.get(b, "/account"); !strings.Contains(page, "Passkeys only work when") {
		t.Fatal("the account page doesn't explain why there are no passkeys")
	}
	if status, _ := s.postJSON(b, "/passkeys/start", nil); status != http.StatusNotFound {
		t.Fatalf("adding a passkey at an IP address: %d", status)
	}
}

func TestPasskeyNames(t *testing.T) {
	for ua, want := range map[string]string{
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15":             "Mac",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15":      "iPhone",
		"Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36":                      "Android",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36":                     "Windows",
		"Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0":           "Linux",
		"Mozilla/5.0 (X11; CrOS x86_64 16002.51.0) AppleWebKit/537.36 (KHTML, like Gecko)": "Chromebook",
		"curl/8.0": "Passkey",
	} {
		if got := passkeyName(ua, ""); got != want {
			t.Errorf("%s: %q, want %q", ua, got, want)
		}
	}
	if got := passkeyName("Mozilla/5.0 (Macintosh)", "cross-platform"); got != "Phone or security key" {
		t.Errorf("cross-platform: %q", got)
	}
}
