package hfs

import (
	"errors"
	"fmt"
	"io"
	"sort"
)

func (v *Volume) openClassic() error {
	m, err := v.readAt(1024, 512)
	if err != nil {
		return err
	}
	v.blkSz = int64(be32(m[20:24]))
	if v.blkSz < 512 || v.blkSz%(512) != 0 || v.blkSz > 1<<24 {
		return fmt.Errorf("hfs: bad allocation block size %d", v.blkSz)
	}
	v.alBlSt = int64(be16(m[28:30]))
	nl := int(m[36])
	if nl > 27 {
		nl = 27
	}
	v.label = macRoman(m[37 : 37+nl])
	v.ovSize = int64(be32(m[130:134]))
	v.ovExtents = readExtents16(m[134:146])
	v.catSize = int64(be32(m[146:150]))
	v.catExtents = readExtents16(m[150:162])
	return nil
}

func (v *Volume) openPlus() error {
	h, err := v.readAt(1024, 512)
	if err != nil {
		return err
	}
	v.blkSz = int64(be32(h[40:44]))
	if v.blkSz < 512 || v.blkSz > 1<<24 {
		return fmt.Errorf("hfs+: bad block size %d", v.blkSz)
	}
	v.ovSize = int64(binary64(h[112:120]))
	v.ovExtents = readExtents32(h[128:192])
	v.catSize = int64(binary64(h[272:280]))
	v.catExtents = readExtents32(h[288:352])
	return nil
}

func binary64(b []byte) uint64 {
	return uint64(be32(b))<<32 | uint64(be32(b[4:]))
}

// allocOffset converts an allocation block number to a byte offset from base.
func (v *Volume) allocOffset(b uint32) int64 {
	if v.plus {
		return int64(b) * v.blkSz
	}
	return v.alBlSt*512 + int64(b)*v.blkSz
}

// readFork reads up to size bytes of a fork.
func (v *Volume) readFork(f fork) ([]byte, error) {
	if f.size < 0 || f.size > 8<<30 {
		return nil, errors.New("hfs: bad fork size")
	}
	ext := append([]extent(nil), f.extents...)
	if ov := v.overflowFor(f); len(ov) > 0 {
		ext = append(ext, ov...)
	}
	out := make([]byte, 0, f.size)
	for _, e := range ext {
		if int64(len(out)) >= f.size {
			break
		}
		n := int64(e.count) * v.blkSz
		if rem := f.size - int64(len(out)); n > rem {
			n = rem
		}
		if n <= 0 {
			continue
		}
		b, err := v.readAt(v.allocOffset(e.start), int(n))
		if err != nil {
			return nil, err
		}
		out = append(out, b...)
	}
	if int64(len(out)) < f.size {
		return nil, fmt.Errorf("hfs: fork %d truncated (%d of %d bytes mapped)", f.id, len(out), f.size)
	}
	return out, nil
}

// ReadData reads a node's data fork.
func (v *Volume) ReadData(n *Node) ([]byte, error) {
	if n.IsDir || n.data.size == 0 {
		return nil, nil
	}
	return v.readFork(n.data)
}

// ReadResource reads a node's resource fork.
func (v *Volume) ReadResource(n *Node) ([]byte, error) {
	if n.IsDir || n.rsrc.size == 0 {
		return nil, nil
	}
	return v.readFork(n.rsrc)
}

// WriteData streams a node's data fork to w.
func (v *Volume) WriteData(n *Node, w io.Writer) (int64, error) {
	b, err := v.ReadData(n)
	if err != nil {
		return 0, err
	}
	c, err := w.Write(b)
	return int64(c), err
}

// ---- extents overflow ----

func (v *Volume) overflowFor(f fork) []extent {
	if v.overflow == nil {
		v.overflow = map[ovKey][]ovRec{}
		v.loadOverflow()
	}
	recs := v.overflow[ovKey{f.id, f.rsrc}]
	if len(recs) == 0 {
		return nil
	}
	// Only needed when inline extents do not cover the fork.
	var covered int64
	for _, e := range f.extents {
		covered += int64(e.count) * v.blkSz
	}
	if covered >= f.size {
		return nil
	}
	sort.Slice(recs, func(i, j int) bool { return recs[i].start < recs[j].start })
	var out []extent
	for _, r := range recs {
		out = append(out, r.extents...)
	}
	return out
}

func (v *Volume) loadOverflow() {
	if v.ovSize == 0 || len(v.ovExtents) == 0 {
		return
	}
	data, err := v.readFork(fork{size: v.ovSize, extents: v.ovExtents})
	if err != nil {
		return
	}
	leaves, err := btreeLeaves(data)
	if err != nil {
		return
	}
	for _, rec := range leaves {
		b := rec.raw
		if v.plus {
			// key: keyLength(2) forkType(1) pad(1) fileID(4) startBlock(4)
			if len(b) < 12+64 {
				continue
			}
			k := ovKey{be32(b[4:8]), b[2] == 0xFF}
			v.overflow[k] = append(v.overflow[k], ovRec{be32(b[8:12]), readExtents32(b[12 : 12+64])})
		} else {
			// key: keyLength(1) forkType(1) fileID(4) startBlock(2); record follows padded to even
			if len(b) < 8 {
				continue
			}
			d := 1 + int(b[0])
			if d%2 == 1 {
				d++
			}
			if d+12 > len(b) {
				continue
			}
			k := ovKey{be32(b[2:6]), b[1] == 0xFF}
			v.overflow[k] = append(v.overflow[k], ovRec{uint32(be16(b[6:8])), readExtents16(b[d : d+12])})
		}
	}
}

// ---- B-tree ----

type btRecord struct {
	raw []byte // key length field, key, then record data
}

// btreeLeaves returns all leaf records in leaf order.
func btreeLeaves(data []byte) ([]btRecord, error) {
	if len(data) < 512+120 {
		return nil, errors.New("hfs: btree too small")
	}
	// header node: node descriptor (14) then header record
	h := data[14:]
	firstLeaf := be32(h[10:14])
	nodeSize := int(be16(h[18:20]))
	if nodeSize < 512 || nodeSize > 32768 || nodeSize&(nodeSize-1) != 0 {
		return nil, fmt.Errorf("hfs: bad btree node size %d", nodeSize)
	}
	var out []btRecord
	seen := map[uint32]bool{}
	for n := firstLeaf; n != 0 && !seen[n]; {
		seen[n] = true
		off := int64(n) * int64(nodeSize)
		if off+int64(nodeSize) > int64(len(data)) {
			break
		}
		node := data[off : off+int64(nodeSize)]
		if int8(node[8]) != -1 {
			break
		}
		num := int(be16(node[10:12]))
		for i := 0; i < num; i++ {
			ro := int(be16(node[nodeSize-2*(i+1):]))
			end := int(be16(node[nodeSize-2*(i+2):]))
			if ro < 14 || end > nodeSize-2*(num+1) || ro >= end {
				continue
			}
			out = append(out, btRecord{raw: node[ro:end]})
		}
		n = be32(node[0:4])
		if len(out) > 4_000_000 {
			return nil, errors.New("hfs: too many btree records")
		}
	}
	return out, nil
}
