package rawdisc

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func openCHDParent(path string, want [20]byte, unitBytes uint32, chain []string) (*chdReader, error) {
	dir := filepath.Dir(path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	self, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	chain = append(chain, self)
	if len(chain) > 32 {
		return nil, fmt.Errorf("rawdisc: chd parent chain is too deep")
	}
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".chd") {
			continue
		}
		candidate := filepath.Join(dir, e.Name())
		info, err := os.Stat(candidate)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		f, err := os.Open(candidate)
		if err != nil {
			continue
		}
		var h [124]byte
		n, _ := f.ReadAt(h[:], 0)
		f.Close()
		if n < 108 || string(h[:8]) != chdMagic {
			continue
		}
		var got [20]byte
		switch binary.BigEndian.Uint32(h[12:16]) {
		case 5:
			if n < 124 {
				continue
			}
			copy(got[:], h[84:104])
		case 4:
			copy(got[:], h[48:68])
		default:
			continue
		}
		if got != want {
			continue
		}
		abs, err := filepath.Abs(candidate)
		if err != nil {
			return nil, err
		}
		for _, prev := range chain {
			if prev == abs {
				return nil, fmt.Errorf("rawdisc: cyclic chd parent chain in %s", filepath.Base(path))
			}
			a, e1 := os.Stat(prev)
			if e1 == nil && os.SameFile(a, info) {
				return nil, fmt.Errorf("rawdisc: cyclic chd parent chain in %s", filepath.Base(path))
			}
		}
		p, err := openCHDReaderChain(candidate, chain)
		if err != nil {
			return nil, fmt.Errorf("rawdisc: opening parent %s: %w", e.Name(), err)
		}
		if p.unitBytes != unitBytes {
			p.Close()
			return nil, fmt.Errorf("rawdisc: chd parent %s has unit size %d, expected %d", e.Name(), p.unitBytes, unitBytes)
		}
		return p, nil
	}
	return nil, fmt.Errorf("rawdisc: chd parent with SHA-1 %s not found in %s", hex.EncodeToString(want[:]), dir)
}

func (cr *chdReader) readParent(unit uint64) ([]byte, error) {
	p := cr.parent
	if p == nil {
		return nil, fmt.Errorf("rawdisc: chd parent is missing")
	}
	parentSize := uint64(len(p.hunks)) * uint64(p.hunkBytes)
	size := uint64(cr.hunkBytes)
	if unit > parentSize/uint64(p.unitBytes) {
		return nil, io.EOF
	}
	off := unit * uint64(p.unitBytes)
	if off > parentSize || size > parentSize-off {
		return nil, fmt.Errorf("rawdisc: chd parent reference is out of range")
	}
	out := make([]byte, 0, int(size))
	for uint64(len(out)) < size {
		h, err := p.readHunk(int64(off / uint64(p.hunkBytes)))
		if err != nil {
			return nil, err
		}
		start := int(off % uint64(p.hunkBytes))
		if start >= len(h) {
			return nil, io.ErrUnexpectedEOF
		}
		n := len(h) - start
		if remain := int(size) - len(out); n > remain {
			n = remain
		}
		out = append(out, h[start:start+n]...)
		off += uint64(n)
	}
	return out, nil
}
