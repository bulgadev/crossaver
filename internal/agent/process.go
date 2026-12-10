package agent

import (
	"bytes"
	"encoding/csv"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// runningProcesses returns the executable names of running processes,
// lowercased. It uses what each OS has without extra dependencies: /proc
// on Linux, tasklist on Windows, ps elsewhere.
func runningProcesses() (map[string]bool, error) {
	names := map[string]bool{}
	add := func(s string) {
		if s = strings.TrimSpace(s); s != "" {
			names[strings.ToLower(filepath.Base(s))] = true
		}
	}

	switch runtime.GOOS {
	case "android":
		// Android isolates /proc per app, so no emulator ever looks open
		// here. That's why the Android app only syncs when the player asks
		// (in the app or from its Quick Settings tile), never on its own.
		return names, nil
	case "linux":
		entries, err := os.ReadDir("/proc")
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if e.Name()[0] < '0' || e.Name()[0] > '9' {
				continue
			}
			// comm is cut at 15 bytes, so read argv[0] too. An AppImage or
			// a Flatpak shows up under its real binary in one of the two.
			if b, err := os.ReadFile(filepath.Join("/proc", e.Name(), "comm")); err == nil {
				add(string(b))
			}
			if b, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline")); err == nil {
				if i := bytes.IndexByte(b, 0); i >= 0 {
					b = b[:i]
				}
				add(string(b))
			}
		}
	case "windows":
		out, err := exec.Command("tasklist", "/fo", "csv", "/nh").Output()
		if err != nil {
			return nil, err
		}
		recs, err := csv.NewReader(bytes.NewReader(out)).ReadAll()
		if err != nil {
			return nil, err
		}
		for _, r := range recs {
			if len(r) > 0 {
				add(r[0])
			}
		}
	default:
		out, err := exec.Command("ps", "-axo", "comm").Output()
		if err != nil {
			return nil, err
		}
		for _, line := range strings.Split(string(out), "\n")[1:] {
			add(line)
		}
	}
	return names, nil
}

func isRunning(procs map[string]bool, e Emulator) bool {
	for _, p := range e.Processes() {
		if procs[strings.ToLower(p)] {
			return true
		}
	}
	return false
}
