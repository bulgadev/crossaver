// Package savefs reads and replaces a save that lives in ordinary folders,
// which is how every PC emulator keeps them.
//
// A save has up to two areas (account and device), each a folder somewhere
// on disk. Replace builds the new content next to each folder and swaps it
// in with renames, so an interrupted restore leaves either the old save or
// the new one, never a mix. Leftovers of an interrupted swap are repaired
// the next time the save is read.
package savefs

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/bulgadev/crossaver/internal/manifest"
)

// Fetcher returns the content of a blob. The sync engine's fetcher checks
// the hash while reading and fails the read on a mismatch.
type Fetcher func(hash string) (io.ReadCloser, error)

const (
	newSuffix = ".crossaver-new"
	oldSuffix = ".crossaver-old"
)

// Dir is a save made of folders, one per area. An empty path means the
// layout has no such area (for example, a game without a device save).
type Dir struct {
	Areas map[string]string // area name -> absolute folder path
	// Cache, if set, skips re-hashing files whose size and modification
	// time have not changed. The agent hashes every save every few seconds,
	// so this matters.
	Cache *HashCache
}

// HashCache remembers file hashes by path, size and modification time.
type HashCache struct {
	mu  sync.Mutex
	m   map[string]cachedHash
	now func() time.Time
}

type cachedHash struct {
	size  int64
	mtime int64
	sum   string
	at    time.Time // when sum was computed
}

// racyWindow is how long after a file's mtime a hash of it stays suspect.
// FAT and exFAT (SD cards, handhelds) store mtimes in 2-second steps, so a
// second same-size write in the same step keeps size and mtime; a hash taken
// within this window of the mtime may predate it (git's "racy" rule).
const racyWindow = 3 * time.Second

// NewHashCache returns an empty cache.
func NewHashCache() *HashCache { return &HashCache{m: map[string]cachedHash{}, now: time.Now} }

func (c *HashCache) hash(p string) (string, int64, error) {
	if c == nil {
		return hashFile(p)
	}
	st, err := os.Stat(p)
	if err != nil {
		return "", 0, err
	}
	c.mu.Lock()
	h, ok := c.m[p]
	c.mu.Unlock()
	if ok && h.size == st.Size() && h.mtime == st.ModTime().UnixNano() && h.at.Sub(st.ModTime()) > racyWindow {
		return h.sum, h.size, nil
	}
	at := c.now()
	sum, n, err := hashFile(p)
	if err != nil {
		return "", 0, err
	}
	c.mu.Lock()
	c.m[p] = cachedHash{size: n, mtime: st.ModTime().UnixNano(), sum: sum, at: at}
	c.mu.Unlock()
	return sum, n, nil
}

// Manifest hashes every file in every area.
func (d Dir) Manifest() (manifest.Manifest, error) {
	var entries []manifest.Entry
	for _, area := range []string{manifest.AreaAccount, manifest.AreaDevice} {
		root := d.Areas[area]
		if root == "" {
			continue
		}
		if err := recoverSwap(root); err != nil {
			return manifest.Manifest{}, err
		}
		err := filepath.WalkDir(root, func(p string, de fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) && p == root {
				return fs.SkipAll // area not created yet: no files
			}
			if err != nil {
				return err
			}
			if de.IsDir() {
				return nil
			}
			if !de.Type().IsRegular() {
				return fmt.Errorf("savefs: %s is not a regular file", p)
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			sum, size, err := d.Cache.hash(p)
			if err != nil {
				return err
			}
			entries = append(entries, manifest.Entry{
				Path: area + "/" + filepath.ToSlash(rel), Size: size, SHA256: sum,
			})
			return nil
		})
		if err != nil {
			return manifest.Manifest{}, err
		}
	}
	return manifest.New(entries)
}

// Open opens a file by its manifest path.
func (d Dir) Open(p string) (io.ReadCloser, error) {
	full, err := d.resolve(p)
	if err != nil {
		return nil, err
	}
	return os.Open(full)
}

// Replace makes the save's content exactly m. Areas that m has no files
// for are emptied: the caller only replaces a save the server already
// stores (the sync rule guarantees that), so nothing is lost.
func (d Dir) Replace(m manifest.Manifest, fetch Fetcher) error {
	if err := caseCollision(m.Entries()); err != nil {
		return err
	}
	byArea := map[string][]manifest.Entry{}
	for _, e := range m.Entries() {
		area, _, _ := strings.Cut(e.Path, "/")
		byArea[area] = append(byArea[area], e)
	}
	for area := range byArea {
		if d.Areas[area] == "" {
			return fmt.Errorf("savefs: this save has no %s area", area)
		}
	}

	// Stage every area first, so a failed download changes nothing.
	staged := map[string]string{}
	defer func() {
		for _, dir := range staged {
			os.RemoveAll(dir)
		}
	}()
	for area, root := range d.Areas {
		if root == "" {
			continue
		}
		if len(byArea[area]) == 0 {
			// Don't create a folder the emulator never made: some read an
			// empty save folder as "this game has a save of this kind".
			if _, err := os.Stat(root); errors.Is(err, fs.ErrNotExist) {
				continue
			}
		}
		dir := root + newSuffix
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		staged[area] = dir
		for _, e := range byArea[area] {
			rel := strings.TrimPrefix(e.Path, area+"/")
			dst, err := join(dir, rel)
			if err != nil {
				return err
			}
			if err := writeFile(dst, e, fetch); err != nil {
				return err
			}
		}
	}

	for area, dir := range staged {
		if err := swap(d.Areas[area], dir); err != nil {
			return err
		}
		delete(staged, area)
	}
	return nil
}

