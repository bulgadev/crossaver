package autostart

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestQuoteExec(t *testing.T) {
	for in, want := range map[string]string{
		"/usr/bin/crossaver":         "/usr/bin/crossaver",
		"tray":                       "tray",
		"/home/me/My Apps/crossaver": `"/home/me/My Apps/crossaver"`,
		`/opt/a"b$c`:                 `"/opt/a\"b\$c"`,
		"/opt/100%/crossaver":        "/opt/100%%/crossaver",
		"":                           `""`,
	} {
		if got := quoteExec(in); got != want {
			t.Errorf("quoteExec(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestQuoteWindows(t *testing.T) {
	for in, want := range map[string]string{
		`C:\crossaver\crossaver.exe`:               `C:\crossaver\crossaver.exe`,
		`C:\Program Files\crossaver\crossaver.exe`: `"C:\Program Files\crossaver\crossaver.exe"`,
		`C:\a b\`:  `"C:\a b\\"`,
		`say "hi"`: `"say \"hi\""`,
		`a\"b c`:   `"a\\\"b c"`,
		``:         `""`,
	} {
		if got := quoteWindows(in); got != want {
			t.Errorf("quoteWindows(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestEnableDisable(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("writes the Linux entry; macOS and Windows are checked by hand, see docs/pc-agent.md")
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if on, err := Enabled(); err != nil || on {
		t.Fatalf("before: %v %v", on, err)
	}
	if err := Enable(Entry{Exe: "/opt/my apps/crossaver", Args: []string{"tray"}}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "autostart", "crossaver.desktop"))
	if err != nil || !strings.Contains(string(b), "\nExec=\"/opt/my apps/crossaver\" tray\n") {
		t.Fatalf("entry: %s %v", b, err)
	}
	if on, _ := Enabled(); !on {
		t.Fatal("not enabled after Enable")
	}
	for range 2 { // the second time there's nothing to remove
		if err := Disable(); err != nil {
			t.Fatal(err)
		}
	}
	if on, _ := Enabled(); on {
		t.Fatal("still enabled after Disable")
	}
}
