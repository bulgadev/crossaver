package savefs

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bulgadev/crossaver/internal/manifest"
)

// Files is a save made of specific files inside a shared directory (such as
// RetroArch's saves/ folder, where many games' saves live side by side).
//
// Each entry in Paths is a manifest path ("account/<relpath>"). Replace stages
// every incoming file to "<file>.crossaver-new", syncs it, then renames it
// into place so a failure never leaves a half-written save.
type Files struct {
	Root  string
	Paths []string
	Cache *HashCache
}

// Manifest hashes every existing file listed in Paths.
func (f *Files) Manifest() (manifest.Manifest, error) {
	var entries []manifest.Entry
	for _, mp := range f.Paths {
		full, err := f.resolve(mp)
		if err != nil {
			return manifest.Manifest{}, err
		}
		st, err := os.Stat(full)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return manifest.Manifest{}, err
		}
		if !st.Mode().IsRegular() {
			return manifest.Manifest{}, fmt.Errorf("savefs: %s is not a regular file", full)
		}
		sum, size, err := f.Cache.hash(full)
		if err != nil {
			return manifest.Manifest{}, err
		}
		entries = append(entries, manifest.Entry{Path: mp, Size: size, SHA256: sum})
	}
	return manifest.New(entries)
}

// Open opens one file from the save by its manifest path.
func (f *Files) Open(manifestPath string) (io.ReadCloser, error) {
	full, err := f.resolve(manifestPath)
	if err != nil {
		return nil, err
	}
	return os.Open(full)
}

// Replace writes every file in m under Root atomically via staged temp files,
// removes any previously tracked file that is no longer in m, and updates
// f.Paths to match m.
func (f *Files) Replace(m manifest.Manifest, fetch Fetcher) error {
	type staged struct {
		mp  string
		dst string
		tmp string
	}
	entries := m.Entries()
	plan := make([]staged, 0, len(entries))
	want := make(map[string]bool, len(entries))

	cleanup := func() {
		for _, s := range plan {
			_ = os.Remove(s.tmp)
		}
	}

	// Stage every file first; if any download or write fails, existing saves
	// stay untouched.
	for _, e := range entries {
		dst, err := f.resolve(e.Path)
		if err != nil {
			cleanup()
			return err
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			cleanup()
			return err
		}
		tmp := dst + newSuffix
		plan = append(plan, staged{mp: e.Path, dst: dst, tmp: tmp})
		want[e.Path] = true

		if err := writeStagedFile(tmp, e.SHA256, fetch); err != nil {
			cleanup()
			return err
		}
	}

	// Commit staged files into place.
	for _, s := range plan {
		if err := os.Rename(s.tmp, s.dst); err != nil {
			cleanup()
			return err
		}
	}

	// Remove companion files that used to belong to this save but were dropped.
	for _, old := range f.Paths {
		if want[old] {
			continue
		}
		if full, err := f.resolve(old); err == nil {
			_ = os.Remove(full)
		}
	}

	nextPaths := make([]string, len(plan))
	for i, s := range plan {
		nextPaths[i] = s.mp
	}
	sort.Strings(nextPaths)
	f.Paths = nextPaths
	return nil
}

func (f *Files) resolve(manifestPath string) (string, error) {
	if err := manifest.ValidatePath(manifestPath); err != nil {
		return "", err
	}
	rel, ok := strings.CutPrefix(manifestPath, manifest.AreaAccount+"/")
	if !ok {
		return "", fmt.Errorf("savefs: unsupported area in %q", manifestPath)
	}
	full := filepath.Join(f.Root, filepath.FromSlash(rel))
	rootClean := filepath.Clean(f.Root)
	relCheck, err := filepath.Rel(rootClean, full)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("savefs: path %q escapes root", manifestPath)
	}
	return full, nil
}

func writeStagedFile(dst, hash string, fetch Fetcher) error {
	rc, err := fetch(hash)
	if err != nil {
		return err
	}
	defer rc.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, rc); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
