package manifest

import (
	"strings"
	"testing"
)

const (
	hashA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	hashB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func TestCanonicalIsSortedAndStable(t *testing.T) {
	m, err := New([]Entry{
		{Path: "device/b.bin", Size: 2, SHA256: hashB},
		{Path: "account/save0.dat", Size: 10, SHA256: hashA},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := hashA + " 10 account/save0.dat\n" + hashB + " 2 device/b.bin\n"
	if got := string(m.Canonical()); got != want {
		t.Fatalf("canonical:\n%s\nwant:\n%s", got, want)
	}

	// Input order must not matter.
	m2, _ := New([]Entry{
		{Path: "account/save0.dat", Size: 10, SHA256: hashA},
		{Path: "device/b.bin", Size: 2, SHA256: hashB},
	})
	if m.Hash() != m2.Hash() {
		t.Fatal("hash depends on input order")
	}
}

// The console core implements the same format. This vector is copied into
// its tests, so both sides are checked against the same bytes.
func TestKnownVector(t *testing.T) {
	m, err := New([]Entry{
		{Path: "account/save0.dat", Size: 10, SHA256: hashA},
		{Path: "device/b.bin", Size: 2, SHA256: hashB},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Also checkable by hand:
	//   printf '<64 a> 10 account/save0.dat\n<64 b> 2 device/b.bin\n' | sha256sum
	const want = "7836286eb057c75ae6171a610a905511fe5c8efd3ed697ab268c3d32c05b2986"
	if got := m.Hash(); got != want {
		t.Fatalf("hash = %s, want %s", got, want)
	}
}

func TestEmpty(t *testing.T) {
	var m Manifest
	if !m.Empty() || m.Hash() != EmptyHash {
		t.Fatal("zero manifest is not the empty manifest")
	}
}

func TestRejects(t *testing.T) {
	cases := map[string][]Entry{
		"no area":        {{Path: "save.dat", Size: 1, SHA256: hashA}},
		"unknown area":   {{Path: "other/save.dat", Size: 1, SHA256: hashA}},
		"area only":      {{Path: "account", Size: 1, SHA256: hashA}},
		"dotdot":         {{Path: "account/../x", Size: 1, SHA256: hashA}},
		"dot":            {{Path: "account/./x", Size: 1, SHA256: hashA}},
		"empty segment":  {{Path: "account//x", Size: 1, SHA256: hashA}},
		"trailing slash": {{Path: "account/x/", Size: 1, SHA256: hashA}},
		"backslash":      {{Path: `account/a\b`, Size: 1, SHA256: hashA}},
		"newline":        {{Path: "account/a\nb", Size: 1, SHA256: hashA}},
		"negative size":  {{Path: "account/a", Size: -1, SHA256: hashA}},
		"upper hash":     {{Path: "account/a", Size: 1, SHA256: strings.ToUpper(hashA)}},
		"short hash":     {{Path: "account/a", Size: 1, SHA256: "abc"}},
		"duplicate": {
			{Path: "account/a", Size: 1, SHA256: hashA},
			{Path: "account/a", Size: 2, SHA256: hashB},
		},
	}
	for name, entries := range cases {
		if _, err := New(entries); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestParseRoundTrip(t *testing.T) {
	m, _ := New([]Entry{
		{Path: "account/dir with space/file", Size: 0, SHA256: hashA},
		{Path: "device/é.bin", Size: 123456, SHA256: hashB},
	})
	back, err := Parse(m.Canonical())
	if err != nil {
		t.Fatal(err)
	}
	if back.Hash() != m.Hash() {
		t.Fatal("round trip changed the hash")
	}
}

func TestParseIsStrict(t *testing.T) {
	bad := []string{
		hashA + " 1 account/a",                              // no newline
		hashA + " 01 account/a\n",                           // non-canonical number
		hashB + " 1 device/b\n" + hashA + " 1 account/a\n", // unsorted
		hashA + "  1 account/a\n",                           // double space
	}
	for _, s := range bad {
		if _, err := Parse([]byte(s)); err == nil {
			t.Errorf("parsed %q", s)
		}
	}
}
