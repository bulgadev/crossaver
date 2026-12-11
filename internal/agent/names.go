package agent

// displayNames are emulators' names as their projects write them.
var displayNames = map[string]string{
	"eden": "Eden", "citron": "Citron", "sudachi": "Sudachi", "yuzu": "yuzu",
	"kenjinx": "Kenji-NX", "ryujinx": "Ryujinx", "cemu": "Cemu",
	"dolphin": "Dolphin", "ppsspp": "PPSSPP",
	"azahar": "Azahar", "citra": "Citra", "lime3ds": "Lime3DS",
	"pcsx2": "PCSX2", "nethersx2": "NetherSX2", "aethersx2": "AetherSX2",
	"mupen64plusfz": "Mupen64Plus FZ", "retroarch": "RetroArch",
}

// DisplayName returns an emulator type's name for people, such as
// "PPSSPP" for "ppsspp".
func DisplayName(typ string) string {
	if d, ok := displayNames[typ]; ok {
		return d
	}
	return typ
}
