package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// The downloads page lists the files for each platform. They come from
// the server's own downloads folder (Config.Downloads) first; a platform
// with nothing there gets the files of the latest GitHub release instead.
// docs/homepage.md explains both.

// releasesAPI is where the downloads page asks for the latest release.
// Tests point it at a fake.
var releasesAPI = "https://api.github.com/repos/bulgadev/crossaver/releases/latest"

func (p *panel) downloadPage(w http.ResponseWriter, r *http.Request) {
	local, err := readLocalRelease(p.Downloads)
	if err != nil {
		p.Log.Error("downloads folder", "error", err)
	}
	var gh *release
	var ghErr error
	known := true
	if !local.complete() {
		gh, ghErr, known = p.releases.latest()
	}
	p.render(w, r, downloadsPage(p.site(), downloadsFrom(local, gh, ghErr, known)))
}

// downloadFile serves one file from the downloads folder. Only names the
// page would list are served, so nothing else in the folder leaks out.
func (p *panel) downloadFile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if p.Downloads == "" || !releaseFile(name) {
		http.NotFound(w, r)
		return
	}
	root, err := os.OpenRoot(p.Downloads)
	if err != nil {
		p.Log.Error("downloads folder", "error", err)
		http.NotFound(w, r)
		return
	}
	defer root.Close()
	if fi, err := root.Stat(name); err != nil || !fi.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "public, max-age=600")
	http.ServeFileFS(w, r, root.FS(), name)
}

// ----- What's on offer -----

type release struct {
	Tag       string    `json:"tag_name"`
	URL       string    `json:"html_url"`
	Published time.Time `json:"published_at"`
	Assets    []asset   `json:"assets"`
}

type asset struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	URL  string `json:"browser_download_url"`
}

// assetKinds maps the file names in docs/releasing.md to a platform and
// a description. The first match wins, so the server's Linux tarballs come
// before the agent's. os marks the file the "Download for …" button offers
// on that system.
var assetKinds = []struct {
	platform, what, os string
	match              func(name string) bool
}{
	{"windows", "Installer", "windows", suffix("-windows-amd64-setup.exe")},
	{"windows", "Zip, without the installer", "", suffix("-windows-amd64.zip")},
	{"macos", "App", "mac", suffix("-macos.dmg")},
	{"macos", "Command line only", "", suffix("-macos.tar.gz")},
	{"server", "Linux, x86-64, without Docker", "", both("crossaver-server-", "-linux-amd64.tar.gz")},
	{"server", "Linux, ARM64, without Docker", "", both("crossaver-server-", "-linux-arm64.tar.gz")},
	{"linux", "Debian and Ubuntu, x86-64", "linux", suffix("_amd64.deb")},
	{"linux", "Debian and Ubuntu, ARM64", "linux-arm64", suffix("_arm64.deb")},
	{"linux", "Any distribution, x86-64", "", suffix("-linux-amd64.tar.gz")},
	{"linux", "Any distribution, ARM64", "", suffix("-linux-arm64.tar.gz")},
	{"android", "APK (Android 8 or later)", "android", suffix(".apk")},
	{"switch", "Homebrew app", "", suffix(".nro")},
	{"wiiu", "Aroma plugin", "", suffix(".wps")},
}

// platforms is the order of the cards.
var platforms = []struct{ key, name, image string }{
	{"windows", "Windows", "windows.svg"},
	{"macos", "macOS", "mac.svg"},
	{"linux", "Linux", "tux.svg"},
	{"android", "Android", "android.svg"},
	{"switch", "Nintendo Switch", "switch.svg"},
	{"wiiu", "Wii U", "wiiu.svg"},
	{"server", "Your own server", "docker.svg"},
}

func suffix(s string) func(string) bool {
	return func(name string) bool { return strings.HasSuffix(name, s) }
}

func both(prefix, end string) func(string) bool {
	return func(name string) bool { return strings.HasPrefix(name, prefix) && strings.HasSuffix(name, end) }
}

