// Package ps2mc reads which saves are on a PS2 memory card image, the
// .ps2 files PCSX2, NetherSX2 and AetherSX2 use by default. It only reads,
// and only the root folder and each save's icon.sys.
//
// The layout is the PS2's own card filesystem (Ross Ridge's description at
// ps2savetools.com/ps2memcardformat.html, and PCSX2's MemoryCardFolder.h):
// a superblock in the first page, clusters of pages, a FAT reached through
// indirect FAT clusters, and 512-byte directory entries. Images may store
// 16 spare (ECC) bytes after each 512-byte page; the file size says which.
package ps2mc

import (
	"encoding/binary"
	"errors"
	"regexp"
	"strings"

	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/width"
)

const magic = "Sony PS2 Memory Card Format "

// Save is one folder on the card, usually one game's save.
type Save struct {
	Dir   string // folder name, such as BASLUS-21050SOTC
	Title string // the title the PS2 browser shows, from icon.sys; "" if none
}

// ErrNotCard means the bytes aren't a card image this package can read.
var ErrNotCard = errors.New("ps2mc: not a PS2 memory card image")

const (
	modeExists = 0x8000
	modeDir    = 0x0020
	modeFile   = 0x0010
	entrySize  = 512
	endOfChain = 0xFFFFFFFF
	inUse      = 0x80000000
)

// systemDir matches the console's own settings folders, which aren't a
// game's save.
var systemDir = regexp.MustCompile(`^B[AEI]DATA-SYSTEM$`)

type card struct {
	b           []byte
	pageLen     int
	ppc         int // pages per cluster
	rawPage     int // bytes per page in the file, spare area included
	clusters    uint32
	allocOffset uint32
	ifc         [32]uint32
}

// Read lists the saves on a card image, in the card's order, leaving out
// the console's own settings folders.
func Read(b []byte) ([]Save, error) {
	le := binary.LittleEndian
	if len(b) < 0x154 || string(b[:len(magic)]) != magic {
		return nil, ErrNotCard
	}
	c := &card{
		b:           b,
		pageLen:     int(le.Uint16(b[0x28:])),
		ppc:         int(le.Uint16(b[0x2a:])),
		clusters:    le.Uint32(b[0x30:]),
		allocOffset: le.Uint32(b[0x34:]),
	}
	if c.pageLen < 128 || c.pageLen > 4096 || c.ppc < 1 || c.ppc > 64 || c.clusters == 0 {
		return nil, ErrNotCard
	}
	pages := int64(c.clusters) * int64(c.ppc)
	switch int64(len(b)) {
	case pages * int64(c.pageLen):
		c.rawPage = c.pageLen
	case pages * int64(c.pageLen+c.pageLen/32):
		c.rawPage = c.pageLen + c.pageLen/32
	default:
		return nil, ErrNotCard
	}
	for i := range c.ifc {
		c.ifc[i] = le.Uint32(b[0x50+4*i:])
	}

	// The root's "." entry holds its entry count. A save folder's count is
	// in its entry in the root; its own "." says 0.
	rootStart := le.Uint32(b[0x3c:])
	first, err := c.chain(rootStart, entrySize)
	if err != nil {
		return nil, err
	}
	root, err := c.dir(rootStart, le.Uint32(first[4:]))
	if err != nil {
		return nil, err
	}
	var out []Save
	for _, e := range root {
		if e.mode&modeExists == 0 || e.mode&modeDir == 0 || e.name == "." || e.name == ".." || systemDir.MatchString(e.name) {
			continue
		}
		s := Save{Dir: e.name}
		if files, err := c.dir(e.cluster, e.length); err == nil {
			for _, f := range files {
				if f.mode&modeExists != 0 && f.mode&modeFile != 0 && f.name == "icon.sys" && f.length <= 4096 {
					if data, err := c.chain(f.cluster, int(f.length)); err == nil {
						s.Title = IconTitle(data)
					}
				}
			}
		}
		out = append(out, s)
	}
	return out, nil
}

