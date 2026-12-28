package iso9660

// Test fixture builder: writes small ISO 9660 images, optionally with a
// Joliet supplementary descriptor or Rock Ridge NM entries.

import (
	"encoding/binary"
	"os"
	"path"
	"sort"
	"strings"
	"unicode/utf16"
)

// BuildFile is a file to place in a generated image.
type BuildFile struct {
	Path string // slash separated
	Data []byte
}

// BuildOptions selects extensions for the generated image.
type BuildOptions struct {
	Label     string
	Joliet    bool
	RockRidge bool
}

type bnode struct {
	name     string
	isDir    bool
	data     []byte
	children []*bnode
	extent   uint32
	size     uint32
}

func (n *bnode) child(name string, dir bool) *bnode {
	for _, c := range n.children {
		if c.name == name && c.isDir == dir {
			return c
		}
	}
	c := &bnode{name: name, isDir: dir}
	n.children = append(n.children, c)
	return c
}

func buildTree(files []BuildFile) *bnode {
	root := &bnode{isDir: true}
	for _, f := range files {
		parts := strings.Split(strings.Trim(f.Path, "/"), "/")
		cur := root
		for _, p := range parts[:len(parts)-1] {
			cur = cur.child(p, true)
		}
		c := cur.child(parts[len(parts)-1], false)
		c.data = f.Data
	}
	return root
}

func sectors(n int) int { return (n + sectorSize - 1) / sectorSize }

func bothEndian32(b []byte, v uint32) {
	binary.LittleEndian.PutUint32(b[:4], v)
	binary.BigEndian.PutUint32(b[4:8], v)
}

func bothEndian16(b []byte, v uint16) {
	binary.LittleEndian.PutUint16(b[:2], v)
	binary.BigEndian.PutUint16(b[2:4], v)
}

func ucs2(s string, n int) []byte {
	out := make([]byte, 0, n)
	for _, u := range utf16.Encode([]rune(s)) {
		out = append(out, byte(u>>8), byte(u))
	}
	for len(out) < n {
		out = append(out, 0, 0x20)
	}
	return out[:n]
}

func padRight(s string, n int) []byte {
	b := []byte(s)
	for len(b) < n {
		b = append(b, ' ')
	}
	return b[:n]
}

func isoID(n *bnode) []byte {
	if n.isDir {
		return []byte(strings.ToUpper(n.name))
	}
	return []byte(strings.ToUpper(n.name) + ";1")
}

func dirRecord(extent, size uint32, isDir bool, id []byte, sysUse []byte) []byte {
	l := 33 + len(id)
	if len(id)%2 == 0 {
		l++
	}
	l += len(sysUse)
	if l%2 == 1 {
		l++
	}
	b := make([]byte, l)
	b[0] = byte(l)
	bothEndian32(b[2:10], extent)
	bothEndian32(b[10:18], size)
	b[18], b[19], b[20] = 126, 12, 28 // date
	if isDir {
		b[25] = 0x02
	}
	bothEndian16(b[28:32], 1)
	b[32] = byte(len(id))
	copy(b[33:], id)
	suStart := 33 + len(id)
	if len(id)%2 == 0 {
		suStart++
	}
	copy(b[suStart:], sysUse)
	return b
}

func rrNM(name string) []byte {
	b := []byte{'N', 'M', byte(5 + len(name)), 1, 0}
	return append(b, name...)
}

var rrSP = []byte{'S', 'P', 7, 1, 0xBE, 0xEF, 0}

// dirSize computes the byte size of a directory's records.
func dirSize(n *bnode, joliet, rr bool) int {
	recLen := func(id []byte, su int) int {
		l := 33 + len(id)
		if len(id)%2 == 0 {
			l++
		}
		l += su
		if l%2 == 1 {
			l++
		}
		return l
	}
	dotSU := 0
	if rr {
		dotSU = len(rrSP)
	}
	total := recLen([]byte{0}, dotSU) + recLen([]byte{1}, 0)
	used := total % sectorSize
	for _, c := range n.children {
		var id []byte
		su := 0
		if joliet {
			nm := c.name
			if !c.isDir {
				nm += ";1"
			}
			id = ucs2(nm, len(utf16.Encode([]rune(nm)))*2)
		} else {
			id = isoID(c)
			if rr {
				su = 5 + len(c.name)
			}
		}
		l := recLen(id, su)
		if used+l > sectorSize {
			total += sectorSize - used
			used = 0
		}
		total += l
		used += l
	}
	return sectors(total) * sectorSize
}

func encodeDir(n *bnode, parent *bnode, joliet, rr bool) []byte {
	size := dirSize(n, joliet, rr)
	buf := make([]byte, size)
	dotSU := []byte(nil)
	if rr {
		dotSU = rrSP
	}
	off := 0
	put := func(rec []byte) {
		if off%sectorSize+len(rec) > sectorSize {
			off = (off/sectorSize + 1) * sectorSize
		}
		copy(buf[off:], rec)
		off += len(rec)
	}
	put(dirRecord(n.extent, n.size, true, []byte{0}, dotSU))
	p := parent
	if p == nil {
		p = n
	}
	put(dirRecord(p.extent, p.size, true, []byte{1}, nil))
	kids := append([]*bnode(nil), n.children...)
	sort.Slice(kids, func(i, j int) bool { return kids[i].name < kids[j].name })
	for _, c := range kids {
		if joliet {
			nm := c.name
			if !c.isDir {
				nm += ";1"
			}
			put(dirRecord(c.extent, c.size, c.isDir, ucs2(nm, len(utf16.Encode([]rune(nm)))*2), nil))
		} else {
			var su []byte
			if rr {
				su = rrNM(c.name)
			}
			put(dirRecord(c.extent, c.size, c.isDir, isoID(c), su))
		}
	}
	return buf
}

