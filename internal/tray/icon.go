package tray

import (
	_ "embed"
	"encoding/binary"
)

// The tray icon, from internal/server/static/icon.svg, and the menu-bar
// version for macOS, which is black on transparent so the system can
// colour it for light and dark menu bars.
var (
	//go:embed icon.png
	iconPNG []byte
	//go:embed template.png
	templatePNG []byte
)

// ico wraps a PNG in an .ico file, which is what Windows wants. Since
// Vista an .ico entry can simply be a PNG.
func ico(png []byte, size int) []byte {
	out := make([]byte, 6+16, 6+16+len(png))
	binary.LittleEndian.PutUint16(out[2:], 1) // type: icon
	binary.LittleEndian.PutUint16(out[4:], 1) // one image
	e := out[6:]
	e[0], e[1] = byte(size), byte(size)      // width, height (0 means 256)
	binary.LittleEndian.PutUint16(e[4:], 1)  // colour planes
	binary.LittleEndian.PutUint16(e[6:], 32) // bits per pixel
	binary.LittleEndian.PutUint32(e[8:], uint32(len(png)))
	binary.LittleEndian.PutUint32(e[12:], 22) // offset of the image
	return append(out, png...)
}
