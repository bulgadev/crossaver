package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/bulgadev/crossaver/internal/protocol"
	"github.com/bulgadev/crossaver/internal/store"
)

// Every way in for a file counts against the account's quota, and a full
// account is refused before its upload is read.
func TestStorageQuotaOnEveryUpload(t *testing.T) {
	s := startSite(t, func(c *Config) { c.BaseURL, c.AccountQuota = "", 10 })
	b := s.setUp("me@example.com")
	ctx := context.Background()
	owner, err := s.store.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	devToken := s.pairOver(b, "My PC")
	_, _, raToken, err := s.store.CreateWebDAVDevice(ctx, owner.ID, "Phone", 0)
	if err != nil {
		t.Fatal(err)
	}
	webdav := func(path, content string) int {
		t.Helper()
		req, _ := http.NewRequest("PUT", s.srv.URL+"/webdav/retroarch/"+path, strings.NewReader(content))
		req.SetBasicAuth("crossaver", raToken)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	blob := func(content string) int {
		t.Helper()
		sum := sha256.Sum256([]byte(content))
		return blobRequest(t, "PUT", s.srv.URL+"/api/v1/blobs/"+hex.EncodeToString(sum[:]), devToken, strings.NewReader(content))
	}

	if got := webdav("saves/mGBA/Game.srm", "123456"); got != http.StatusCreated {
		t.Fatalf("WebDAV save with room: %d", got)
	}
	if got := blob("123456"); got != http.StatusNoContent {
		t.Fatalf("blob the account already has: %d", got)
	}
	if got := blob("12345"); got != http.StatusRequestEntityTooLarge {
		t.Fatalf("blob past the quota: %d", got)
	}
	if got := blob("1234"); got != http.StatusNoContent {
		t.Fatalf("blob that just fits: %d", got)
	}

	// Full now.
	if got := blob("1"); got != http.StatusRequestEntityTooLarge {
		t.Fatalf("blob into a full account: %d", got)
	}
	if got := webdav("states/Game.state", "1"); got != http.StatusInsufficientStorage {
		t.Fatalf("WebDAV file into a full account: %d", got)
	}

	lines, _ := s.store.Lines(ctx, owner.ID)
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("files", "Game.srm")
	fw.Write([]byte("1"))
	mw.Close()
	req, _ := http.NewRequest("POST", fmt.Sprintf("%s/games/%d/upload", s.url, lines[0].ID), &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Origin", s.url)
	resp, err := b.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge || !strings.Contains(string(page), "storage is full") {
		t.Fatalf("panel upload into a full account: %d\n%s", resp.StatusCode, page)
	}

	_, secret, err := s.store.CreateAccessToken(ctx, owner.ID, "script", []string{store.ScopeSavesWrite}, nil)
	if err != nil {
		t.Fatal(err)
	}
	req, _ = http.NewRequest("POST", fmt.Sprintf("%s/api/public/v1/games/%d/upload?base=%d", s.url, lines[0].ID, lines[0].Head.ID), strings.NewReader("zip"))
	req.Header.Set("Authorization", "Bearer "+secret)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var apiErr apiError
	json.NewDecoder(resp.Body).Decode(&apiErr)
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge || apiErr.Code != codeTooLarge {
		t.Fatalf("public upload into a full account: %d %+v", resp.StatusCode, apiErr)
	}
}

func TestPairingIsRateLimitedPerIP(t *testing.T) {
	s := newSite(t, false)
	s.setUp("me@example.com")
	body, _ := json.Marshal(protocol.PairRequest{Name: "Switch", Kind: "console"})
	for i := range pairingsPerIP + 1 {
		resp, err := http.Post(s.srv.URL+"/api/v1/pair", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		var e protocol.Error
		json.NewDecoder(resp.Body).Decode(&e)
		resp.Body.Close()
		want := http.StatusOK
		if i == pairingsPerIP {
			want = http.StatusTooManyRequests
		}
		if resp.StatusCode != want {
			t.Fatalf("pairing %d: %d %+v, want %d", i+1, resp.StatusCode, e, want)
		}
		if want == http.StatusTooManyRequests && e.Code != protocol.ErrRateLimited {
			t.Fatalf("code = %q", e.Code)
		}
	}
}
