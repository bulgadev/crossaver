package savefs

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bulgadev/crossaver/internal/manifest"
)

func TestFilesManifestAndReplace(t *testing.T) {
	root := t.TempDir()
	srm := filepath.Join(root, "mGBA", "Pokemon.srm")
	rtc := filepath.Join(root, "mGBA", "Pokemon.rtc")
	other := filepath.Join(root, "mGBA", "OtherGame.srm")
	for p, body := range map[string]string{srm: "srm-v1", rtc: "rtc-v1", other: "untouched"} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	f := &Files{
		Root:  root,
		Paths: []string{"account/mGBA/Pokemon.srm", "account/mGBA/Pokemon.rtc"},
		Cache: NewHashCache(),
	}
	m, err := f.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Entries()) != 2 {
		t.Fatalf("entries = %+v", m.Entries())
	}

	// Replace with updated .srm and dropped .rtc; OtherGame.srm must stay untouched.
	newBody := "srm-v2-longer"
	sum := sha256.Sum256([]byte(newBody))
	hash := hex.EncodeToString(sum[:])
	next, err := manifest.New([]manifest.Entry{{
		Path: "account/mGBA/Pokemon.srm", Size: int64(len(newBody)), SHA256: hash,
	}})
	if err != nil {
		t.Fatal(err)
	}
	err = f.Replace(next, func(h string) (io.ReadCloser, error) {
		if h != hash {
			return nil, errors.New("unexpected hash")
		}
		return io.NopCloser(strings.NewReader(newBody)), nil
	})
	if err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(srm)
	if err != nil || string(got) != newBody {
		t.Fatalf("srm = %q, %v", got, err)
	}
	if _, err := os.Stat(rtc); !os.IsNotExist(err) {
		t.Fatalf("dropped companion .rtc still exists: %v", err)
	}
	gotOther, err := os.ReadFile(other)
	if err != nil || string(gotOther) != "untouched" {
		t.Fatalf("other game file was touched: %q, %v", gotOther, err)
	}

	// Post-replace Manifest matches next.
	after, err := f.Manifest()
	if err != nil || after.Hash() != next.Hash() {
		t.Fatalf("post-replace hash mismatch: %s vs %s (%v)", after.Hash(), next.Hash(), err)
	}
}

func TestFilesPullNewGameAndRollbackOnError(t *testing.T) {
	root := t.TempDir()
	f := &Files{Root: root}
	if m, err := f.Manifest(); err != nil || !m.Empty() {
		t.Fatalf("empty Files manifest: %+v %v", m, err)
	}

	body := "brand-new-save"
	sum := sha256.Sum256([]byte(body))
	hash := hex.EncodeToString(sum[:])
	want, _ := manifest.New([]manifest.Entry{{
		Path: "account/Snes9x/Chrono Trigger.srm", Size: int64(len(body)), SHA256: hash,
	}})

	// Failed fetch leaves no file or temp file behind.
	if err := f.Replace(want, func(string) (io.ReadCloser, error) {
		return nil, errors.New("network down")
	}); err == nil {
		t.Fatal("expected Replace error")
	}
	if _, err := os.Stat(filepath.Join(root, "Snes9x", "Chrono Trigger.srm")); !os.IsNotExist(err) {
		t.Fatal("failed Replace created target file")
	}
	if _, err := os.Stat(filepath.Join(root, "Snes9x", "Chrono Trigger.srm"+newSuffix)); !os.IsNotExist(err) {
		t.Fatal("failed Replace left staging file")
	}

	// Successful pull creates parent dir and writes file.
	if err := f.Replace(want, func(string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(body)), nil
	}); err != nil {
		t.Fatal(err)
	}
	after, err := f.Manifest()
	if err != nil || after.Hash() != want.Hash() {
		t.Fatalf("after pull: %s vs %s (%v)", after.Hash(), want.Hash(), err)
	}
}
