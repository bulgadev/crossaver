// Package ps2mctest builds PS2 memory card images for tests, laid out like
// a freshly formatted 8 MB card: superblock in cluster 0, the indirect FAT
// at cluster 8, the FAT at cluster 9, and files from cluster 41. It matches
// a card made by mymcplus, including a save folder's "." entry holding a
// count of 0.
package ps2mctest

import (
	"encoding/binary"

	"golang.org/x/text/encoding/japanese"
)

// Save is one folder to put on the card. Title, if set, goes in its
// icon.sys, with the second line starting at Break bytes (0 for one line).
type Save struct {
	Dir   string
	Title string
	Break int
}

const (
	pageLen     = 512
	ppc         = 2
	clusterSize = pageLen * ppc
	clusters    = 8192
	allocOffset = 41
	entrySize   = 512
)

type builder struct {
	b    []byte
	raw  int
	fat  []uint32 // by allocatable cluster
	next uint32
}

// Card returns an image holding saves. With ecc, each page is followed by
// 16 spare bytes, as in PCSX2's 8,650,752-byte files.
func Card(saves []Save, ecc bool) []byte {
	raw := pageLen
	if ecc {
		raw += pageLen / 32
	}
	w := &builder{b: make([]byte, clusters*ppc*raw), raw: raw}
	le := binary.LittleEndian

	sb := make([]byte, clusterSize)
	copy(sb, "Sony PS2 Memory Card Format ")
	copy(sb[0x1c:], "1.2.0.0")
	le.PutUint16(sb[0x28:], pageLen)
	le.PutUint16(sb[0x2a:], ppc)
	le.PutUint16(sb[0x2c:], 16)
	le.PutUint16(sb[0x2e:], 0xFF00)
	le.PutUint32(sb[0x30:], clusters)
	le.PutUint32(sb[0x34:], allocOffset)
	le.PutUint32(sb[0x38:], 8135)
	le.PutUint32(sb[0x3c:], 0) // root folder
	le.PutUint32(sb[0x40:], 1023)
	le.PutUint32(sb[0x44:], 1022)
	le.PutUint32(sb[0x50:], 8) // ifc_list[0]
	sb[0x150] = 2
	sb[0x151] = 0x2B
	w.put(0, sb)

	// The root folder goes first, at allocatable cluster 0.
	rootEntries := 2 + len(saves)
	rootStart := w.alloc(rootEntries * entrySize)
	root := make([]byte, rootEntries*entrySize)
	entry(root, 0, 0x8427, uint32(rootEntries), rootStart, ".")
	entry(root, 1, 0xA426, 0, 0, "..")
	for i, s := range saves {
		files := 2
		var icon []byte
		if s.Title != "" {
			files++
			icon = iconSys(s.Title, s.Break)
		}
		dirStart := w.alloc(files * entrySize)
		dir := make([]byte, files*entrySize)
		entry(dir, 0, 0x8427, 0, dirStart, ".") // as on real cards: the count is in the root
		entry(dir, 1, 0x8427, 0, 0, "..")
		if icon != nil {
			iconStart := w.alloc(len(icon))
			w.write(iconStart, icon)
			entry(dir, 2, 0x8497, uint32(len(icon)), iconStart, "icon.sys")
		}
		w.write(dirStart, dir)
		entry(root, 2+i, 0x8427, uint32(files), dirStart, s.Dir)
	}
	w.write(rootStart, root)

	// FAT: the indirect cluster at 8 points to one FAT cluster at 9.
	ind := make([]byte, clusterSize)
	le.PutUint32(ind, 9)
	w.put(8, ind)
	fat := make([]byte, clusterSize)
	for i := 0; i < clusterSize/4; i++ {
		v := uint32(0x7FFFFFFF) // free
		if i < len(w.fat) {
			v = w.fat[i]
		}
		le.PutUint32(fat[i*4:], v)
	}
	w.put(9, fat)
	return w.b
}

// alloc reserves enough allocatable clusters for n bytes, chained in the
// FAT, and returns the first.
func (w *builder) alloc(n int) uint32 {
	count := (n + clusterSize - 1) / clusterSize
	if count == 0 {
		count = 1
	}
	start := w.next
	for i := 0; i < count; i++ {
		c := w.next
		w.next++
		if i == count-1 {
			w.fat = append(w.fat, 0xFFFFFFFF)
		} else {
			w.fat = append(w.fat, 0x80000000|(c+1))
		}
	}
	return start
}

// write puts data in consecutive allocatable clusters from start.
func (w *builder) write(start uint32, data []byte) {
	for i := 0; i*clusterSize < len(data); i++ {
		end := min((i+1)*clusterSize, len(data))
		w.put(allocOffset+start+uint32(i), data[i*clusterSize:end])
	}
}

// put writes one absolute cluster, page by page, leaving spare areas.
func (w *builder) put(n uint32, data []byte) {
	for p := 0; p < ppc; p++ {
		if p*pageLen >= len(data) {
			return
		}
		off := (int(n)*ppc + p) * w.raw
		copy(w.b[off:off+pageLen], data[p*pageLen:min((p+1)*pageLen, len(data))])
	}
}

func entry(b []byte, i int, mode, length, cluster uint32, name string) {
	e := b[i*entrySize:]
	binary.LittleEndian.PutUint32(e[0:], mode)
	binary.LittleEndian.PutUint32(e[4:], length)
	binary.LittleEndian.PutUint32(e[0x10:], cluster)
	copy(e[0x40:0x60], name)
}

func iconSys(title string, brk int) []byte {
	b := make([]byte, 964)
	copy(b, "PS2D")
	binary.LittleEndian.PutUint16(b[6:], uint16(brk))
	t, err := japanese.ShiftJIS.NewEncoder().Bytes([]byte(title))
	if err != nil {
		panic(err)
	}
	copy(b[0xC0:0xC0+68], t)
	return b
}
