// Package transfer moves saves between the panel and the tools people
// keep them in.
//
// Detect works out what a save uploaded in the browser is: which folder in
// it is the save, and which of its files go in the account and device
// areas of a snapshot (see docs/protocol.md, "The manifest"). People upload
// what they have: a zip of an emulator's folder, the folder itself, the
// files from inside it, or a zip the panel gave them earlier. Detect
// recognises the folder layouts the PC agent knows (see docs/emulators.md),
// and treats anything else as a plain save folder. It only looks at paths;
// the server has already stored and hashed the files.
//
// Export does the reverse for a download: it lays a snapshot's files out
// the way a tool expects them.
package transfer

import (
	"encoding/hex"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/retroarch"
)

// File is one uploaded file, at the path it had in the upload.
type File struct {
	Path   string
	Size   int64
	SHA256 string
}

// Result is what Detect found.
type Result struct {
	Kind     string // the layout: "yuzu", "crossaver", "cemu", "ryujinx" or "plain"
	Layout   string // the same for people: "an Eden or yuzu folder"
	Manifest manifest.Manifest
	Skipped  []string // files left out on purpose (an emulator's own metadata, a working copy)
}

// Problem is something wrong with an upload that the person who sent it
// can fix. Its text is shown in the panel as is.
type Problem string

func (p Problem) Error() string { return string(p) }

const (
	ErrEmpty     Problem = "There are no files in that upload."
	ErrSeveral   Problem = "That upload has more than one save in it. Upload one save's folder."
	ErrOtherGame Problem = "That's the save of another game."
	ErrBackups   Problem = "That folder has several backups in it. Upload just one of them."
)

// layout maps the files of one kind of upload. ok is false when the
// upload isn't that kind.
type layout struct {
	kind  string
	name  string
	match func(game string, files []File) (out []manifest.Entry, skipped []string, ok bool, err error)
}

// Eden's newer folders are called account/ and device/ too, so it goes
// before crossaver's own zip; its paths are the more specific.
var layouts = []layout{
	{"yuzu", "an Eden or yuzu folder", yuzu},
	{"crossaver", "a zip downloaded from crossaver", crossaverZip},
	{"cemu", "a Cemu folder", cemu},
	{"ryujinx", "a Ryujinx folder", ryujinx},
	{"retroarch", "a RetroArch saves folder", retroarchLayout},
}

// Names says each Kind in words.
var Names = map[string]string{"plain": "a save folder"}

func init() {
	for _, l := range layouts {
		Names[l.kind] = l.name
	}
}

// Detect works out the save in an upload for game, such as
// "switch:0100B7D0022EE000". current is the game's current save, if any;
// for a plain folder it says how deep the save's own files start.
func Detect(game string, current manifest.Manifest, files []File) (Result, error) {
	var kept []File
	for _, f := range files {
		p := clean(f.Path)
		if p == "" || junk(p) {
			continue
		}
		f.Path = p
		kept = append(kept, f)
	}
	if len(kept) == 0 {
		return Result{}, ErrEmpty
	}
	for _, l := range layouts {
		entries, skipped, ok, err := l.match(game, kept)
		if err != nil {
			return Result{}, err
		}
		if ok {
			return finish(l.kind, l.name, entries, skipped)
		}
	}
	if strings.HasPrefix(game, retroarch.Platform+":") {
		if entries, ok := retroarchPlain(current, kept); ok {
			return finish("retroarch", Names["retroarch"], entries, nil)
		}
	}
	entries, err := plain(current, kept)
	if err != nil {
		return Result{}, err
	}
	return finish("plain", Names["plain"], entries, nil)
}

// downloadName is how the panel names a download:
// <platform>-<title id>-<player>-<version>.zip. A Wii U id's halves are
// joined by a dash there too.
var downloadName = regexp.MustCompile(`^(switch|wiiu|retroarch)-([0-9A-Fa-f]{32}|[0-9A-Fa-f]{16}|[0-9A-Fa-f]{8}-[0-9A-Fa-f]{8})-.*\.zip$`)

