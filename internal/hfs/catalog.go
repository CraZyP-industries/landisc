package hfs

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

type catEntry struct {
	parent uint32
	name   string
	node   Node
}

// Nodes reads the catalog and returns every file and directory, with paths
// relative to the volume root.
func (v *Volume) Nodes() ([]Node, error) {
	if v.catSize == 0 || len(v.catExtents) == 0 {
		return nil, errors.New("hfs: no catalog file")
	}
	data, err := v.readFork(fork{size: v.catSize, extents: v.catExtents})
	if err != nil {
		return nil, fmt.Errorf("hfs: catalog: %w", err)
	}
	leaves, err := btreeLeaves(data)
	if err != nil {
		return nil, err
	}
	var entries []catEntry
	names := map[uint32]catEntry{} // folder ID -> its entry
	for _, lf := range leaves {
		var e catEntry
		var ok bool
		if v.plus {
			e, ok = parsePlusRecord(lf.raw)
		} else {
			e, ok = parseClassicRecord(lf.raw)
		}
		if !ok {
			continue
		}
		entries = append(entries, e)
		if e.node.IsDir {
			names[e.node.ID] = e
		}
	}
	if v.plus && v.label == "" {
		if root, ok := names[2]; ok {
			v.label = root.name
		}
	}
	pathOf := func(id uint32) (string, bool) {
		var parts []string
		for depth := 0; id != 2 && id != 1; depth++ {
			if depth > 128 {
				return "", false
			}
			d, ok := names[id]
			if !ok {
				return "", false
			}
			parts = append(parts, CleanName(d.name))
			id = d.parent
		}
		if id != 2 {
			return "", false
		}
		out := ""
		for i := len(parts) - 1; i >= 0; i-- {
			if out != "" {
				out += "/"
			}
			out += parts[i]
		}
		return out, true
	}
	var out []Node
	for _, e := range entries {
		if e.node.ID == 2 && e.node.IsDir {
			continue // root directory itself
		}
		if privateHFSName(e.name) || privateParent(e.parent, names) {
			continue
		}
		parent, ok := pathOf(e.parent)
		if !ok {
			continue
		}
		n := e.node
		n.Path = CleanName(e.name)
		if parent != "" {
			n.Path = parent + "/" + n.Path
		}
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func parseClassicRecord(b []byte) (catEntry, bool) {
	if len(b) < 8 {
		return catEntry{}, false
	}
	kl := int(b[0])
	parent := be32(b[2:6])
	nl := int(b[6])
	if 7+nl > len(b) {
		return catEntry{}, false
	}
	name := macRoman(b[7 : 7+nl])
	d := 1 + kl
	if d%2 == 1 {
		d++
	}
	if d >= len(b) {
		return catEntry{}, false
	}
	r := b[d:]
	e := catEntry{parent: parent, name: name}
	switch int8(r[0]) {
	case 1: // directory
		if len(r) < 54 {
			return e, false
		}
		e.node.IsDir = true
		e.node.ID = be32(r[6:10])
		copy(e.node.Finder[:], r[22:54])
		return e, true
	case 2: // file
		if len(r) < 98 {
			return e, false
		}
		e.node.ID = be32(r[20:24])
		copy(e.node.Finder[0:16], r[4:20])
		copy(e.node.Finder[16:32], r[56:72])
		e.node.DataSize = int64(be32(r[26:30]))
		e.node.RsrcSize = int64(be32(r[36:40]))
		e.node.data = fork{size: e.node.DataSize, id: e.node.ID, extents: readExtents16(r[74:86])}
		e.node.rsrc = fork{size: e.node.RsrcSize, id: e.node.ID, rsrc: true, extents: readExtents16(r[86:98])}
		return e, true
	}
	return e, false
}

func parsePlusRecord(b []byte) (catEntry, bool) {
	if len(b) < 8 {
		return catEntry{}, false
	}
	kl := int(be16(b[0:2]))
	parent := be32(b[2:6])
	nl := int(be16(b[6:8]))
	if 8+2*nl > len(b) || 2+kl > len(b) {
		return catEntry{}, false
	}
	name := utf16be(b[8 : 8+2*nl])
	d := 2 + kl
	if d%2 == 1 {
		d++
	}
	if d+2 > len(b) {
		return catEntry{}, false
	}
	r := b[d:]
	e := catEntry{parent: parent, name: name}
	switch be16(r[0:2]) {
	case 1: // folder
		if len(r) < 88 {
			return e, false
		}
		e.node.IsDir = true
		e.node.ID = be32(r[8:12])
		copy(e.node.Finder[:], r[48:80])
		return e, true
	case 2: // file
		if len(r) < 248 {
			return e, false
		}
		e.node.ID = be32(r[8:12])
		copy(e.node.Finder[:], r[48:80])
		e.node.data = fork{size: int64(binary64(r[88:96])), id: e.node.ID, extents: readExtents32(r[104:168])}
		e.node.rsrc = fork{size: int64(binary64(r[168:176])), id: e.node.ID, rsrc: true, extents: readExtents32(r[184:248])}
		e.node.DataSize = e.node.data.size
		e.node.RsrcSize = e.node.rsrc.size
		return e, true
	}
	return e, false
}

// privateHFSName reports HFS+ metadata directories that macOS hides.
// Real hdiutil HFS+ volumes contain ".HFS+ Private Directory Data\r" and
// "HFS+ Private Data"; they are not user files.
func privateHFSName(name string) bool {
	n := strings.TrimRight(name, "\r")
	switch n {
	case ".HFS+ Private Directory Data", "HFS+ Private Data", "\x00\x00\x00\x00HFS+ Private Data":
		return true
	}
	return strings.Contains(n, "HFS+ Private Data") || strings.Contains(n, "HFS+ Private Directory Data")
}

func privateParent(id uint32, names map[uint32]catEntry) bool {
	for depth := 0; id != 2 && id != 1 && depth < 128; depth++ {
		d, ok := names[id]
		if !ok {
			return false
		}
		if privateHFSName(d.name) {
			return true
		}
		id = d.parent
	}
	return false
}
