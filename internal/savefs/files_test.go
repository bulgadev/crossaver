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

func filesEntry(rel, body string) manifest.Entry {
	return manifest.Entry{Path: "account/" + rel, Size: int64(len(body)), SHA256: hashOf(body)}
}

// leftovers lists staging and backup files under root.
func leftovers(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(root, func(p string, de os.DirEntry, err error) error {
		if err == nil && strings.Contains(de.Name(), ".crossaver-") {
			out = append(out, p)
		}
		return nil
	})
	return out
}

func TestFilesRollbackWhenARenameFails(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "a.srm"), "old a")
	write(t, filepath.Join(root, "b.srm"), "old b")
	f := &Files{Root: root, Paths: []string{"account/a.srm", "account/b.srm"}}

	// a and b move in, then c (a new file) fails.
	failAt := filepath.Join(root, "c.srm")
	real := rename
	rename = func(from, to string) error {
		if to == failAt {
			return errors.New("disk full")
		}
		return real(from, to)
	}
	t.Cleanup(func() { rename = real })

	want, _ := manifest.New([]manifest.Entry{
		filesEntry("a.srm", "new a"), filesEntry("b.srm", "new b"), filesEntry("c.srm", "new c"),
	})
	if err := f.Replace(want, fetchFrom("new a", "new b", "new c")); err == nil {
		t.Fatal("Replace succeeded")
	}
	for name, body := range map[string]string{"a.srm": "old a", "b.srm": "old b"} {
		if got, _ := os.ReadFile(filepath.Join(root, name)); string(got) != body {
			t.Errorf("%s = %q, want %q", name, got, body)
		}
	}
	if _, err := os.Stat(failAt); !os.IsNotExist(err) {
		t.Error("new file survived the rollback")
	}
	if l := leftovers(t, root); len(l) > 0 {
		t.Errorf("leftovers: %v", l)
	}
	if len(f.Paths) != 2 {
		t.Errorf("Paths changed: %v", f.Paths)
	}
}

func TestRecoverFiles(t *testing.T) {
	root := t.TempDir()
	// Crash between moving a.srm aside and moving its new copy in.
	write(t, filepath.Join(root, "a.srm"+oldSuffix), "old a")
	write(t, filepath.Join(root, "a.srm"+newSuffix), "new a")
	// Crash after b.srm's new copy moved in, before its backup was dropped.
	write(t, filepath.Join(root, "sub", "b.srm"), "new b")
	write(t, filepath.Join(root, "sub", "b.srm"+oldSuffix), "old b")

	if err := RecoverFiles(root); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "a.srm")); string(got) != "old a" {
		t.Errorf("a.srm = %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "sub", "b.srm")); string(got) != "new b" {
		t.Errorf("b.srm = %q", got)
	}
	if l := leftovers(t, root); len(l) > 0 {
		t.Errorf("leftovers: %v", l)
	}
	if err := RecoverFiles(filepath.Join(root, "missing")); err != nil {
		t.Errorf("missing root: %v", err)
	}
}

func TestFilesRejectsCaseCollisions(t *testing.T) {
	root := t.TempDir()
	f := &Files{Root: root}
	want, _ := manifest.New([]manifest.Entry{filesEntry("Game.srm", "x"), filesEntry("game.srm", "y")})
	if err := f.Replace(want, fetchFrom("x", "y")); err == nil || !strings.Contains(err.Error(), "differ only in case") {
		t.Fatalf("err = %v", err)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Fatalf("wrote %v", entries)
	}
}

// On a case-sensitive filesystem, a pull that would add Game.srm next to
// the game.srm the emulator uses is refused, and nothing changes.
func TestFilesRefusesSecondSpelling(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "game.srm"), "local")
	f := &Files{Root: root, Paths: []string{"account/game.srm"}}
	want, _ := manifest.New([]manifest.Entry{filesEntry("Game.srm", "server")})
	if err := f.Replace(want, fetchFrom("server")); err == nil {
		t.Fatal("Replace succeeded")
	}
	if got, _ := os.ReadFile(filepath.Join(root, "game.srm")); string(got) != "local" {
		t.Fatalf("game.srm = %q", got)
	}
	if _, err := os.Stat(filepath.Join(root, "Game.srm")); !os.IsNotExist(err) {
		t.Fatal("Game.srm was created")
	}
}

