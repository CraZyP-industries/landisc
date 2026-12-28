// Package hfs reads classic HFS, HFS+ and HFSX volumes in userspace, including
// Apple Partition Map and hybrid Mac/PC discs. It returns both the data fork
// and the resource fork of every file, plus Finder info (Type/Creator codes
// and Finder flags).
package hfs

import (
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"unicode/utf16"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/unicode/norm"
)

// Errors.
var (
	ErrNotHFS = errors.New("not an HFS or HFS+ volume")
)

// Node is a file or directory in an HFS volume.
type Node struct {
	Path  string // slash separated; '/' characters inside HFS names are stored as ':'
	IsDir bool
	ID    uint32

	DataSize int64
	RsrcSize int64
	Finder   [32]byte // FInfo/DInfo (16) + FXInfo/DXInfo (16)

	data fork
	rsrc fork
}

// HasResourceFork reports whether the node has resource fork bytes.
func (n *Node) HasResourceFork() bool { return n.RsrcSize > 0 }

// HasFinderInfo reports whether any Finder info byte is set.
func (n *Node) HasFinderInfo() bool {
	for _, b := range n.Finder {
		if b != 0 {
			return true
		}
	}
	return false
}

// TypeCreator returns the four-character type and creator codes.
func (n *Node) TypeCreator() (string, string) {
	return string(n.Finder[0:4]), string(n.Finder[4:8])
}

type extent struct {
	start uint32
	count uint32
}

type fork struct {
	size    int64
	id      uint32
	rsrc    bool
	extents []extent
}

// Volume is an opened HFS/HFS+ volume.
type Volume struct {
	r      io.ReaderAt
	base   int64 // byte offset of the volume start within r
	plus   bool
	sig    string
	label  string
	blkSz  int64
	alBlSt int64 // classic HFS: first allocation block, in 512-byte sectors from base

	catExtents []extent
	catSize    int64
	ovExtents  []extent
	ovSize     int64

	overflow map[ovKey][]ovRec
}

type ovKey struct {
	id   uint32
	rsrc bool
}

type ovRec struct {
	start   uint32
	extents []extent
}

func be16(b []byte) uint16 { return binary.BigEndian.Uint16(b) }
func be32(b []byte) uint32 { return binary.BigEndian.Uint32(b) }

func (v *Volume) readAt(off int64, n int) ([]byte, error) {
	b := make([]byte, n)
	got, err := v.r.ReadAt(b, v.base+off)
	if err != nil && !(err == io.EOF && got == n) {
		return nil, err
	}
	return b, nil
}

// signatureAt returns the 2-byte volume signature at base+1024.
func signatureAt(r io.ReaderAt, base int64) string {
	b := make([]byte, 2)
	if _, err := r.ReadAt(b, base+1024); err != nil {
		return ""
	}
	return string(b)
}

func isHFSSig(s string) bool { return s == "BD" || s == "H+" || s == "HX" }

// findVolume locates an HFS/HFS+ volume: at offset 0, or inside an Apple
// Partition Map partition.
func findVolume(r io.ReaderAt) (int64, string, error) {
	if s := signatureAt(r, 0); isHFSSig(s) {
		return 0, s, nil
	}
	ddr := make([]byte, 8)
	if _, err := r.ReadAt(ddr, 0); err == nil && string(ddr[0:2]) == "ER" {
		bs := int64(be16(ddr[2:4]))
		if bs < 512 || bs > 4096 {
			bs = 512
		}
		var fallback int64 = -1
		var fallbackSig string
		for i := int64(1); i < 64; i++ {
			e := make([]byte, 512)
			if _, err := r.ReadAt(e, i*bs); err != nil || string(e[0:2]) != "PM" {
				break
			}
			start := int64(be32(e[8:12])) * bs
			ptype := strings.TrimRight(string(e[48:80]), "\x00")
			s := signatureAt(r, start)
			if !isHFSSig(s) {
				continue
			}
			if ptype == "Apple_HFS" {
				return start, s, nil
			}
			if fallback < 0 {
				fallback, fallbackSig = start, s
			}
			if cnt := be32(e[4:8]); int64(cnt) <= i {
				break
			}
		}
		if fallback >= 0 {
			return fallback, fallbackSig, nil
		}
	}
	if start, sig, ok := findGPTVolume(r); ok {
		return start, sig, nil
	}
	return 0, "", ErrNotHFS
}

