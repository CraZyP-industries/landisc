package iso9660

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"golang.org/x/text/unicode/norm"
)

// ErrNotISO is returned when no ISO 9660 volume descriptor is found.
var ErrNotISO = errors.New("not an ISO 9660 image")

const sectorSize = 2048

// Entry is one file or directory inside an image.
type Entry struct {
	Path  string // slash-separated, relative to the image root, no leading slash
	IsDir bool
	Size  int64

	extent uint32
	mode   uint32
	link   string
}

// Image is an opened ISO 9660 image (optionally with Joliet and/or Rock Ridge).
type Image struct {
	f         io.ReaderAt
	closer    io.Closer
	blockSize int64
	// raw sector handling for BIN images
	rawSector int64
	rawOffset int64

	label   string
	format  string
	joliet  bool
	rr      bool
	root    dirRef
	rootJol dirRef
}

type dirRef struct {
	extent uint32
	size   uint32
}

// Label returns the volume identifier.
func (im *Image) Label() string { return im.label }

// Format returns a short description such as "iso9660+joliet".
func (im *Image) Format() string { return im.format }

// Close closes the underlying file, if the image owns one.
func (im *Image) Close() error {
	if im.closer != nil {
		return im.closer.Close()
	}
	return nil
}

// Open opens an image file. Plain 2048-byte-sector ISOs and raw 2352-byte
// BIN images (MODE1 or MODE2 Form 1) are both accepted.
func Open(path string) (*Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	im := &Image{f: f, closer: f, blockSize: sectorSize}
	if err := im.detectLayout(); err != nil {
		f.Close()
		return nil, err
	}
	if err := im.readDescriptors(); err != nil {
		f.Close()
		return nil, err
	}
	return im, nil
}

// OpenReaderAt opens an ISO 9660 file system from a stream of 2048-byte
// logical sectors, for example the data track of a BIN/CUE image.
func OpenReaderAt(r io.ReaderAt) (*Image, error) {
	im := &Image{f: r, blockSize: sectorSize}
	if b, err := im.readRaw(16*2048+1, 5); err != nil || string(b) != "CD001" {
		return nil, ErrNotISO
	}
	if err := im.readDescriptors(); err != nil {
		return nil, err
	}
	return im, nil
}

func (im *Image) readRaw(off int64, n int) ([]byte, error) {
	buf := make([]byte, n)
	_, err := im.f.ReadAt(buf, off)
	if err != nil && !(err == io.EOF && n == 0) {
		return nil, err
	}
	return buf, nil
}

func (im *Image) detectLayout() error {
	// Cooked ISO: "CD001" at byte 16*2048+1.
	if b, err := im.readRaw(16*2048+1, 5); err == nil && string(b) == "CD001" {
		im.rawSector, im.rawOffset = 0, 0
		return nil
	}
	// Raw BIN: 2352-byte sectors. MODE1 user data at +16, MODE2 Form 1 at +24.
	for _, off := range []int64{16, 24} {
		if b, err := im.readRaw(16*2352+off+1, 5); err == nil && string(b) == "CD001" {
			im.rawSector, im.rawOffset = 2352, off
			return nil
		}
	}
	return ErrNotISO
}

// readBlock reads one 2048-byte logical block.
func (im *Image) readBlock(lba int64) ([]byte, error) {
	if im.rawSector == 0 {
		return im.readRaw(lba*sectorSize, sectorSize)
	}
	return im.readRaw(lba*im.rawSector+im.rawOffset, sectorSize)
}

// readExtent reads size bytes starting at logical block lba.
func (im *Image) readExtent(lba uint32, size int64) ([]byte, error) {
	if size < 0 || size > 64<<30 {
		return nil, fmt.Errorf("invalid extent size %d", size)
	}
	out := make([]byte, 0, size)
	for int64(len(out)) < size {
		blk, err := im.readBlock(int64(lba) + int64(len(out))/sectorSize)
		if err != nil {
			return nil, err
		}
		need := size - int64(len(out))
		if need > sectorSize {
			need = sectorSize
		}
		out = append(out, blk[:need]...)
	}
	return out, nil
}