// On a case-insensitive filesystem, game.srm and Game.srm are one file, so
// dropping the old spelling must not delete what was just written. A
// symlink stands in for that here.
func TestFilesKeepsNewFileWhenOnlyCaseChanges(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "Game.srm"), "v1")
	if err := os.Symlink("Game.srm", filepath.Join(root, "game.srm")); err != nil {
		t.Skip(err)
	}
	f := &Files{Root: root, Paths: []string{"account/game.srm"}}
	want, _ := manifest.New([]manifest.Entry{filesEntry("Game.srm", "v2")})
	if err := f.Replace(want, fetchFrom("v2")); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "game.srm")); string(got) != "v2" {
		t.Fatalf("old spelling reads %q; it was removed", got)
	}
	got, err := f.Manifest()
	if err != nil || got.Hash() != want.Hash() {
		t.Fatalf("after replace: %v %v", got.Entries(), err)
	}
}

func TestFilesAllowAndVerify(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "theirs.srm"), "theirs")
	f := &Files{
		Root: root,
		Allow: func(mp string) error {
			if mp == "account/theirs.srm" {
				return errors.New("not ours")
			}
			return nil
		},
		Verify: func(staged, dst string) error {
			if b, _ := os.ReadFile(staged); string(b) == "bad" {
				return errors.New("bad content")
			}
			return nil
		},
	}
	for _, e := range []manifest.Entry{filesEntry("theirs.srm", "mine"), filesEntry("mine.srm", "bad")} {
		want, _ := manifest.New([]manifest.Entry{e})
		if err := f.Replace(want, fetchFrom("mine", "bad")); err == nil {
			t.Fatalf("%s: Replace succeeded", e.Path)
		}
	}
	if got, _ := os.ReadFile(filepath.Join(root, "theirs.srm")); string(got) != "theirs" {
		t.Fatalf("theirs.srm = %q", got)
	}
	if _, err := os.Stat(filepath.Join(root, "mine.srm")); !os.IsNotExist(err) {
		t.Fatal("rejected file moved in")
	}
	if l := leftovers(t, root); len(l) > 0 {
		t.Errorf("leftovers: %v", l)
	}
}

// A pull leaves a file that already matches alone: it isn't downloaded or
// rewritten, so pulling a save the device already has costs nothing.
func TestFilesPullSkipsIdenticalFiles(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "cards")
	os.MkdirAll(dir, 0o755)
	same := filepath.Join(dir, "Mcd001.ps2")
	changed := filepath.Join(dir, "Mcd002.ps2")
	os.WriteFile(same, []byte("card one"), 0o644)
	os.WriteFile(changed, []byte("card two, old"), 0o644)
	before, _ := os.Stat(same)

	blobs := map[string]string{}
	entry := func(p, body string) manifest.Entry {
		sum := sha256.Sum256([]byte(body))
		h := hex.EncodeToString(sum[:])
		blobs[h] = body
		return manifest.Entry{Path: p, Size: int64(len(body)), SHA256: h}
	}
	m, err := manifest.New([]manifest.Entry{
		entry("account/cards/Mcd001.ps2", "card one"),
		entry("account/cards/Mcd002.ps2", "card two, new"),
	})
	if err != nil {
		t.Fatal(err)
	}
	var fetched []string
	fetch := func(h string) (io.ReadCloser, error) {
		fetched = append(fetched, blobs[h])
		return io.NopCloser(strings.NewReader(blobs[h])), nil
	}
	f := &Files{Root: root}
	if err := f.Replace(m, fetch); err != nil {
		t.Fatal(err)
	}
	if len(fetched) != 1 || fetched[0] != "card two, new" {
		t.Fatalf("fetched %q", fetched)
	}
	after, _ := os.Stat(same)
	if !os.SameFile(before, after) {
		t.Fatal("the identical file was rewritten")
	}
	if b, _ := os.ReadFile(changed); string(b) != "card two, new" {
		t.Fatalf("changed file = %q", b)
	}
	if len(f.Paths) != 2 {
		t.Fatalf("paths = %v", f.Paths)
	}
}
