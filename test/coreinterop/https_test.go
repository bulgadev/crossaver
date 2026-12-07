package coreinterop

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bulgadev/crossaver/internal/protocol"
)

// authority is a test CA that signs server certificates.
type authority struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  []byte
}

func newAuthority(t *testing.T, name string) authority {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: name},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	return authority{cert, key, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}
}

// issue makes a server certificate for the names, valid from notBefore
// to notAfter.
func (a authority) issue(t *testing.T, names []string, notBefore, notAfter time.Time) tls.Certificate {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: names[0]},
		DNSNames:     names,
		NotBefore:    notBefore,
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, a.cert, &key.PublicKey, a.key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// serveTLS serves the env's server over TLS with cert, and returns its
// URL with host in place of the IP address.
func (e *env) serveTLS(cert tls.Certificate, host string) string {
	ts := httptest.NewUnstartedServer(e.handler)
	ts.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	e.t.Cleanup(ts.Close)
	u, _ := url.Parse(ts.URL)
	u.Host = host + ":" + u.Port()
	return u.String()
}

// cxs runs cxs-core with CXS_CA_FILE set to ca, if any.
func (e *env) cxs(ca []byte, args ...string) (stdout, stderr string, err error) {
	e.t.Helper()
	cmd := exec.Command(e.bin, args...)
	cmd.Env = os.Environ()
	if ca != nil {
		f := filepath.Join(e.t.TempDir(), "ca.pem")
		if err := os.WriteFile(f, ca, 0o600); err != nil {
			e.t.Fatal(err)
		}
		cmd.Env = append(cmd.Env, "CXS_CA_FILE="+f)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err = cmd.Run()
	return out.String(), errb.String(), err
}

// The C++ engine syncs over HTTPS, trusting a private authority.
func TestHTTPS(t *testing.T) {
	e := setup(t)
	ca := newAuthority(t, "crossaver test CA")
	now := time.Now()
	server := e.serveTLS(ca.issue(t, []string{"localhost"}, now.Add(-time.Hour), now.Add(time.Hour)), "localhost")
	token := e.pair("switch")
	acct, dev := filepath.Join(t.TempDir(), "acct"), filepath.Join(t.TempDir(), "dev")
	// Over 1 MiB, so the upload and the download take many TLS records.
	write(t, acct, map[string]string{"progress.sav": strings.Repeat("0123456789abcdef", 70000)})
	write(t, dev, map[string]string{"options.bin": "x"})

	for _, want := range []string{protocol.ActionPush, protocol.ActionNone} {
		out, errOut, err := e.cxs(ca.pem, "sync", server, token, game, profile, acct, dev)
		if err != nil || !strings.Contains(out, "action="+want) {
			t.Fatalf("sync over https, want %s: %v\n%s%s", want, err, out, errOut)
		}
	}
	// What the console pushed over TLS, a PC gets back intact.
	pcA, pcD := filepath.Join(t.TempDir(), "acct"), filepath.Join(t.TempDir(), "dev")
	if a := e.golang(e.pair("pc"), pcA, pcD); a != protocol.ActionPull {
		t.Fatalf("pc after https push: %s", a)
	}
	same(t, acct, pcA)
}

// Certificates that mustn't be accepted, and what the console says.
func TestHTTPSRefusals(t *testing.T) {
	e := setup(t)
	ca := newAuthority(t, "crossaver test CA")
	other := newAuthority(t, "someone else")
	now := time.Now()
	good := ca.issue(t, []string{"localhost"}, now.Add(-time.Hour), now.Add(time.Hour))
	expired := ca.issue(t, []string{"localhost"}, now.Add(-48*time.Hour), now.Add(-24*time.Hour))
	elsewhere := ca.issue(t, []string{"saves.example.com"}, now.Add(-time.Hour), now.Add(time.Hour))

	for _, c := range []struct {
		name   string
		server string
		ca     []byte
		want   string
	}{
		{"unknown authority", e.serveTLS(good, "localhost"), nil, "isn't from an authority this device trusts"},
		{"another authority", e.serveTLS(good, "localhost"), other.pem, "isn't from an authority this device trusts"},
		{"expired", e.serveTLS(expired, "localhost"), ca.pem, "isn't valid at this device's date and time"},
		{"another name", e.serveTLS(elsewhere, "localhost"), ca.pem, "is for another name"},
		{"plain http server", strings.Replace(e.url, "http://", "https://", 1), ca.pem, "couldn't start a secure connection"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, errOut, err := e.cxs(c.ca, "lines", c.server, "cxd_x", profile)
			if err == nil || !strings.Contains(errOut, c.want) {
				t.Fatalf("want an error with %q, got %v: %s", c.want, err, errOut)
			}
		})
	}

	// A ca.pem that isn't one is reported as such.
	_, errOut, err := e.cxs([]byte("not a certificate"), "lines", e.serveTLS(good, "localhost"), "cxd_x", profile)
	if err == nil || !strings.Contains(errOut, "ca.pem") {
		t.Fatalf("bad ca.pem: %v: %s", err, errOut)
	}
}
