package hfstest

import (
	"encoding/binary"
	"unicode/utf16"
)

// Synthetic image builders used by tests in this and other packages.

type FixtureNode struct {
	Parent uint32
	Name   string
	ID     uint32
	Dir    bool
	Data   []byte
	Rsrc   []byte
	Finder [32]byte
}

func btree(nodeSize int, recs [][]byte) []byte {
	// header node + one or more leaf nodes
	var leaves [][]byte
	cur := make([]byte, nodeSize)
	cur[8] = 0xFF
	pos := 14
	var offs []int
	flush := func() {
		binary.BigEndian.PutUint16(cur[10:], uint16(len(offs)))
		for i, o := range offs {
			binary.BigEndian.PutUint16(cur[nodeSize-2*(i+1):], uint16(o))
		}
		binary.BigEndian.PutUint16(cur[nodeSize-2*(len(offs)+1):], uint16(pos))
		leaves = append(leaves, cur)
		cur = make([]byte, nodeSize)
		cur[8] = 0xFF
		pos = 14
		offs = nil
	}
	for _, r := range recs {
		if pos+len(r)+2*(len(offs)+2) > nodeSize {
			flush()
		}
		offs = append(offs, pos)
		copy(cur[pos:], r)
		pos += len(r)
		if pos%2 == 1 {
			pos++
		}
	}
	flush()
	for i := range leaves {
		if i+1 < len(leaves) {
			binary.BigEndian.PutUint32(leaves[i][0:], uint32(i+2))
		}
	}
	hdr := make([]byte, nodeSize)
	hdr[8] = 1
	h := hdr[14:]
	binary.BigEndian.PutUint32(h[10:], 1)
	binary.BigEndian.PutUint16(h[18:], uint16(nodeSize))
	out := append([]byte(nil), hdr...)
	for _, l := range leaves {
		out = append(out, l...)
	}
	return out
}

// keyRecord joins an HFS key and record, inserting the pad byte that puts the
// record on an even boundary.
func keyRecord(k, r []byte) []byte {
	out := append([]byte(nil), k...)
	if len(out)%2 == 1 {
		out = append(out, 0)
	}
	return append(out, r...)
}

func classicKey(Parent uint32, Name string) []byte {
	k := []byte{0, 0, 0, 0, 0, 0, byte(len(Name))}
	binary.BigEndian.PutUint32(k[2:], Parent)
	k = append(k, Name...)
	k[0] = byte(len(k) - 1)
	return k
}

// buildClassic makes a classic HFS volume (optionally embedded at offset 0).
func BuildClassicFixture(label string, nodes []FixtureNode) []byte {
	const blk = 512
	var recs [][]byte
	// root folder record, Parent 1
	root := make([]byte, 70)
	root[0] = 1
	binary.BigEndian.PutUint32(root[6:], 2)
	recs = append(recs, keyRecord(classicKey(1, label), root))

	// place file Data after catalog
	type placed struct {
		n    FixtureNode
		dBlk int
		dCnt int
		rBlk int
		rCnt int
	}
	var ps []placed
	next := 0
	// catalog occupies blocks 0.. ; compute later
	_ = next
	for _, n := range nodes {
		r := []byte{}
		if n.Dir {
			r = make([]byte, 70)
			r[0] = 1
			binary.BigEndian.PutUint32(r[6:], n.ID)
			copy(r[22:54], n.Finder[:])
		} else {
			r = make([]byte, 102)
			r[0] = 2
			copy(r[4:20], n.Finder[0:16])
			binary.BigEndian.PutUint32(r[20:], n.ID)
			binary.BigEndian.PutUint32(r[26:], uint32(len(n.Data)))
			binary.BigEndian.PutUint32(r[36:], uint32(len(n.Rsrc)))
			copy(r[56:72], n.Finder[16:32])
		}
		recs = append(recs, keyRecord(classicKey(n.Parent, n.Name), r))
		ps = append(ps, placed{n: n})
	}
	cat := btree(512, recs)
	catBlks := (len(cat) + blk - 1) / blk
	next = catBlks
	for i := range ps {
		if ps[i].n.Dir {
			continue
		}
		if l := len(ps[i].n.Data); l > 0 {
			ps[i].dBlk = next
			ps[i].dCnt = (l + blk - 1) / blk
			next += ps[i].dCnt
		}
		if l := len(ps[i].n.Rsrc); l > 0 {
			ps[i].rBlk = next
			ps[i].rCnt = (l + blk - 1) / blk
			next += ps[i].rCnt
		}
	}
	// patch extents into records: rebuild records with extents
	recs = recs[:1]
	for _, p := range ps {
		n := p.n
		var r []byte
		if n.Dir {
			r = make([]byte, 70)
			r[0] = 1
			binary.BigEndian.PutUint32(r[6:], n.ID)
			copy(r[22:54], n.Finder[:])
		} else {
			r = make([]byte, 102)
			r[0] = 2
			copy(r[4:20], n.Finder[0:16])
			binary.BigEndian.PutUint32(r[20:], n.ID)
			binary.BigEndian.PutUint32(r[26:], uint32(len(n.Data)))
			binary.BigEndian.PutUint32(r[36:], uint32(len(n.Rsrc)))
			copy(r[56:72], n.Finder[16:32])
			binary.BigEndian.PutUint16(r[74:], uint16(p.dBlk))
			binary.BigEndian.PutUint16(r[76:], uint16(p.dCnt))
			binary.BigEndian.PutUint16(r[86:], uint16(p.rBlk))
			binary.BigEndian.PutUint16(r[88:], uint16(p.rCnt))
		}
		recs = append(recs, keyRecord(classicKey(n.Parent, n.Name), r))
	}
	cat = btree(512, recs)

	const alBlSt = 4
	img := make([]byte, alBlSt*512+next*blk+1024)
	m := img[1024:]
	copy(m[0:], "BD")
	binary.BigEndian.PutUint32(m[20:], blk)
	binary.BigEndian.PutUint16(m[28:], alBlSt)
	m[36] = byte(len(label))
	copy(m[37:], label)
	binary.BigEndian.PutUint32(m[146:], uint32(len(cat)))
	binary.BigEndian.PutUint16(m[150:], 0)
	binary.BigEndian.PutUint16(m[152:], uint16(catBlks))
	area := img[alBlSt*512:]
	copy(area, cat)
	for _, p := range ps {
		if p.dCnt > 0 {
			copy(area[p.dBlk*blk:], p.n.Data)
		}
		if p.rCnt > 0 {
			copy(area[p.rBlk*blk:], p.n.Rsrc)
		}
	}
	return img
}