// CheckName refuses a zip the panel downloaded for another game. Its
// contents can't say which game it was, but its name can, as long as
// nobody renamed it.
func CheckName(name, game string) error {
	m := downloadName.FindStringSubmatch(path.Base(clean(name)))
	if m == nil {
		return nil
	}
	if got := m[1] + ":" + strings.ToUpper(m[2]); got != game {
		other := OtherGame{m[1], strings.ToUpper(m[2])}
		if _, low, ok := strings.Cut(other.ID, "-"); ok {
			other.ID = low
		}
		return other
	}
	return nil
}

// OtherGame is ErrOtherGame with what the upload said about its game.
type OtherGame struct {
	Platform string // "switch" or "wiiu"
	ID       string // a Switch title id, or the low half of a Wii U one
}

func (o OtherGame) Error() string        { return string(ErrOtherGame) }
func (o OtherGame) Is(target error) bool { return target == ErrOtherGame }

// Matches reports whether game, such as "switch:0100F2C0115B6000", is
// the game o describes. Eden's newer folders clear a Switch title id's
// last byte, and Cemu's folders only show a Wii U id's low half.
func (o OtherGame) Matches(game string) bool {
	platform, id, _ := strings.Cut(strings.ToUpper(game), ":")
	switch {
	case strings.ToLower(platform) != o.Platform:
		return false
	case o.Platform == "switch":
		return len(id) == 16 && len(o.ID) == 16 && id[:14] == o.ID[:14]
	case o.Platform == "retroarch":
		return id == o.ID
	default:
		return strings.HasSuffix(id, "-"+o.ID)
	}
}

func finish(kind, name string, entries []manifest.Entry, skipped []string) (Result, error) {
	if len(entries) == 0 {
		return Result{}, ErrEmpty
	}
	m, err := manifest.New(entries)
	if err != nil {
		return Result{}, Problem("A file name in that upload can't be used: " + strings.TrimPrefix(err.Error(), "manifest: "))
	}
	return Result{Kind: kind, Layout: name, Manifest: m, Skipped: skipped}, nil
}