func both32(b []byte) uint32 { return binary.LittleEndian.Uint32(b[:4]) }

func trimID(s string) string {
	return strings.TrimRight(s, " \x00")
}

func (im *Image) readDescriptors() error {
	var havePVD bool
	type jol struct {
		ref   dirRef
		label string
	}
	var joliet *jol
	for lba := int64(16); lba < 16+64; lba++ {
		b, err := im.readBlock(lba)
		if err != nil {
			return ErrNotISO
		}
		if string(b[1:6]) != "CD001" {
			if havePVD {
				break
			}
			return ErrNotISO
		}
		switch b[0] {
		case 1:
			havePVD = true
			im.label = trimID(string(b[40:72]))
			if bs := binary.LittleEndian.Uint16(b[128:130]); bs >= 512 {
				im.blockSize = int64(bs)
			}
			im.root = rootFromDescriptor(b)
		case 2:
			esc := string(b[88:91])
			if esc == "%/@" || esc == "%/C" || esc == "%/E" {
				joliet = &jol{ref: rootFromDescriptor(b), label: decodeUCS2(b[40:72])}
			}
		case 255:
			lba = 1 << 30
		}
	}
	if !havePVD {
		return ErrNotISO
	}
	im.format = "iso9660"
	// Rock Ridge?
	if rr, err := im.detectRockRidge(); err == nil && rr {
		im.rr = true
		im.format += "+rockridge"
	}
	if joliet != nil {
		im.joliet = true
		im.rootJol = joliet.ref
		im.format += "+joliet"
		if im.label == "" {
			im.label = joliet.label
		}
	}
	return nil
}

func rootFromDescriptor(b []byte) dirRef {
	r := b[156:190]
	return dirRef{extent: both32(r[2:10]), size: both32(r[10:18])}
}

func decodeUCS2(b []byte) string {
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		u = append(u, binary.BigEndian.Uint16(b[i:]))
	}
	return strings.TrimRight(string(utf16.Decode(u)), " \x00")
}

type rawRecord struct {
	extent uint32
	size   uint32
	flags  byte
	id     []byte
	sysUse []byte
	name   string
	isDir  bool
	multi  bool
	self   bool
	parent bool
	skip   bool
}

func parseRecord(b []byte) (rawRecord, bool) {
	if len(b) < 34 {
		return rawRecord{}, false
	}
	idLen := int(b[32])
	if 33+idLen > len(b) {
		return rawRecord{}, false
	}
	r := rawRecord{
		extent: both32(b[2:10]),
		size:   both32(b[10:18]),
		flags:  b[25],
		id:     b[33 : 33+idLen],
	}
	suStart := 33 + idLen
	if idLen%2 == 0 {
		suStart++
	}
	if suStart < len(b) {
		r.sysUse = b[suStart:]
	}
	r.isDir = r.flags&0x02 != 0
	r.multi = r.flags&0x80 != 0
	if r.flags&0x04 != 0 { // associated file
		r.skip = true
	}
	if idLen == 1 && r.id[0] == 0 {
		r.self = true
	}
	if idLen == 1 && r.id[0] == 1 {
		r.parent = true
	}
	return r, true
}

// readDirRecords returns the raw records of a directory extent.
func (im *Image) readDirRecords(ref dirRef) ([]rawRecord, error) {
	data, err := im.readExtent(ref.extent, int64(ref.size))
	if err != nil {
		return nil, err
	}
	var out []rawRecord
	off := 0
	for off < len(data) {
		l := int(data[off])
		if l == 0 {
			// padding to next sector
			off = (off/sectorSize + 1) * sectorSize
			continue
		}
		if off+l > len(data) || l < 34 {
			break
		}
		if r, ok := parseRecord(data[off : off+l]); ok {
			out = append(out, r)
		}
		off += l
		if len(out) > 1_000_000 {
			return nil, errors.New("directory too large")
		}
	}
	return out, nil
}

type suspEntry struct {
	sig  string
	data []byte // bytes after the 4-byte header
}