type entry struct {
	mode    uint32
	length  uint32
	cluster uint32
	name    string
}

func (c *card) clusterSize() int { return c.pageLen * c.ppc }

// cluster returns an absolute cluster's data, without the spare areas.
func (c *card) cluster(n uint32) ([]byte, error) {
	if n >= c.clusters {
		return nil, ErrNotCard
	}
	out := make([]byte, 0, c.clusterSize())
	for p := 0; p < c.ppc; p++ {
		off := (int64(n)*int64(c.ppc) + int64(p)) * int64(c.rawPage)
		out = append(out, c.b[off:off+int64(c.pageLen)]...)
	}
	return out, nil
}

// next returns the FAT entry for an allocatable cluster.
func (c *card) next(n uint32) (uint32, error) {
	le := binary.LittleEndian
	per := uint32(c.clusterSize() / 4)
	ind := n / per
	if ind/per >= uint32(len(c.ifc)) {
		return 0, ErrNotCard
	}
	indirect, err := c.cluster(c.ifc[ind/per])
	if err != nil {
		return 0, err
	}
	fat, err := c.cluster(le.Uint32(indirect[(ind%per)*4:]))
	if err != nil {
		return 0, err
	}
	return le.Uint32(fat[(n%per)*4:]), nil
}

// chain reads n bytes of the file or folder starting at an allocatable
// cluster.
func (c *card) chain(start uint32, n int) ([]byte, error) {
	if n < 0 || n > len(c.b) {
		return nil, ErrNotCard
	}
	out := make([]byte, 0, n)
	cur := start
	for steps := uint32(0); len(out) < n; steps++ {
		if steps >= c.clusters {
			return nil, ErrNotCard // a loop in the FAT
		}
		data, err := c.cluster(c.allocOffset + cur)
		if err != nil {
			return nil, err
		}
		out = append(out, data...)
		if len(out) >= n {
			break
		}
		next, err := c.next(cur)
		if err != nil {
			return nil, err
		}
		if next == endOfChain || next&inUse == 0 {
			return nil, ErrNotCard
		}
		cur = next &^ inUse
	}
	return out[:n], nil
}

// dir reads a folder's count entries.
func (c *card) dir(start, count uint32) ([]entry, error) {
	if count < 1 || count > 4096 {
		return nil, ErrNotCard
	}
	raw, err := c.chain(start, int(count)*entrySize)
	if err != nil {
		return nil, err
	}
	out := make([]entry, count)
	for i := range out {
		e := raw[i*entrySize:]
		name := e[0x40:0x60]
		if j := strings.IndexByte(string(name), 0); j >= 0 {
			name = name[:j]
		}
		out[i] = entry{
			mode:    binary.LittleEndian.Uint32(e[0:]),
			length:  binary.LittleEndian.Uint32(e[4:]),
			cluster: binary.LittleEndian.Uint32(e[0x10:]),
			name:    string(name),
		}
	}
	return out, nil
}

// IconTitle reads the title from an icon.sys, the file in each save folder
// that the PS2 browser shows: 68 bytes of Shift-JIS at 0xC0, with the
// second line starting at the byte offset stored at 0x06. Full-width
// letters, common in these titles, become plain ones. It's "" if b isn't
// an icon.sys.
func IconTitle(b []byte) string {
	if len(b) < 0xC0+68 || string(b[:4]) != "PS2D" {
		return ""
	}
	t := b[0xC0 : 0xC0+68]
	if i := strings.IndexByte(string(t), 0); i >= 0 {
		t = t[:i]
	}
	lines := [][]byte{t}
	if brk := int(binary.LittleEndian.Uint16(b[6:])); brk > 0 && brk < len(t) {
		lines = [][]byte{t[:brk], t[brk:]}
	}
	var parts []string
	for _, l := range lines {
		s, err := japanese.ShiftJIS.NewDecoder().Bytes(l)
		if err != nil {
			return ""
		}
		parts = append(parts, width.Fold.String(string(s)))
	}
	return strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
}