// clean turns a path from a zip or a browser into a/b/c form.
func clean(p string) string {
	p = strings.ReplaceAll(p, `\`, "/")
	p = path.Clean("/" + p)
	return strings.TrimPrefix(p, "/")
}

// junk is what operating systems leave in folders and zips.
func junk(p string) bool {
	base := path.Base(p)
	return strings.HasPrefix(p, "__MACOSX/") || strings.Contains(p, "/__MACOSX/") ||
		base == ".DS_Store" || base == "Thumbs.db" || base == "desktop.ini" || strings.HasPrefix(base, "._")
}

// titleID is the Switch title id in a game id, or "".
func titleID(game string) string {
	if id, ok := strings.CutPrefix(game, "switch:"); ok {
		return strings.ToUpper(id)
	}
	return ""
}

// levels returns the upload as it is, then with the folder every file
// shares removed, again and again: the ways it could be wrapped. Zips and
// folder uploads usually add one or two such folders.
func levels(files []File) [][]File {
	out := [][]File{files}
	for {
		first, _, ok := strings.Cut(files[0].Path, "/")
		if !ok {
			return out
		}
		for _, f := range files[1:] {
			if top, _, ok := strings.Cut(f.Path, "/"); !ok || top != first {
				return out
			}
		}
		next := make([]File, len(files))
		for i, f := range files {
			next[i] = f
			next[i].Path = f.Path[len(first)+1:]
		}
		files = next
		out = append(out, files)
	}
}

func entry(area string, f File, rel string) manifest.Entry {
	return manifest.Entry{Path: area + "/" + rel, Size: f.Size, SHA256: f.SHA256}
}

// crossaverZip is the panel's own Download: account/ and device/ at the top.
func crossaverZip(_ string, files []File) ([]manifest.Entry, []string, bool, error) {
next:
	for _, level := range levels(files) {
		out := make([]manifest.Entry, 0, len(level))
		for _, f := range level {
			area, rest, _ := strings.Cut(f.Path, "/")
			if (area != manifest.AreaAccount && area != manifest.AreaDevice) || rest == "" {
				continue next
			}
			out = append(out, entry(area, f, rest))
		}
		return out, nil, true, nil
	}
	return nil, nil, false, nil
}

var (
	// nand/user/save/0000000000000000/<user>/<title>/…, a zero user being the device save.
	yuzuLegacy = regexp.MustCompile(`(?:^|/)save/0{16}/([0-9A-Fa-f]{32})/([0-9A-Fa-f]{16})/(.+)$`)
	// nand/user/save/account/<user>/<title & ~0xFF>/0/… and device/<title & ~0xFF>/0/…
	yuzuAccount = regexp.MustCompile(`(?:^|/)account/([0-9A-Fa-f]{32})/([0-9A-Fa-f]{16})/0/(.+)$`)
	yuzuDevice  = regexp.MustCompile(`(?:^|/)device/([0-9A-Fa-f]{16})/0/(.+)$`)
)

func yuzu(game string, files []File) ([]manifest.Entry, []string, bool, error) {
	want := titleID(game)
	// Each area's files, from the legacy and the newer folders. Like
	// Eden, the newer folder wins when both exist, which is also how an
	// Eden download from the panel (which has both) comes back in.
	type key struct {
		area  string
		newer bool
	}
	found := map[key][]manifest.Entry{}
	var skipped []string
	users, titles := map[string]bool{}, map[string]bool{}
	for _, f := range files {
		var k key
		var user, title, rest string
		if m := yuzuLegacy.FindStringSubmatch(f.Path); m != nil {
			k.area, user, title, rest = manifest.AreaAccount, strings.ToUpper(m[1]), strings.ToUpper(m[2]), m[3]
			if strings.Trim(user, "0") == "" {
				k.area, user = manifest.AreaDevice, ""
			}
		} else if m := yuzuAccount.FindStringSubmatch(f.Path); m != nil {
			k = key{manifest.AreaAccount, true}
			user, title, rest = swapUID(m[1]), strings.ToUpper(m[2]), m[3]
		} else if m := yuzuDevice.FindStringSubmatch(f.Path); m != nil {
			k = key{manifest.AreaDevice, true}
			title, rest = strings.ToUpper(m[1]), m[2]
		} else {
			skipped = append(skipped, f.Path)
			continue
		}
		// The newer folders drop the title id's last byte.
		if want != "" && title[:14] != want[:14] {
			return nil, nil, false, OtherGame{"switch", title}
		}
		titles[title[:14]] = true
		if user != "" {
			users[user] = true
		}
		found[k] = append(found[k], entry(k.area, f, rest))
	}
	if len(found) == 0 {
		return nil, nil, false, nil
	}
	if len(users) > 1 || len(titles) > 1 {
		return nil, nil, false, ErrSeveral
	}
	var out []manifest.Entry
	for _, area := range []string{manifest.AreaAccount, manifest.AreaDevice} {
		use, drop := found[key{area, true}], found[key{area, false}]
		if len(use) == 0 {
			use, drop = drop, nil
		}
		out = append(out, use...)
		for _, e := range drop {
			skipped = append(skipped, "legacy copy of "+e.Path)
		}
	}
	return out, skipped, true, nil
}

// swapUID converts a user id between the two spellings Eden uses: the
// legacy folder prints it as a number, high half first, in uppercase; the
// newer one prints its bytes in memory order, which is the reverse, in
// lowercase. See docs/emulators.md.
func swapUID(uid string) string {
	b, err := hex.DecodeString(uid)
	if err != nil || len(b) != 16 {
		return strings.ToUpper(uid)
	}
	slices.Reverse(b)
	return strings.ToUpper(hex.EncodeToString(b))
}

var (
	// mlc01/usr/save/<high>/<low>/user/<persistent id>/… and …/user/common/…
	cemuUser   = regexp.MustCompile(`(?:^|/)(?:([0-9A-Fa-f]{8})/)?user/([0-9A-Fa-f]{8}|common)/(.+)$`)
	cemuWiiUID = regexp.MustCompile(`^wiiu:[0-9A-Fa-f]{8}-([0-9A-Fa-f]{8})$`)
)

func cemu(game string, files []File) ([]manifest.Entry, []string, bool, error) {
	var want string
	if m := cemuWiiUID.FindStringSubmatch(game); m != nil {
		want = strings.ToUpper(m[1])
	}
	var out []manifest.Entry
	var skipped []string
	users, games := map[string]bool{}, map[string]bool{}
	matched := false
	for _, f := range files {
		m := cemuUser.FindStringSubmatch(f.Path)
		if m == nil {
			skipped = append(skipped, f.Path) // meta/, which Cemu writes itself
			continue
		}
		matched = true
		if low := strings.ToUpper(m[1]); low != "" {
			if want != "" && low != want {
				return nil, nil, false, OtherGame{"wiiu", low}
			}
			games[low] = true
		}
		if m[2] == "common" {
			out = append(out, entry(manifest.AreaDevice, f, m[3]))
			continue
		}
		users[strings.ToLower(m[2])] = true
		out = append(out, entry(manifest.AreaAccount, f, m[3]))
	}
	if !matched {
		return nil, nil, false, nil
	}
	if len(users) > 1 || len(games) > 1 {
		return nil, nil, false, ErrSeveral
	}
	return out, skipped, true, nil
}

var saveID = regexp.MustCompile(`^[0-9A-Fa-f]{16}$`)

// ryujinx is bis/user/save/<save id>/ with two copies of the save: 0/,
// committed, and 1/, the working copy Ryujinx writes first. Both hold the
// same file names, which is what tells it apart from a save that happens
// to have folders called 0 and 1.
func ryujinx(_ string, files []File) ([]manifest.Entry, []string, bool, error) {
	for _, level := range levels(files) {
		copies := map[string]map[string]File{"0": {}, "1": {}}
		ids := map[string]bool{}
		fits := true
		for _, f := range level {
			segs := strings.SplitN(f.Path, "/", 3)
			if len(segs) == 3 && saveID.MatchString(segs[0]) {
				ids[strings.ToUpper(segs[0])] = true
				segs = segs[1:]
			} else {
				segs = strings.SplitN(f.Path, "/", 2)
			}
			if len(segs) < 2 || copies[segs[0]] == nil {
				fits = false
				break
			}
			copies[segs[0]][segs[len(segs)-1]] = f
		}
		if !fits || len(copies["0"]) == 0 || len(copies["0"]) != len(copies["1"]) {
			continue
		}
		for name := range copies["0"] {
			if _, ok := copies["1"][name]; !ok {
				fits = false
			}
		}
		if !fits {
			continue
		}
		if len(ids) > 1 {
			return nil, nil, false, ErrSeveral
		}
		var out []manifest.Entry
		var skipped []string
		for name, f := range copies["0"] {
			out = append(out, entry(manifest.AreaAccount, f, name))
		}
		for _, f := range copies["1"] {
			skipped = append(skipped, f.Path)
		}
		return out, skipped, true, nil
	}
	return nil, nil, false, nil
}

// retroarchLayout matches a RetroArch saves/ folder (with or without wrapper
// folders, e.g. "saves/Snes9x/Game.srm" or "RetroArch/saves/Game.srm").
func retroarchLayout(game string, files []File) ([]manifest.Entry, []string, bool, error) {
	if !strings.HasPrefix(game, retroarch.Platform+":") {
		return nil, nil, false, nil
	}
	var out []manifest.Entry
	var skipped []string
	games := map[string]bool{}
	matched := false
	for _, f := range files {
		rel, ok := cutSavesDir(f.Path)
		if !ok {
			skipped = append(skipped, f.Path)
			continue
		}
		info, ok := retroarch.ParseSavePath(rel)
		if !ok {
			skipped = append(skipped, f.Path)
			continue
		}
		matched = true
		games[info.GameID] = true
		out = append(out, entry(manifest.AreaAccount, f, info.RelPath))
	}
	if !matched {
		return nil, nil, false, nil
	}
	if len(games) > 1 {
		return nil, nil, false, ErrSeveral
	}
	for gid := range games {
		if gid != game {
			_, id, _ := strings.Cut(gid, ":")
			return nil, nil, false, OtherGame{retroarch.Platform, id}
		}
	}
	return out, skipped, true, nil
}

func cutSavesDir(p string) (string, bool) {
	if rest, ok := strings.CutPrefix(p, "saves/"); ok && rest != "" {
		return rest, true
	}
	if _, rest, ok := strings.Cut(p, "/saves/"); ok && rest != "" {
		return rest, true
	}
	return "", false
}

// retroarchPlain maps loose save files (like a single uploaded Game.srm) onto
// the current RetroArch save's directory prefix when the current save lives in
// a core/content subfolder (e.g. account/Snes9x/Game.srm).
func retroarchPlain(current manifest.Manifest, files []File) ([]manifest.Entry, bool) {
	if current.Empty() {
		return nil, false
	}
	var dir string
	for _, e := range current.Entries() {
		rest, ok := strings.CutPrefix(e.Path, manifest.AreaAccount+"/")
		if !ok {
			continue
		}
		d := path.Dir(rest)
		if d == "." {
			return nil, false
		}
		if dir == "" {
			dir = d
		} else if dir != d {
			return nil, false
		}
	}
	if dir == "" {
		return nil, false
	}
	// Only apply when every uploaded file is a loose file (no subfolder).
	for _, f := range files {
		if strings.Contains(f.Path, "/") {
			return nil, false
		}
		if _, ok := retroarch.ParseSavePath(dir + "/" + f.Path); !ok {
			return nil, false
		}
	}
	out := make([]manifest.Entry, len(files))
	for i, f := range files {
		out[i] = entry(manifest.AreaAccount, f, dir+"/"+f.Path)
	}
	return out, true
}

// backupFolder looks like a JKSV or Checkpoint backup's name, which
// carries the date it was made.
var backupFolder = regexp.MustCompile(`\d{4}[-.]\d{2}[-.]\d{2}`)

// plain is a folder whose contents are the save: what JKSV, Checkpoint
// and SaveMii produce, or files picked by hand. How many wrapping folders
// to drop is decided by the current save: the depth whose paths match the
// most of its files. With no current save (or nothing in common), every
// shared folder goes, which is right for the usual single wrapper.
func plain(current manifest.Manifest, files []File) ([]manifest.Entry, error) {
	have := map[string]bool{}
	for _, e := range current.Entries() {
		if rest, ok := strings.CutPrefix(e.Path, manifest.AreaAccount+"/"); ok {
			have[rest] = true
		}
	}
	all := levels(files)
	best, bestScore := all[len(all)-1], 0
	for _, level := range all {
		score := 0
		for _, f := range level {
			if have[f.Path] {
				score++
			}
		}
		if score > bestScore {
			best, bestScore = level, score
		}
	}
	files = best

	tops := map[string]bool{}
	loose := false
	for _, f := range files {
		top, _, ok := strings.Cut(f.Path, "/")
		if !ok {
			loose = true
			continue
		}
		tops[top] = true
	}
	if !loose && len(tops) > 1 {
		dated := 0
		for t := range tops {
			if backupFolder.MatchString(t) {
				dated++
			}
		}
		if dated == len(tops) {
			return nil, ErrBackups
		}
	}
	out := make([]manifest.Entry, len(files))
	for i, f := range files {
		out[i] = entry(manifest.AreaAccount, f, f.Path)
	}
	return out, nil
}