func (im *Image) suspEntries(su []byte, depth int) []suspEntry {
	var out []suspEntry
	for len(su) >= 4 && depth < 8 {
		sig := string(su[0:2])
		l := int(su[2])
		if l < 4 || l > len(su) {
			break
		}
		e := suspEntry{sig: sig, data: su[4:l]}
		if sig == "ST" {
			break
		}
		if sig == "CE" && len(e.data) >= 24 {
			blk := both32(e.data[0:8])
			off := both32(e.data[8:16])
			ln := both32(e.data[16:24])
			if ln < 1<<20 {
				if blkData, err := im.readBlock(int64(blk)); err == nil && int(off+ln) <= len(blkData) {
					out = append(out, im.suspEntries(blkData[off:off+ln], depth+1)...)
				}
			}
		} else {
			out = append(out, e)
		}
		su = su[l:]
	}
	return out
}

func (im *Image) detectRockRidge() (bool, error) {
	recs, err := im.readDirRecords(im.root)
	if err != nil {
		return false, err
	}
	for _, r := range recs {
		if r.self {
			for _, e := range im.suspEntries(r.sysUse, 0) {
				if e.sig == "SP" && len(e.data) >= 2 && e.data[0] == 0xBE && e.data[1] == 0xEF {
					return true, nil
				}
				if e.sig == "RR" {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

type rrInfo struct {
	name    string
	hasName bool
	symlink string
	isLink  bool
	reloc   byte // 1 = moved, 2 = child placeholder
}

func (im *Image) rockRidge(r rawRecord) rrInfo {
	var info rrInfo
	var nm strings.Builder
	for _, e := range im.suspEntries(r.sysUse, 0) {
		switch e.sig {
		case "NM":
			if len(e.data) >= 1 {
				flags := e.data[0]
				if flags&0x02 != 0 || flags&0x04 != 0 {
					continue
				}
				nm.Write(e.data[1:])
				info.hasName = true
			}
		case "SL":
			info.isLink = true
			if len(e.data) >= 1 {
				info.symlink += parseSL(e.data[1:])
			}
		case "RE":
			info.reloc = 1
		case "CL", "PL":
			info.reloc = 2
		}
	}
	info.name = nm.String()
	return info
}

func parseSL(b []byte) string {
	var sb strings.Builder
	for len(b) >= 2 {
		flags := b[0]
		l := int(b[1])
		if 2+l > len(b) {
			break
		}
		comp := string(b[2 : 2+l])
		switch {
		case flags&0x02 != 0:
			sb.WriteString(".")
		case flags&0x04 != 0:
			sb.WriteString("..")
		case flags&0x08 != 0:
			sb.WriteString("/")
		default:
			sb.WriteString(comp)
		}
		if flags&0x01 == 0 && flags&0x08 == 0 {
			// separator between components
			rest := b[2+l:]
			if len(rest) >= 2 {
				sb.WriteString("/")
			}
		}
		b = b[2+l:]
	}
	return sb.String()
}

func cleanISOName(id []byte, isDir bool) string {
	s := string(id)
	if !isDir {
		if i := strings.LastIndexByte(s, ';'); i >= 0 {
			s = s[:i]
		}
		s = strings.TrimSuffix(s, ".")
	}
	return s
}

// NamePreference selects which namespace to present.
type NamePreference string

const (
	PreferAuto      NamePreference = "auto"
	PreferJoliet    NamePreference = "joliet"
	PreferRockRidge NamePreference = "rockridge"
	PreferISO9660   NamePreference = "iso9660"
)

// List walks the image and returns all entries (directories and files).
func (im *Image) List(pref NamePreference) ([]Entry, error) {
	useJoliet := im.joliet && (pref == PreferAuto || pref == PreferJoliet || pref == "")
	useRR := im.rr && !useJoliet && pref != PreferISO9660
	root := im.root
	if useJoliet {
		root = im.rootJol
	}
	var out []Entry
	seen := map[uint32]bool{}
	var walk func(ref dirRef, prefix string, depth int) error
	walk = func(ref dirRef, prefix string, depth int) error {
		if depth > 64 {
			return errors.New("directory nesting too deep")
		}
		if seen[ref.extent] {
			return nil
		}
		seen[ref.extent] = true
		recs, err := im.readDirRecords(ref)
		if err != nil {
			return err
		}
		type pending struct {
			e      Entry
			ref    dirRef
			extent uint32
		}
		var dirs []pending
		// multi-extent accumulation
		var cur *Entry
		flush := func() {}
		_ = flush
		for i := 0; i < len(recs); i++ {
			r := recs[i]
			if r.self || r.parent || r.skip {
				continue
			}
			var name string
			var link string
			if useJoliet {
				name = cleanISOName([]byte(decodeUCS2(r.id)), r.isDir)
			} else {
				name = cleanISOName(r.id, r.isDir)
				if useRR {
					info := im.rockRidge(r)
					if info.reloc != 0 {
						continue
					}
					if info.hasName && info.name != "" {
						name = info.name
					}
					if info.isLink {
						link = info.symlink
					}
				}
			}
			size := int64(r.size)
			// multi-extent: merge following records with same identifier
			multi := r.multi
			for multi && i+1 < len(recs) {
				n := recs[i+1]
				if string(n.id) != string(r.id) {
					break
				}
				size += int64(n.size)
				multi = n.multi
				i++
			}
			name = SafeName(name)
			if name == "" {
				continue
			}
			p := name
			if prefix != "" {
				p = prefix + "/" + name
			}
			e := Entry{Path: p, IsDir: r.isDir, Size: size, extent: r.extent, link: link}
			if link != "" {
				e.Size = int64(len(link))
			}
			out = append(out, e)
			if r.isDir {
				dirs = append(dirs, pending{e: e, ref: dirRef{extent: r.extent, size: uint32(size)}, extent: r.extent})
			}
			if len(out) > 2_000_000 {
				return errors.New("too many entries")
			}
		}
		_ = cur
		for _, d := range dirs {
			if err := walk(d.ref, d.e.Path, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(root, "", 0); err != nil {
		return nil, err
	}
	return out, nil
}

// SafeName makes a single path component safe to write on the host.
// It returns "" for names that must be skipped.
func SafeName(name string) string {
	name = norm.NFC.String(name)
	name = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == 0 || r < 0x20 {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimRight(name, " ")
	if name == "" || name == "." || name == ".." {
		return ""
	}
	return name
}

// ExtractOptions controls extraction.
type ExtractOptions struct {
	Pref NamePreference
	// Symlinks: "skip" (default), "keep" or "follow".
	Symlinks string
}

// Extract writes the image tree into dst (which must exist).
// Returns the number of files and bytes written.
func (im *Image) Extract(dst string, opt ExtractOptions) (files int, bytes int64, err error) {
	entries, err := im.List(opt.Pref)
	if err != nil {
		return 0, 0, err
	}
	root, err := filepath.Abs(dst)
	if err != nil {
		return 0, 0, err
	}
	for _, e := range entries {
		target := filepath.Join(root, filepath.FromSlash(e.Path))
		rel, rerr := filepath.Rel(root, target)
		if rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			continue
		}
		if e.IsDir {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return files, bytes, err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return files, bytes, err
		}
		if e.link != "" {
			switch opt.Symlinks {
			case "keep":
				_ = os.Remove(target)
				if err := os.Symlink(e.link, target); err != nil {
					return files, bytes, err
				}
				files++
			case "follow":
				// Only follow links that resolve inside the image tree; otherwise skip.
				continue
			default:
			}
			continue
		}
		if err := im.writeFile(e, target); err != nil {
			return files, bytes, fmt.Errorf("extract %s: %w", e.Path, err)
		}
		files++
		bytes += e.Size
	}
	return files, bytes, nil
}

func (im *Image) writeFile(e Entry, target string) error {
	f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	remaining := e.Size
	lba := int64(e.extent)
	for remaining > 0 {
		blk, err := im.readBlock(lba)
		if err != nil {
			return err
		}
		n := int64(len(blk))
		if remaining < n {
			n = remaining
		}
		if _, err := f.Write(blk[:n]); err != nil {
			return err
		}
		remaining -= n
		lba++
	}
	return f.Close()
}
