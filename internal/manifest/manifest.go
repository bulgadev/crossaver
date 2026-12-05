// Package manifest describes the content of one save as a sorted list of
// files, and gives that list a stable hash.
//
// The canonical form is shared with the console clients (console/core), so
// it is specified byte for byte in docs/protocol.md. Any change here is a
// protocol change.
package manifest

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Limits keep a malicious or broken client from making the server do
// unbounded work. A Switch save path is at most 0x300 bytes, so 1024 leaves
// room for the "account/" or "device/" prefix.
const (
	MaxEntries  = 10000
	MaxPathLen  = 1024
	MaxFileSize = 1 << 30
)

// The two areas a save can have. See docs/architecture.md, "Line".
const (
	AreaAccount = "account"
	AreaDevice  = "device"
)

// Entry is one file in a save.
type Entry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Manifest is a validated, sorted list of entries. The zero value is the
// empty manifest, which means "no save".
type Manifest struct {
	entries []Entry
}

// New validates entries and returns them as a Manifest sorted by path.
// It rejects duplicates rather than picking one, because a client that
// sends two versions of a file has a bug we want to hear about.
func New(entries []Entry) (Manifest, error) {
	if len(entries) > MaxEntries {
		return Manifest{}, fmt.Errorf("manifest: %d entries, limit is %d", len(entries), MaxEntries)
	}
	sorted := make([]Entry, len(entries))
	copy(sorted, entries)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })

	for i, e := range sorted {
		if err := ValidatePath(e.Path); err != nil {
			return Manifest{}, err
		}
		if e.Size < 0 || e.Size > MaxFileSize {
			return Manifest{}, fmt.Errorf("manifest: %q: size %d out of range", e.Path, e.Size)
		}
		if !IsHash(e.SHA256) {
			return Manifest{}, fmt.Errorf("manifest: %q: bad sha256 %q", e.Path, e.SHA256)
		}
		if i > 0 && sorted[i-1].Path == e.Path {
			return Manifest{}, fmt.Errorf("manifest: duplicate path %q", e.Path)
		}
	}
	return Manifest{entries: sorted}, nil
}

// Entries returns a copy of the entries in canonical order.
func (m Manifest) Entries() []Entry {
	out := make([]Entry, len(m.entries))
	copy(out, m.entries)
	return out
}

// Empty reports whether the manifest has no files, which the protocol
// treats as "this device has no save for the game".
func (m Manifest) Empty() bool { return len(m.entries) == 0 }

// TotalSize is the sum of all file sizes.
func (m Manifest) TotalSize() int64 {
	var n int64
	for _, e := range m.entries {
		n += e.Size
	}
	return n
}

// Canonical returns the bytes the content hash is computed over: one line
// per entry, "<sha256> <size> <path>\n", in path order.
func (m Manifest) Canonical() []byte {
	var b bytes.Buffer
	for _, e := range m.entries {
		b.WriteString(e.SHA256)
		b.WriteByte(' ')
		b.WriteString(strconv.FormatInt(e.Size, 10))
		b.WriteByte(' ')
		b.WriteString(e.Path)
		b.WriteByte('\n')
	}
	return b.Bytes()
}

// Hash is the SHA-256 of the canonical form, in lowercase hex. Two saves
// with the same files have the same hash on every client.
func (m Manifest) Hash() string {
	sum := sha256.Sum256(m.Canonical())
	return hex.EncodeToString(sum[:])
}

// Parse reads a canonical form back. It is strict: Parse(m.Canonical())
// must round-trip, and nothing else should parse.
func Parse(canonical []byte) (Manifest, error) {
	if len(canonical) == 0 {
		return Manifest{}, nil
	}
	if canonical[len(canonical)-1] != '\n' {
		return Manifest{}, errors.New("manifest: canonical form must end in a newline")
	}
	lines := strings.Split(string(canonical[:len(canonical)-1]), "\n")
	entries := make([]Entry, 0, len(lines))
	for _, line := range lines {
		hash, rest, ok1 := strings.Cut(line, " ")
		size, path, ok2 := strings.Cut(rest, " ")
		if !ok1 || !ok2 {
			return Manifest{}, fmt.Errorf("manifest: malformed line %q", line)
		}
		n, err := strconv.ParseInt(size, 10, 64)
		if err != nil || strconv.FormatInt(n, 10) != size {
			return Manifest{}, fmt.Errorf("manifest: bad size in line %q", line)
		}
		entries = append(entries, Entry{Path: path, Size: n, SHA256: hash})
	}
	m, err := New(entries)
	if err != nil {
		return Manifest{}, err
	}
	if !bytes.Equal(m.Canonical(), canonical) {
		return Manifest{}, errors.New("manifest: input is not in canonical order")
	}
	return m, nil
}

// ValidatePath checks a save-relative path: UTF-8, '/' separated, starting
// with an area, no empty, "." or ".." segments, and no control characters.
// These rules are what make it safe to join the path onto a save root on
// any client.
func ValidatePath(p string) error {
	if len(p) == 0 || len(p) > MaxPathLen {
		return fmt.Errorf("manifest: path length %d out of range", len(p))
	}
	if !utf8.ValidString(p) {
		return fmt.Errorf("manifest: path %q is not UTF-8", p)
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f || r == '\\' {
			return fmt.Errorf("manifest: path %q contains a forbidden character", p)
		}
	}
	segments := strings.Split(p, "/")
	if len(segments) < 2 || (segments[0] != AreaAccount && segments[0] != AreaDevice) {
		return fmt.Errorf("manifest: path %q must start with %s/ or %s/", p, AreaAccount, AreaDevice)
	}
	for _, s := range segments[1:] {
		if s == "" || s == "." || s == ".." {
			return fmt.Errorf("manifest: path %q has an empty or relative segment", p)
		}
	}
	return nil
}

// IsHash reports whether s is a lowercase hex SHA-256.
func IsHash(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// EmptyHash is the hash of the empty manifest (the SHA-256 of zero bytes).
// Clients compare against it to recognise "no save" without building a
// manifest.
const EmptyHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