// releaseFile reports whether name is a file the page knows.
func releaseFile(name string) bool {
	if name == "SHA256SUMS" {
		return true
	}
	if strings.ContainsAny(name, `/\`) || strings.HasPrefix(name, ".") {
		return false
	}
	for _, k := range assetKinds {
		if k.match(name) {
			return true
		}
	}
	return false
}

// ----- The downloads folder -----

// localRelease is what the downloads folder holds: the release files, and
// a file named "version" with the version they're from. Its date is the
// version file's.
type localRelease struct {
	*release
	platforms map[string]bool
}

func readLocalRelease(dir string) (localRelease, error) {
	if dir == "" {
		return localRelease{}, nil
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return localRelease{}, nil
	}
	if err != nil {
		return localRelease{}, err
	}
	rel := &release{}
	if b, err := os.ReadFile(filepath.Join(dir, "version")); err == nil {
		rel.Tag = strings.TrimSpace(string(b))
		if fi, err := os.Stat(filepath.Join(dir, "version")); err == nil {
			rel.Published = fi.ModTime()
		}
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || !releaseFile(e.Name()) {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			return localRelease{}, err
		}
		rel.Assets = append(rel.Assets, asset{Name: e.Name(), Size: fi.Size(), URL: "/download/files/" + url.PathEscape(e.Name())})
	}
	if len(rel.Assets) == 0 {
		return localRelease{}, nil
	}
	l := localRelease{release: rel, platforms: map[string]bool{}}
	for _, a := range rel.Assets {
		for _, k := range assetKinds {
			if k.match(a.Name) {
				l.platforms[k.platform] = true
				break
			}
		}
	}
	return l, nil
}

// complete reports whether every platform with files has some here, so
// GitHub needn't be asked.
func (l localRelease) complete() bool {
	for _, p := range platforms {
		if p.key != "server" && !l.platforms[p.key] {
			return false
		}
	}
	return true
}

// ----- The latest release, from GitHub -----

// releases asks GitHub for the latest release in the background, at most
// once an hour, and once every five minutes while GitHub fails and there's
// no earlier answer. A page never waits for GitHub: it shows what's known.
// Unauthenticated, GitHub allows 60 requests an hour.
type releases struct {
	api    string
	client *http.Client

	mu       sync.Mutex
	checked  time.Time // when the last request started
	fetching bool
	known    bool     // some request has finished
	rel      *release // nil until there is a release
	err      error    // the last failure, while rel is nil
}

const (
	releasesFresh = time.Hour
	releasesRetry = 5 * time.Minute
)

// latest is the newest published release as far as is known, and starts
// a request when that's out of date. known is false until the first
// request finishes. A nil release with no error means there's no release
// yet, or the repository is private.
func (rs *releases) latest() (rel *release, err error, known bool) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	wait := releasesFresh
	if rs.err != nil {
		wait = releasesRetry
	}
	if !rs.fetching && (rs.checked.IsZero() || time.Since(rs.checked) >= wait) {
		rs.fetching, rs.checked = true, time.Now()
		go rs.refresh()
	}
	return rs.rel, rs.err, rs.known
}

func (rs *releases) refresh() {
	rel, err := rs.fetch()
	rs.mu.Lock()
	defer rs.mu.Unlock()
	rs.fetching, rs.known = false, true
	if err != nil {
		if rs.rel == nil {
			rs.err = err
		}
		return
	}
	rs.rel, rs.err = rel, nil
}

func (rs *releases) fetch() (*release, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rs.api, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "crossaver-server")
	resp, err := rs.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, nil
	default:
		return nil, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	var rel release
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return nil, err
	}
	return &rel, nil
}

// ----- What the page shows -----

type downloads struct {
	Version   string
	Date      time.Time
	Released  bool   // a published GitHub release, rather than a build on this server
	Notes     string // the release's page on GitHub
	Sums      string // SHA256SUMS
	Platforms []platform
	// For returns the file the "Download for …" button offers on each
	// system: windows, mac, linux, linux-arm64.
	For map[string]downloadFile
	// With no files at all, why not.
	Checking, Missing, Failed bool
}

type platform struct {
	Key, Name, Image string
	// Version is set when this platform's files come from another version
	// than the one at the top of the page.
	Version string
	Files   []downloadFile
}

type downloadFile struct {
	What string
	Name string
	URL  string
	Size int64
}

func downloadsFrom(local localRelease, gh *release, ghErr error, known bool) downloads {
	d := downloads{For: map[string]downloadFile{}}
	top := local.release
	if top == nil {
		top = gh
		d.Released = gh != nil
	}
	if top == nil {
		d.Checking, d.Failed, d.Missing = !known, known && ghErr != nil, known && ghErr == nil
	} else {
		d.Version, d.Date = strings.TrimPrefix(top.Tag, "v"), top.Published
		if d.Released {
			d.Notes = top.URL
		}
	}
	for _, p := range platforms {
		pl := platform{Key: p.key, Name: p.name, Image: p.image}
		from := local.release
		if !local.platforms[p.key] {
			from = gh
		}
		if from != nil {
			pl.Files = filesFor(from, p.key, d.For)
			if len(pl.Files) > 0 && from != top {
				pl.Version = strings.TrimPrefix(from.Tag, "v")
			}
		}
		d.Platforms = append(d.Platforms, pl)
	}
	for _, rel := range []*release{local.release, gh} {
		if rel == nil || d.Sums != "" {
			continue
		}
		for _, a := range rel.Assets {
			if a.Name == "SHA256SUMS" {
				d.Sums = a.URL
			}
		}
	}
	return d
}

// filesFor is a release's files for one platform, in assetKinds order,
// noting in buttons the ones the "Download for …" button offers.
func filesFor(rel *release, key string, buttons map[string]downloadFile) []downloadFile {
	var files []downloadFile
	taken := map[string]bool{}
	for _, k := range assetKinds {
		for _, a := range rel.Assets {
			if taken[a.Name] || !k.match(a.Name) {
				continue
			}
			taken[a.Name] = true
			if k.platform != key {
				continue
			}
			f := downloadFile{What: k.what, Name: a.Name, URL: a.URL, Size: a.Size}
			files = append(files, f)
			if k.os != "" {
				buttons[k.os] = f
			}
		}
	}
	return files
}

// releaseDate is "3 Dec 2026".
func releaseDate(t time.Time) string { return t.UTC().Format("2 Jan 2006") }

// osName names a system for the "Download for …" button.
func osName(key string) string {
	switch key {
	case "windows":
		return "Windows"
	case "mac":
		return "macOS"
	case "linux-arm64":
		return "Linux (ARM64)"
	case "android":
		return "Android"
	}
	return "Linux"
}

// artHeight is the height of a card's picture, also set in the HTML so the
// picture keeps its size before the stylesheet loads.
func artHeight(key string) string {
	if key == "windows" {
		return "56"
	}
	return "72"
}