// findGPTVolume looks for an HFS/HFS+ partition in a GUID partition table.
// macOS hdiutil create -fs HFS+ writes a GPT disk image; the raw disk (not the
// compressed UDIF wrapper) starts with a protective MBR and "EFI PART" at LBA 1.
func findGPTVolume(r io.ReaderAt) (int64, string, bool) {
	hdr := make([]byte, 512)
	if _, err := r.ReadAt(hdr, 512); err != nil || string(hdr[0:8]) != "EFI PART" {
		return 0, "", false
	}
	partLBA := binary.LittleEndian.Uint64(hdr[72:80])
	num := binary.LittleEndian.Uint32(hdr[80:84])
	esz := binary.LittleEndian.Uint32(hdr[84:88])
	if partLBA == 0 || esz < 128 || esz > 4096 || num == 0 || num > 256 {
		return 0, "", false
	}
	for i := uint32(0); i < num; i++ {
		e := make([]byte, esz)
		if _, err := r.ReadAt(e, int64(partLBA)*512+int64(i)*int64(esz)); err != nil {
			break
		}
		empty := true
		for _, b := range e[:16] {
			if b != 0 {
				empty = false
				break
			}
		}
		if empty {
			continue
		}
		startLBA := binary.LittleEndian.Uint64(e[32:40])
		start := int64(startLBA) * 512
		s := signatureAt(r, start)
		if isHFSSig(s) {
			return start, s, true
		}
	}
	return 0, "", false
}

// Detect reports whether r holds an HFS or HFS+ volume.
func Detect(r io.ReaderAt) bool {
	_, _, err := findVolume(r)
	return err == nil
}

// Open opens the HFS or HFS+ volume in r. r is a stream of 2048-byte logical
// sectors (a cooked image or a cue.Reader).
func Open(r io.ReaderAt) (*Volume, error) {
	base, sig, err := findVolume(r)
	if err != nil {
		return nil, err
	}
	v := &Volume{r: r, base: base, sig: sig, plus: sig != "BD"}
	if v.plus {
		err = v.openPlus()
	} else {
		err = v.openClassic()
	}
	if err != nil {
		return nil, err
	}
	if v.plus {
		// The HFS+ volume name is the name of the root folder in the catalog.
		_, _ = v.Nodes()
	}
	return v, nil
}

// Label returns the volume name.
func (v *Volume) Label() string { return v.label }

// Format returns "hfs", "hfs+" or "hfsx".
func (v *Volume) Format() string {
	switch v.sig {
	case "H+":
		return "hfs+"
	case "HX":
		return "hfsx"
	}
	return "hfs"
}

func readExtents16(b []byte) []extent {
	var out []extent
	for i := 0; i+4 <= len(b) && i < 12; i += 4 {
		s, c := uint32(be16(b[i:])), uint32(be16(b[i+2:]))
		if c == 0 {
			break
		}
		out = append(out, extent{s, c})
	}
	return out
}

func readExtents32(b []byte) []extent {
	var out []extent
	for i := 0; i+8 <= len(b) && i < 64; i += 8 {
		s, c := be32(b[i:]), be32(b[i+4:])
		if c == 0 {
			break
		}
		out = append(out, extent{s, c})
	}
	return out
}

func macRoman(b []byte) string {
	s, err := charmap.Macintosh.NewDecoder().Bytes(b)
	if err != nil {
		return string(b)
	}
	return string(s)
}

// CleanName makes an HFS name safe as a single path element. '/' inside an
// HFS name is stored as ':' (the Netatalk convention).
func CleanName(name string) string {
	name = norm.NFC.String(name)
	name = strings.Map(func(r rune) rune {
		switch {
		case r == '/':
			return ':'
		case r == 0 || r == '\\' || r < 0x20:
			return '_'
		}
		return r
	}, name)
	if name == "" || name == "." || name == ".." {
		return "_" + name
	}
	return name
}

func utf16be(b []byte) string {
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		u = append(u, be16(b[i:]))
	}
	return string(utf16.Decode(u))
}
