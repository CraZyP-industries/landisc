// Package appledouble writes AppleDouble v2 sidecar files ("._name"), the
// format Netatalk (ea = ad, appledouble = v2) and Samba vfs_fruit
// (fruit:metadata = netatalk, fruit:resource = file) use to store resource
// forks and Finder info on file systems that have no native forks.
package appledouble

import (
	"encoding/binary"
	"os"
	"path/filepath"
)

const (
	magic   = 0x00051607
	version = 0x00020000

	entryResourceFork = 2
	entryFinderInfo   = 9

	headerLen = 26
	entryLen  = 12
)

// FinderInfoSize is the size of the Finder info stored in an AppleDouble file:
// 16 bytes of FInfo/DInfo followed by 16 bytes of FXInfo/DXInfo.
const FinderInfoSize = 32

// Encode builds an AppleDouble v2 file with Finder info and, when rsrc is not
// empty, the resource fork.
func Encode(finder [FinderInfoSize]byte, rsrc []byte) []byte {
	n := 1
	if len(rsrc) > 0 {
		n = 2
	}
	dataStart := headerLen + entryLen*n
	out := make([]byte, dataStart+FinderInfoSize+len(rsrc))
	binary.BigEndian.PutUint32(out[0:], magic)
	binary.BigEndian.PutUint32(out[4:], version)
	copy(out[8:24], "Mac OS X")
	binary.BigEndian.PutUint16(out[24:], uint16(n))
	e := headerLen
	binary.BigEndian.PutUint32(out[e:], entryFinderInfo)
	binary.BigEndian.PutUint32(out[e+4:], uint32(dataStart))
	binary.BigEndian.PutUint32(out[e+8:], FinderInfoSize)
	copy(out[dataStart:], finder[:])
	if n == 2 {
		e += entryLen
		binary.BigEndian.PutUint32(out[e:], entryResourceFork)
		binary.BigEndian.PutUint32(out[e+4:], uint32(dataStart+FinderInfoSize))
		binary.BigEndian.PutUint32(out[e+8:], uint32(len(rsrc)))
		copy(out[dataStart+FinderInfoSize:], rsrc)
	}
	return out
}

// SidecarName returns the sidecar file name for a file or directory name.
func SidecarName(name string) string { return "._" + name }

// WriteSidecar writes the sidecar for target (a file or directory path).
func WriteSidecar(target string, finder [FinderInfoSize]byte, rsrc []byte) error {
	p := filepath.Join(filepath.Dir(target), SidecarName(filepath.Base(target)))
	return os.WriteFile(p, Encode(finder, rsrc), 0o644)
}

// Parse reads back an AppleDouble v2 file. It is used by tests and checks.
func Parse(b []byte) (finder [FinderInfoSize]byte, rsrc []byte, err error) {
	if len(b) < headerLen || binary.BigEndian.Uint32(b[0:]) != magic || binary.BigEndian.Uint32(b[4:]) != version {
		return finder, nil, os.ErrInvalid
	}
	n := int(binary.BigEndian.Uint16(b[24:]))
	for i := 0; i < n; i++ {
		e := headerLen + i*entryLen
		if e+entryLen > len(b) {
			return finder, nil, os.ErrInvalid
		}
		id := binary.BigEndian.Uint32(b[e:])
		off := int(binary.BigEndian.Uint32(b[e+4:]))
		l := int(binary.BigEndian.Uint32(b[e+8:]))
		if off < 0 || l < 0 || off+l > len(b) {
			return finder, nil, os.ErrInvalid
		}
		switch id {
		case entryFinderInfo:
			copy(finder[:], b[off:off+min(l, FinderInfoSize)])
		case entryResourceFork:
			rsrc = b[off : off+l]
		}
	}
	return finder, rsrc, nil
}
