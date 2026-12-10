// Package retroarch defines how RetroArch save paths map onto crossaver
// game IDs, titles, and manifest paths. Both the server's WebDAV Cloud Sync
// endpoint and the PC agent's optional RetroArch layout use these rules so
// saves pushed from either one land on the same crossaver game line.
package retroarch

import (
	"crypto/sha256"
	"encoding/hex"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/bulgadev/crossaver/internal/manifest"
)

// Platform is the game_id prefix for RetroArch saves.
const Platform = "retroarch"

// SaveInfo describes one RetroArch battery save file mapped to crossaver.
type SaveInfo struct {
	// RelPath is the clean slash-separated path relative to RetroArch's
	// saves root, e.g. "Snes9x/Super Mario World (USA).srm" or
	// "Super Mario World (USA).srm".
	RelPath string
	// RelStem is RelPath without the save file's extension, so companion
	// files like Game.srm and Game.rtc share one game line.
	RelStem string
	// GameID is "retroarch:<32 uppercase hex>", derived deterministically
	// from the case-folded RelStem so Windows, macOS, Linux, Android and
	// iOS produce the same ID.
	GameID string
	// Title is a human-readable display title, e.g.
	// "Super Mario World (USA) · Snes9x" or "Super Mario World (USA)".
	Title string
	// ManifestPath is "account/" + RelPath.
	ManifestPath string
}

// ParseSavePath maps a relative path under RetroArch's saves directory
// (with '/' separators, without a leading "saves/") onto a crossaver game.
// It returns ok=false for invalid, hidden, temporary, state, or non-save files.
func ParseSavePath(relPath string) (SaveInfo, bool) {
	relPath = strings.ReplaceAll(relPath, `\`, "/")
	relPath = strings.TrimPrefix(relPath, "/")
	if relPath == "" || !utf8.ValidString(relPath) {
		return SaveInfo{}, false
	}
	for _, r := range relPath {
		if r < 0x20 || r == 0x7f {
			return SaveInfo{}, false
		}
	}
	parts := strings.Split(relPath, "/")
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return SaveInfo{}, false
		}
		if isIgnoredSegment(seg) {
			return SaveInfo{}, false
		}
	}
	base := parts[len(parts)-1]
	if isIgnoredFile(base) {
		return SaveInfo{}, false
	}
	manifestPath := manifest.AreaAccount + "/" + relPath
	if err := manifest.ValidatePath(manifestPath); err != nil {
		return SaveInfo{}, false
	}

	stem := stripExt(base)
	if stem == "" {
		return SaveInfo{}, false
	}
	dir := ""
	if len(parts) > 1 {
		dir = strings.Join(parts[:len(parts)-1], "/")
	}
	relStem := stem
	title := stem
	if dir != "" {
		relStem = dir + "/" + stem
		title = stem + " · " + strings.ReplaceAll(dir, "/", " / ")
	}
	return SaveInfo{
		RelPath:      relPath,
		RelStem:      relStem,
		GameID:       GameID(relStem),
		Title:        title,
		ManifestPath: manifestPath,
	}, true
}

// GameID returns the canonical crossaver game ID for a RetroArch relative
// save stem (e.g. "Snes9x/Super Mario World (USA)").
func GameID(relStem string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(relStem)))
	return Platform + ":" + strings.ToUpper(hex.EncodeToString(sum[:16]))
}

// stripExt removes the final extension from a filename, keeping dots that
// belong to the title (e.g. "Game (v1.1).srm" -> "Game (v1.1)").
func stripExt(base string) string {
	ext := path.Ext(base)
	if ext == "" || ext == base {
		return base
	}
	return strings.TrimSuffix(base, ext)
}

func isIgnoredSegment(seg string) bool {
	if strings.HasPrefix(seg, ".") {
		return true
	}
	if seg == "__MACOSX" || strings.Contains(seg, ".crossaver-") {
		return true
	}
	return false
}

func isIgnoredFile(base string) bool {
	low := strings.ToLower(base)
	switch low {
	case "thumbs.db", "desktop.ini", "manifest.local", "manifest.server":
		return true
	}
	if strings.Contains(low, ".crossaver-") {
		return true
	}
	// Temporary backups and save states (in case someone pointed states at
	// the saves directory).
	for _, suf := range []string{
		".tmp", ".bak", ".old", ".swp", ".part",
		".png", ".jpg", ".jpeg", ".bmp",
		".state", ".state.auto", ".state.png",
		".lpl", ".cfg", ".opt", ".rmp",
	} {
		if strings.HasSuffix(low, suf) {
			return true
		}
	}
	// Numbered save states: .state0 .. .state999 (and .state0.png handled above).
	if i := strings.LastIndex(low, ".state"); i >= 0 {
		rest := low[i+len(".state"):]
		if rest != "" && allDigits(rest) {
			return true
		}
	}
	return false
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
