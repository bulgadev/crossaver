package transfer

import (
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/bulgadev/crossaver/internal/manifest"
)

// Format is a way to lay out a download, named by Key in the URL.
type Format struct {
	Key  string // "jksv", "yuzu:<user id>", "cemu:<persistent id>"
	Name string // for people: "JKSV or Checkpoint", "Eden · Ana"
}

// Profile is a device profile the formats can be made for.
type Profile struct {
	LocalID string // as the agent reports it: "eden:EC57…", "cemu:80000001"
	Label   string
}

var yuzuFlavors = map[string]string{"eden": "Eden", "citron": "Citron", "sudachi": "Sudachi", "yuzu": "yuzu"}

// Formats lists the layouts a version of game can be downloaded in,
// besides crossaver's own. Emulator layouts need the user's id there,
// so they're offered for the player's profiles in that emulator; Cemu's
// first account, 80000001, stands in when there are none.
func Formats(game string, profiles []Profile) []Format {
	platform, _, _ := strings.Cut(game, ":")
	var out []Format
	seen := map[string]bool{}
	add := func(f Format) {
		if !seen[f.Key] {
			seen[f.Key] = true
			out = append(out, f)
		}
	}
	switch platform {
	case "switch":
		add(Format{"jksv", "JKSV or Checkpoint"})
		for _, p := range profiles {
			flavor, id, _ := strings.Cut(p.LocalID, ":")
			if name, ok := yuzuFlavors[flavor]; ok && isHex(id, 32) {
				add(Format{"yuzu:" + strings.ToUpper(id), label(name, p.Label)})
			}
		}
	case "wiiu":
		for _, p := range profiles {
			if id, ok := strings.CutPrefix(p.LocalID, "cemu:"); ok && isHex(id, 8) {
				add(Format{"cemu:" + strings.ToLower(id), label("Cemu", p.Label)})
			}
		}
		if len(out) == 0 {
			add(Format{"cemu:80000001", "Cemu"})
		}
	case "retroarch":
		add(Format{"retroarch", "RetroArch saves folder"})
	}
	return out
}

func label(emulator, profile string) string {
	if profile == "" {
		return emulator
	}
	return emulator + " · " + profile
}

// Export returns the paths a snapshot entry gets in a download in format
// (a Format's Key), or none to leave it out. "" is crossaver's own layout.
func Export(format, game string) (func(entryPath string) []string, error) {
	kind, arg, _ := strings.Cut(format, ":")
	platform, id, _ := strings.Cut(game, ":")
	switch {
	case format == "":
		return func(p string) []string { return []string{p} }, nil

	case kind == "jksv" && platform == "switch":
		// JKSV and Checkpoint back up one save at a time, with its files
		// at the top. The device save is a separate save to them.
		return func(p string) []string {
			if rest, ok := strings.CutPrefix(p, manifest.AreaAccount+"/"); ok {
				return []string{rest}
			}
			return nil
		}, nil

	case kind == "yuzu" && platform == "switch" && isHex(arg, 32) && isHex(id, 16):
		// Both of Eden's layouts, as an install reads the newer one if it
		// exists and the legacy one otherwise, and the panel can't know
		// which this install has. Unzipped into the emulator's folder
		// (the one holding nand/), every build finds the save.
		user, tid := strings.ToUpper(arg), strings.ToUpper(id)
		var tidNum uint64
		fmt.Sscanf(tid, "%x", &tidNum)
		newer := fmt.Sprintf("%016X", tidNum&^0xFF)
		account := []string{
			"nand/user/save/0000000000000000/" + user + "/" + tid + "/",
			"nand/user/save/account/" + strings.ToLower(swapUID(user)) + "/" + newer + "/0/",
		}
		device := []string{
			"nand/user/save/0000000000000000/" + strings.Repeat("0", 32) + "/" + tid + "/",
			"nand/user/save/device/" + newer + "/0/",
		}
		return func(p string) []string { return prefixed(p, account, device) }, nil

	case kind == "cemu" && platform == "wiiu" && isHex(arg, 8):
		high, low, ok := strings.Cut(id, "-")
		if !ok || !isHex(high, 8) || !isHex(low, 8) {
			break
		}
		dir := "mlc01/usr/save/" + strings.ToLower(high) + "/" + strings.ToLower(low) + "/user/"
		account, device := []string{dir + strings.ToLower(arg) + "/"}, []string{dir + "common/"}
		return func(p string) []string { return prefixed(p, account, device) }, nil

	case kind == "retroarch" && platform == "retroarch":
		// RetroArch keeps saves under saves/<relpath>; stripping account/ lets
		// the zip unzip directly into RetroArch's saves folder.
		return func(p string) []string {
			if rest, ok := strings.CutPrefix(p, manifest.AreaAccount+"/"); ok {
				return []string{rest}
			}
			return nil
		}, nil
	}
	return nil, fmt.Errorf("transfer: no format %q for %s", format, game)
}

func prefixed(p string, account, device []string) []string {
	area, rest, _ := strings.Cut(p, "/")
	dirs := account
	if area == manifest.AreaDevice {
		dirs = device
	}
	out := make([]string, len(dirs))
	for i, d := range dirs {
		out[i] = d + rest
	}
	return out
}

func isHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}