func (d Dir) resolve(p string) (string, error) {
	if err := manifest.ValidatePath(p); err != nil {
		return "", err
	}
	area, rel, _ := strings.Cut(p, "/")
	root := d.Areas[area]
	if root == "" {
		return "", fmt.Errorf("savefs: no %s area", area)
	}
	return join(root, rel)
}

// join puts a validated relative path under root. ValidatePath already
// rules out "..", so IsLocal can't fail on that today; it stays as a second
// lock in case the rules ever loosen.
func join(root, rel string) (string, error) {
	if !filepath.IsLocal(filepath.FromSlash(rel)) {
		return "", fmt.Errorf("savefs: %s escapes %s", rel, root)
	}
	if runtime.GOOS == "windows" {
		if err := windowsName(rel); err != nil {
			return "", err
		}
	}
	return filepath.Join(root, filepath.FromSlash(rel)), nil
}

// windowsName rejects a slash-separated path Windows would not store as
// written: a ":" opens an alternate data stream, a trailing dot or space is
// silently dropped, and device names like CON or COM1.txt open the device.
// Other systems store all of these as ordinary names, so it only runs on
// Windows; a save that uses them still syncs between the others.
func windowsName(rel string) error {
	for _, seg := range strings.Split(rel, "/") {
		bad := strings.ContainsAny(seg, `:<>"|?*`) || strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ")
		stem, _, _ := strings.Cut(seg, ".")
		switch stem = strings.ToUpper(strings.TrimRight(stem, " ")); {
		case stem == "CON", stem == "PRN", stem == "AUX", stem == "NUL":
			bad = true
		case len(stem) == 4 && (stem[:3] == "COM" || stem[:3] == "LPT") && stem[3] >= '1' && stem[3] <= '9':
			bad = true
		}
		if bad {
			return fmt.Errorf("savefs: %q is not a valid file name on Windows", rel)
		}
	}
	return nil
}

// caseCollision rejects a manifest with two paths that differ only in case:
// on Windows and macOS they are one file, so writing both would silently
// keep one or fail half way.
func caseCollision(entries []manifest.Entry) error {
	seen := make(map[string]string, len(entries))
	for _, e := range entries {
		k := strings.ToLower(e.Path)
		if other, ok := seen[k]; ok {
			return fmt.Errorf("savefs: %q and %q differ only in case", other, e.Path)
		}
		seen[k] = e.Path
	}
	return nil
}

func writeFile(dst string, e manifest.Entry, fetch Fetcher) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	src, err := fetch(e.SHA256)
	if err != nil {
		return err
	}
	defer src.Close()
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, src)
	if err == nil && n != e.Size {
		err = fmt.Errorf("savefs: %s: got %d bytes, want %d", e.Path, n, e.Size)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// swap replaces root with staged: root -> root.old, staged -> root, then
// delete root.old. If this is interrupted, recoverSwap finishes or undoes
// it.
func swap(root, staged string) error {
	old := root + oldSuffix
	if err := os.RemoveAll(old); err != nil {
		return err
	}
	hadRoot := true
	if err := os.Rename(root, old); errors.Is(err, fs.ErrNotExist) {
		hadRoot = false
	} else if err != nil {
		return err
	}
	if err := os.Rename(staged, root); err != nil {
		if hadRoot {
			os.Rename(old, root)
		}
		return err
	}
	return os.RemoveAll(old)
}

// recoverSwap repairs a swap that stopped half way:
//   - root missing, root.old present: the new content never moved in; put
//     the old one back.
//   - root present, root.old present: the swap finished; drop root.old.
//   - root.new present: a staging leftover; drop it.
func recoverSwap(root string) error {
	old := root + oldSuffix
	if _, err := os.Stat(old); err == nil {
		if _, err := os.Stat(root); errors.Is(err, fs.ErrNotExist) {
			if err := os.Rename(old, root); err != nil {
				return err
			}
		} else if err := os.RemoveAll(old); err != nil {
			return err
		}
	}
	return os.RemoveAll(root + newSuffix)
}

func hashFile(p string) (string, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}