// BuildISO writes an ISO image containing files to out.
func BuildISO(out string, files []BuildFile, opt BuildOptions) error {
	root := buildTree(files)
	if opt.Label == "" {
		opt.Label = "LANDISC"
	}
	descCount := 2
	if opt.Joliet {
		descCount = 3
	}
	next := uint32(16 + descCount)

	var dirs []*bnode
	var walkDirs func(n *bnode)
	walkDirs = func(n *bnode) {
		dirs = append(dirs, n)
		for _, c := range n.children {
			if c.isDir {
				walkDirs(c)
			}
		}
	}
	walkDirs(root)
	for _, d := range dirs {
		d.size = uint32(dirSize(d, false, opt.RockRidge))
		d.extent = next
		next += uint32(sectors(int(d.size)))
	}
	var assignFiles func(n *bnode)
	assignFiles = func(n *bnode) {
		for _, c := range n.children {
			if c.isDir {
				assignFiles(c)
				continue
			}
			c.size = uint32(len(c.data))
			c.extent = next
			next += uint32(sectors(len(c.data)))
			if len(c.data) == 0 {
				next++
			}
		}
	}
	assignFiles(root)

	// Joliet directories get their own extents (their records are larger),
	// but share file extents with the primary tree.
	var jdirs []*bnode
	jmap := map[*bnode]*bnode{}
	if opt.Joliet {
		var clone func(n *bnode) *bnode
		clone = func(n *bnode) *bnode {
			c := &bnode{name: n.name, isDir: n.isDir, data: n.data, extent: n.extent, size: n.size}
			jmap[n] = c
			for _, k := range n.children {
				if k.isDir {
					c.children = append(c.children, clone(k))
				} else {
					kc := &bnode{name: k.name, isDir: false, data: k.data, extent: k.extent, size: k.size}
					c.children = append(c.children, kc)
				}
			}
			return c
		}
		jroot := clone(root)
		var walk func(n *bnode)
		walk = func(n *bnode) {
			jdirs = append(jdirs, n)
			for _, c := range n.children {
				if c.isDir {
					walk(c)
				}
			}
		}
		walk(jroot)
		for _, d := range jdirs {
			d.size = uint32(dirSize(d, true, false))
			d.extent = next
			next += uint32(sectors(int(d.size)))
		}
	}

	img := make([]byte, int(next)*sectorSize)
	total := next

	mkdesc := func(typ byte, joliet bool) []byte {
		b := make([]byte, sectorSize)
		b[0] = typ
		copy(b[1:6], "CD001")
		b[6] = 1
		if joliet {
			copy(b[8:40], ucs2("LANDISC", 32))
			copy(b[40:72], ucs2(opt.Label, 32))
			copy(b[88:91], "%/E")
		} else {
			copy(b[8:40], padRight("LANDISC", 32))
			copy(b[40:72], padRight(strings.ToUpper(opt.Label), 32))
		}
		bothEndian32(b[80:88], total)
		bothEndian16(b[120:124], 1)
		bothEndian16(b[124:128], 1)
		bothEndian16(b[128:132], sectorSize)
		rootRec := dirRecord(root.extent, root.size, true, []byte{0}, nil)
		copy(b[156:190], rootRec)
		b[881] = 1
		return b
	}
	copy(img[16*sectorSize:], mkdesc(1, false))
	idx := 17
	if opt.Joliet {
		svd := mkdesc(2, true)
		jr := jmap[root]
		copy(svd[156:190], dirRecord(jr.extent, jr.size, true, []byte{0}, nil))
		copy(img[idx*sectorSize:], svd)
		idx++
	}
	term := make([]byte, sectorSize)
	term[0] = 255
	copy(term[1:6], "CD001")
	term[6] = 1
	copy(img[idx*sectorSize:], term)

	parents := map[*bnode]*bnode{}
	var setParents func(n *bnode)
	setParents = func(n *bnode) {
		for _, c := range n.children {
			if c.isDir {
				parents[c] = n
				setParents(c)
			}
		}
	}
	setParents(root)
	for _, d := range dirs {
		copy(img[int(d.extent)*sectorSize:], encodeDir(d, parents[d], false, opt.RockRidge))
	}
	if opt.Joliet {
		jparents := map[*bnode]*bnode{}
		for _, d := range jdirs {
			for _, c := range d.children {
				if c.isDir {
					jparents[c] = d
				}
			}
		}
		for _, d := range jdirs {
			copy(img[int(d.extent)*sectorSize:], encodeDir(d, jparents[d], true, false))
		}
	}
	var writeFiles func(n *bnode)
	writeFiles = func(n *bnode) {
		for _, c := range n.children {
			if c.isDir {
				writeFiles(c)
				continue
			}
			copy(img[int(c.extent)*sectorSize:], c.data)
		}
	}
	writeFiles(root)
	_ = path.Base
	return os.WriteFile(out, img, 0o644)
}
