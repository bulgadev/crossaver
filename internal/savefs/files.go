package savefs

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/vfs"
)

// Files is a save made of specific files inside a shared directory (such as
// RetroArch's saves/ folder, where many games' saves live side by side).
//
// Each entry in Paths is a manifest path ("account/<relpath>"). Replace stages
// every incoming file to "<file>.crossaver-new", syncs it, then renames it
// into place so a failure never leaves a half-written save.
//
// Replace writes each file under exactly the name the manifest spells, so
// what it acks is what the next scan reads and no device pushes a rename
// back. On a case-sensitive filesystem it refuses to create a file next to
// one whose name differs only in case: renaming the local file would hide
// it from an emulator that looks for its own spelling, and keeping both
// would make a save that Windows and macOS can't hold.
type Files struct {
	Root  string
	Paths []string
	Cache *HashCache

	// Allow, if set, vets every manifest path before Replace touches disk,
	// so a pull can't write into another game's files in the shared folder.
	Allow func(manifestPath string) error
	// Verify, if set, vets each downloaded file before it moves in: staged
	// is the new content, dst the file it would replace (maybe missing).
	Verify func(staged, dst string) error
}

// rename is vfs.Rename; tests swap it to fail part way through a commit.
var rename = vfs.Rename

// Manifest hashes every existing file listed in Paths.
func (f *Files) Manifest() (manifest.Manifest, error) {
	var entries []manifest.Entry
	for _, mp := range f.Paths {
		full, err := f.resolve(mp)
		if err != nil {
			return manifest.Manifest{}, err
		}
		st, err := vfs.Stat(full)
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
	return vfs.Open(full)
}

type stagedFile struct {
	mp, dst, tmp string
	backup       bool // dst existed and sits at dst+oldSuffix until commit ends
	same         bool // dst already holds this file, so it's left alone
}

// Replace writes every file in m under Root atomically via staged temp files,
// removes any previously tracked file that is no longer in m, and updates
// f.Paths to match m. If anything fails, the files on disk are as before.
func (f *Files) Replace(m manifest.Manifest, fetch Fetcher) error {
	entries := m.Entries()
	if err := caseCollision(entries); err != nil {
		return err
	}
	plan := make([]stagedFile, len(entries))
	for i, e := range entries {
		dst, err := f.resolve(e.Path)
		if err != nil {
			return err
		}
		if f.Allow != nil {
			if err := f.Allow(e.Path); err != nil {
				return err
			}
		}
		if err := caseClash(f.Root, dst); err != nil {
			return err
		}
		plan[i] = stagedFile{mp: e.Path, dst: dst, tmp: dst + newSuffix, same: holds(dst, e)}
	}
	defer func() {
		for _, s := range plan {
			vfs.Remove(s.tmp) // already moved in on success
		}
	}()

	// Stage every file first; if any download or write fails, existing saves
	// stay untouched.
	for i, e := range entries {
		s := plan[i]
		if s.same {
			continue
		}
		if err := vfs.MkdirAll(filepath.Dir(s.dst)); err != nil {
			return err
		}
		if err := writeStagedFile(s.tmp, e.SHA256, fetch); err != nil {
			return err
		}
		if f.Verify != nil {
			if err := f.Verify(s.tmp, s.dst); err != nil {
				return err
			}
		}
	}

	if err := commit(plan); err != nil {
		return err
	}

	// Remove companion files that used to belong to this save but were
	// dropped. On a case-insensitive filesystem an old spelling can name a
	// file just written, so skip anything that is one of them.
	want := make(map[string]bool, len(plan))
	for _, s := range plan {
		want[s.mp] = true
	}
	for _, old := range f.Paths {
		full, err := f.resolve(old)
		if want[old] || err != nil || sameAsAny(full, plan) {
			continue
		}
		vfs.Remove(full)
	}
	for _, s := range plan {
		if s.backup {
			vfs.Remove(s.dst + oldSuffix)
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

// commit moves every staged file into place, first moving any file it
// replaces to <dst>.crossaver-old. If a rename fails, it undoes the ones
// before it, so the save is either all old or all new. The caller drops
// the backups once it's done.
func commit(plan []stagedFile) error {
	for i := range plan {
		s := &plan[i]
		if s.same {
			continue
		}
		old := s.dst + oldSuffix
		err := rename(s.dst, old)
		s.backup = err == nil
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			undo(plan[:i])
			return err
		}
		if err := rename(s.tmp, s.dst); err != nil {
			undo(plan[:i+1])
			return err
		}
	}
	return nil
}

func undo(done []stagedFile) {
	for i := len(done) - 1; i >= 0; i-- {
		s := done[i]
		if s.same {
			continue
		}
		if s.backup {
			rename(s.dst+oldSuffix, s.dst)
		} else {
			vfs.Remove(s.dst)
		}
	}
}

// RecoverFiles repairs what a Replace interrupted mid-commit left under a
// shared root: a <file>.crossaver-old whose file is missing goes back,
// any other is dropped (the new file made it in), and staging leftovers
// are deleted. Layouts call it before scanning the folder. A crash can
// thus leave some files new and some old; the next sync sees a save that
// matches neither side and opens a conflict, and the server holds both.
func RecoverFiles(root string) error {
	return vfs.WalkDir(root, func(p string, de fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && p == root {
			return fs.SkipAll
		}
		if err != nil || !de.Type().IsRegular() {
			return err
		}
		switch {
		case strings.HasSuffix(p, newSuffix):
			return vfs.Remove(p)
		case strings.HasSuffix(p, oldSuffix):
			orig := strings.TrimSuffix(p, oldSuffix)
			if _, err := vfs.Lstat(orig); errors.Is(err, fs.ErrNotExist) {
				return vfs.Rename(p, orig)
			}
			return vfs.Remove(p)
		}
		return nil
	})
}

// caseClash fails if a folder on the way to dst already holds a name that
// differs from dst's only in case and is a different file. That only
// happens on a case-sensitive filesystem; on others it's dst itself.
func caseClash(root, dst string) error {
	rel, err := filepath.Rel(root, dst)
	if err != nil {
		return err
	}
	dir := root
	for _, seg := range strings.Split(rel, string(filepath.Separator)) {
		names, err := vfs.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		next := filepath.Join(dir, seg)
		for _, de := range names {
			n := de.Name()
			if n == seg || !strings.EqualFold(n, seg) {
				continue
			}
			if vfs.SameFile(filepath.Join(dir, n), next) {
				continue
			}
			return fmt.Errorf("savefs: the server has %s but this computer has %s; rename one so they match", next, filepath.Join(dir, n))
		}
		dir = next
	}
	return nil
}

// holds reports whether p is already the file e describes, so a pull
// needn't download or rewrite it.
func holds(p string, e manifest.Entry) bool {
	st, err := vfs.Stat(p)
	if err != nil || st.IsDir() || st.Size() != e.Size {
		return false
	}
	sum, _, err := hashFile(p)
	return err == nil && sum == e.SHA256
}

func sameAsAny(p string, plan []stagedFile) bool {
	for _, s := range plan {
		if s.dst == p || vfs.SameFile(p, s.dst) {
			return true
		}
	}
	return false
}

func (f *Files) resolve(manifestPath string) (string, error) {
	if err := manifest.ValidatePath(manifestPath); err != nil {
		return "", err
	}
	rel, ok := strings.CutPrefix(manifestPath, manifest.AreaAccount+"/")
	if !ok {
		return "", fmt.Errorf("savefs: unsupported area in %q", manifestPath)
	}
	return join(f.Root, rel)
}

func writeStagedFile(dst, hash string, fetch Fetcher) error {
	rc, err := fetch(hash)
	if err != nil {
		return err
	}
	defer rc.Close()

	out, err := vfs.Create(dst)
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