func plusKey(Parent uint32, Name string) []byte {
	u := utf16.Encode([]rune(Name))
	k := make([]byte, 8+2*len(u))
	binary.BigEndian.PutUint32(k[2:], Parent)
	binary.BigEndian.PutUint16(k[6:], uint16(len(u)))
	for i, c := range u {
		binary.BigEndian.PutUint16(k[8+2*i:], c)
	}
	binary.BigEndian.PutUint16(k[0:], uint16(len(k)-2))
	return k
}

func BuildPlusFixture(label string, nodes []FixtureNode, sig string) []byte {
	const blk = 4096
	type placed struct {
		n          FixtureNode
		dBlk, dCnt int
		rBlk, rCnt int
	}
	mk := func(ps []placed) [][]byte {
		root := make([]byte, 88)
		binary.BigEndian.PutUint16(root[0:], 1)
		binary.BigEndian.PutUint32(root[8:], 2)
		recs := [][]byte{keyRecord(plusKey(1, label), root)}
		for _, p := range ps {
			n := p.n
			var r []byte
			if n.Dir {
				r = make([]byte, 88)
				binary.BigEndian.PutUint16(r[0:], 1)
				binary.BigEndian.PutUint32(r[8:], n.ID)
				copy(r[48:80], n.Finder[:])
			} else {
				r = make([]byte, 248)
				binary.BigEndian.PutUint16(r[0:], 2)
				binary.BigEndian.PutUint32(r[8:], n.ID)
				copy(r[48:80], n.Finder[:])
				binary.BigEndian.PutUint64(r[88:], uint64(len(n.Data)))
				binary.BigEndian.PutUint32(r[104:], uint32(p.dBlk))
				binary.BigEndian.PutUint32(r[108:], uint32(p.dCnt))
				binary.BigEndian.PutUint64(r[168:], uint64(len(n.Rsrc)))
				binary.BigEndian.PutUint32(r[184:], uint32(p.rBlk))
				binary.BigEndian.PutUint32(r[188:], uint32(p.rCnt))
			}
			recs = append(recs, keyRecord(plusKey(n.Parent, n.Name), r))
		}
		return recs
	}
	var ps []placed
	for _, n := range nodes {
		ps = append(ps, placed{n: n})
	}
	cat := btree(4096, mk(ps))
	catBlks := (len(cat) + blk - 1) / blk
	next := catBlks + 1
	for i := range ps {
		if l := len(ps[i].n.Data); l > 0 && !ps[i].n.Dir {
			ps[i].dBlk, ps[i].dCnt = next, (l+blk-1)/blk
			next += ps[i].dCnt
		}
		if l := len(ps[i].n.Rsrc); l > 0 && !ps[i].n.Dir {
			ps[i].rBlk, ps[i].rCnt = next, (l+blk-1)/blk
			next += ps[i].rCnt
		}
	}
	cat = btree(4096, mk(ps))
	img := make([]byte, next*blk+4096)
	h := img[1024:]
	copy(h[0:], sig)
	binary.BigEndian.PutUint16(h[2:], 4)
	binary.BigEndian.PutUint32(h[40:], blk)
	binary.BigEndian.PutUint64(h[272:], uint64(len(cat)))
	binary.BigEndian.PutUint32(h[288:], 1)
	binary.BigEndian.PutUint32(h[292:], uint32(catBlks))
	copy(img[blk:], cat)
	for _, p := range ps {
		if p.dCnt > 0 {
			copy(img[p.dBlk*blk:], p.n.Data)
		}
		if p.rCnt > 0 {
			copy(img[p.rBlk*blk:], p.n.Rsrc)
		}
	}
	return img
}
