// Package rawdisc reads raw 2352-byte (or 2448-byte with subchannel) CD
// images so the iSCSI target can present a disc the way a real drive does:
// full raw sectors for READ CD, subchannel data, the track layout for
// READ TOC, and the sectors whose stored error detection code (EDC) is bad.
//
// Supported containers:
//   - BIN/CUE with MODE1/2352, MODE2/2352 or AUDIO tracks (multi-FILE sheets too)
//   - a bare .bin/.img with 2352-byte sectors
//   - CloneCD .ccd with its .img (2352-byte sectors) and optional .sub
//   - Alcohol 120% .mds with its .mdf (2352-byte sectors, or 2448 with subchannel)
//
// Images with cooked 2048-byte sectors (plain ISO, MODE1/2048 cues) are not
// raw discs; Open returns ErrNotRaw for them.
package rawdisc

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/CraZyP-industries/landisc/internal/cue"
)

// ErrNotRaw means the image does not hold raw 2352-byte sectors.
var ErrNotRaw = errors.New("rawdisc: not a raw 2352-byte image")

const (
	rawSector = 2352
	subSize   = 96
)

// Track is one track of the disc.
type Track struct {
	Number  int
	Audio   bool
	Mode    int   // sector mode: 0 audio, 1 mode 1, 2 mode 2
	Control byte  // Q control nibble (0x0 audio, 0x4 data)
	Start   int64 // INDEX 01, disc LBA
	Index0  int64 // INDEX 00, disc LBA, -1 if none
	Session int
}

type segment struct {
	f     *os.File
	off   int64 // byte offset in f of the first sector
	n     int64 // sectors
	start int64 // disc LBA of the first sector
	size  int64 // stored bytes per sector (2352 or 2448)
	audio bool
}

// Disc is an opened raw disc image.
type Disc struct {
	Path     string
	Format   string
	segments []segment
	files    []*os.File
	sub      *os.File // CloneCD .sub, 96 bytes per sector
	subBase  int64    // disc LBA of the first .sub sector
	c2       *os.File // optional 294-byte C2 block per sector
	Tracks   []Track
	LeadOut  int64 // disc LBA of the lead-out
	base     int64 // disc LBA of cooked sector 0
	cooked   int64 // cooked sector count (matches the slot's disc.iso)
	bad      []bool
	badCount int
	badReady bool
	ids      identificationCache
	ccdTOC   [][11]byte
}

func sibling(path, ext string) string {
	base := strings.TrimSuffix(path, filepath.Ext(path))
	for _, e := range []string{ext, strings.ToUpper(ext)} {
		if _, err := os.Stat(base + e); err == nil {
			return base + e
		}
	}
	dir := filepath.Dir(path)
	want := strings.ToLower(filepath.Base(base) + ext)
	if ents, err := os.ReadDir(dir); err == nil {
		for _, e := range ents {
			if strings.ToLower(e.Name()) == want {
				return filepath.Join(dir, e.Name())
			}
		}
	}
	return ""
}

// Open opens path as a raw disc. cookedSectors is the number of 2048-byte
// sectors in the slot's cooked view; it is used to line up LBAs.
func Open(path string, cookedSectors int64) (*Disc, error) {
	d := &Disc{Path: path, cooked: cookedSectors}
	var err error
	switch strings.ToLower(filepath.Ext(path)) {
	case ".cue":
		err = d.openCue(path)
	case ".ccd":
		err = d.openCCD(path)
	case ".mds":
		err = d.openMDS(path)
	default:
		err = d.openBare(path)
	}
	if err != nil {
		d.Close()
		return nil, err
	}
	if len(d.segments) == 0 {
		d.Close()
		return nil, ErrNotRaw
	}
	d.finish()
	d.openC2()
	return d, nil
}

// Close closes the image files.
func (d *Disc) Close() error {
	for _, f := range d.files {
		f.Close()
	}
	d.files = nil
	if d.sub != nil {
		d.sub.Close()
		d.sub = nil
	}
	if d.c2 != nil {
		d.c2.Close()
		d.c2 = nil
	}
	return nil
}

func (d *Disc) addFile(p string) (*os.File, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, 0, err
	}
	d.files = append(d.files, f)
	st, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	return f, st.Size(), nil
}

func syncOK(s []byte) bool {
	if s[0] != 0 || s[11] != 0 {
		return false
	}
	for i := 1; i < 11; i++ {
		if s[i] != 0xff {
			return false
		}
	}
	return true
}

func (d *Disc) openBare(path string) error {
	f, size, err := d.addFile(path)
	if err != nil {
		return err
	}
	if size < 17*rawSector || size%rawSector != 0 {
		return ErrNotRaw
	}
	s := make([]byte, 16)
	if _, err := f.ReadAt(s, 16*rawSector); err != nil || !syncOK(s[:12]) {
		return ErrNotRaw
	}
	n := size / rawSector
	d.segments = append(d.segments, segment{f: f, n: n, size: rawSector})
	d.Format = "raw 2352"
	mode := 1
	if s[15] == 2 {
		mode = 2
	}
	d.Tracks = []Track{{Number: 1, Mode: mode, Control: 0x4, Start: 0, Index0: -1, Session: 1}}
	d.LeadOut = n
	if sub := sibling(path, ".sub"); sub != "" {
		d.openSub(sub, 0)
	}
	return nil
}

func (d *Disc) openSub(path string, base int64) {
	f, err := os.Open(path)
	if err == nil {
		d.sub = f
		d.subBase = base
	}
}

func (d *Disc) openC2() {
	p := sibling(d.Path, ".c2")
	if p == "" && strings.EqualFold(filepath.Ext(d.Path), ".ccd") {
		p = sibling(d.Path, ".img.c2")
	}
	if p == "" {
		return
	}
	if f, err := os.Open(p); err == nil {
		d.c2 = f
	}
}

// HasSubchannel reports whether stored subchannel data is available.
func (d *Disc) HasSubchannel() bool {
	if d.sub != nil {
		return true
	}
	for _, s := range d.segments {
		if s.size == rawSector+subSize {
			return true
		}
	}
	return false
}

// HasC2 reports whether a stored C2 error file is available.
func (d *Disc) HasC2() bool { return d.c2 != nil }

func (d *Disc) openCue(path string) error {
	sh, err := cue.Parse(path)
	if err != nil {
		return err
	}
	// Lay out every FILE in sheet order. Each track starts at its INDEX 01
	// (or INDEX 00) within its file, and runs to the next track in the file
	// or the end of the file.
	type placed struct {
		t     cue.Track
		start int64 // disc LBA
		n     int64
	}
	var tracks []placed
	var discPos int64
	fileBase := map[int]int64{}
	for fi, fp := range sh.Files {
		f, size, err := d.addFile(fp)
		if err != nil {
			return err
		}
		fileBase[fi] = discPos
		var ftracks []cue.Track
		for _, t := range sh.Tracks {
			if t.FileIndex == fi {
				ftracks = append(ftracks, t)
			}
		}
		if len(ftracks) == 0 {
			continue
		}
		ss := int64(ftracks[0].SectorSize())
		fileSectors := size / ss
		for _, t := range ftracks {
			st := t.Index1
			if st < 0 {
				st = t.Index0
			}
			if st < 0 {
				st = 0
			}
			tracks = append(tracks, placed{t: t, start: discPos + int64(st)})
		}
		// One segment per FILE so pregap sectors are stored too.
		if ss == rawSector {
			d.segments = append(d.segments, segment{f: f, n: fileSectors, start: discPos, size: ss})
		}
		discPos += fileSectors
	}
	if len(d.segments) == 0 {
		return ErrNotRaw
	}
	// The data track must be raw. An audio-only sheet has no data track;
	// cooked sector 0 is then disc sector 0.
	dt, ok := sh.DataTrack()
	if ok && dt.SectorSize() != rawSector {
		return ErrNotRaw
	}
	if !ok {
		for _, t := range sh.Tracks {
			if t.SectorSize() != rawSector {
				return ErrNotRaw
			}
		}
		dt = sh.Tracks[0]
		dt.Mode = "AUDIO"
	}
	if ok {
		dataStart := dt.Index1
		if dataStart < 0 {
			dataStart = dt.Index0
		}
		if dataStart < 0 {
			dataStart = 0
		}
		d.base = fileBase[dt.FileIndex] + int64(dataStart)
	}
	for _, p := range tracks {
		tr := Track{Number: p.t.Number, Audio: !p.t.IsData(), Start: p.start, Index0: -1, Session: 1, Control: 0x4, Mode: 1}
		if tr.Audio {
			tr.Control, tr.Mode = 0x0, 0
		} else if strings.HasPrefix(p.t.Mode, "MODE2") || strings.HasPrefix(p.t.Mode, "CDI") {
			tr.Mode = 2
		}
		if p.t.Index0 >= 0 {
			tr.Index0 = fileBase[p.t.FileIndex] + int64(p.t.Index0)
		}
		d.Tracks = append(d.Tracks, tr)
	}
	d.LeadOut = discPos
	d.Format = "bin/cue " + strings.ToLower(dt.Mode)
	if sub := sibling(path, ".sub"); sub != "" {
		d.openSub(sub, 0)
	}
	return nil
}

func (d *Disc) openCCD(path string) error {
	img := sibling(path, ".img")
	if img == "" {
		return fmt.Errorf("rawdisc: no .img for %s", filepath.Base(path))
	}
	f, size, err := d.addFile(img)
	if err != nil {
		return err
	}
	if size%rawSector != 0 && size%(rawSector+subSize) != 0 {
		return ErrNotRaw
	}
	secSize := int64(rawSector)
	n := size / rawSector
	cf, err := os.Open(path)
	if err != nil {
		return err
	}
	defer cf.Close()
	type ent struct {
		point, control, adr int
		pmin, psec, pframe  int
		plba                int64
		session             int
	}
	var entries []ent
	modes := map[int]int{}
	var cur *ent
	section := ""
	sc := bufio.NewScanner(cf)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") {
			section = strings.ToUpper(strings.Trim(line, "[]"))
			if strings.HasPrefix(section, "ENTRY") {
				entries = append(entries, ent{session: 1})
				cur = &entries[len(entries)-1]
			} else {
				cur = nil
			}
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		num := func() int64 {
			x, _ := strconv.ParseInt(v, 0, 64)
			return x
		}
		if cur != nil {
			switch k {
			case "Point":
				cur.point = int(num())
			case "Control":
				cur.control = int(num())
			case "ADR":
				cur.adr = int(num())
			case "PMin":
				cur.pmin = int(num())
			case "PSec":
				cur.psec = int(num())
			case "PFrame":
				cur.pframe = int(num())
			case "PLBA":
				cur.plba = num()
			case "Session":
				cur.session = int(num())
			}
			continue
		}
		if strings.HasPrefix(section, "TRACK") {
			tn, _ := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(section, "TRACK")))
			if k == "MODE" {
				modes[tn] = int(num())
			}
		}
	}
	d.segments = append(d.segments, segment{f: f, n: n, size: secSize})
	leadOut := n
	for _, e := range entries {
		if e.adr != 1 {
			continue
		}
		switch {
		case e.point >= 1 && e.point <= 99:
			m := modes[e.point]
			tr := Track{Number: e.point, Start: e.plba, Index0: -1, Session: e.session, Control: byte(e.control & 0x0f), Mode: m}
			tr.Audio = e.control&0x4 == 0
			d.Tracks = append(d.Tracks, tr)
		case e.point == 0xa2:
			leadOut = e.plba
		}
	}
	if len(d.Tracks) == 0 {
		d.Tracks = []Track{{Number: 1, Mode: 1, Control: 4, Start: 0, Index0: -1, Session: 1}}
	}
	d.LeadOut = leadOut
	// Cooked sector 0 is the first data track.
	for _, t := range d.Tracks {
		if !t.Audio {
			d.base = t.Start
			break
		}
	}
	d.Format = "ccd/img"
	d.ccdTOC = loadCCDTOC(path)
	if sub := sibling(path, ".sub"); sub != "" {
		d.openSub(sub, 0)
		d.Format = "ccd/img/sub"
	}
	return nil
}

func le16(b []byte) int    { return int(binary.LittleEndian.Uint16(b)) }
func le32(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }

func (d *Disc) openMDS(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if len(b) < 0x58 || string(b[:16]) != "MEDIA DESCRIPTOR" {
		return ErrNotRaw
	}
	sessions := le16(b[0x14:])
	sessOff := int(le32(b[0x50:]))
	mdf := sibling(path, ".mdf")
	type dt struct {
		mode, subch, ctl, point int
		secSize                 int
		plba                    int64
		off                     int64
		idxOff                  int
		fnOff                   int
		session                 int
	}
	var blocks []dt
	leadOut := int64(-1)
	for s := 0; s < sessions; s++ {
		so := sessOff + s*0x18
		if so+0x18 > len(b) {
			break
		}
		total := int(b[so+0x0a])
		dbo := int(le32(b[so+0x14:]))
		for i := 0; i < total; i++ {
			o := dbo + i*0x50
			if o+0x50 > len(b) {
				break
			}
			e := dt{mode: int(b[o]), subch: int(b[o+1]), ctl: int(b[o+2] & 0x0f), point: int(b[o+4]), session: s + 1}
			if e.point >= 0xa0 {
				if e.point == 0xa2 && s == sessions-1 {
					leadOut = int64(b[o+9])*60*75 + int64(b[o+10])*75 + int64(b[o+11]) - 150
				}
				continue
			}
			e.idxOff = int(le32(b[o+0x0c:]))
			e.secSize = le16(b[o+0x10:])
			e.plba = int64(int32(le32(b[o+0x24:])))
			e.off = int64(binary.LittleEndian.Uint64(b[o+0x28:]))
			e.fnOff = int(le32(b[o+0x34:]))
			blocks = append(blocks, e)
		}
	}
	if len(blocks) == 0 {
		return ErrNotRaw
	}
	// Filename: "*.mdf" means same base name.
	if fo := blocks[0].fnOff; fo > 0 && fo+5 <= len(b) {
		no := int(le32(b[fo:]))
		wide := b[fo+4] == 1
		if no > 0 && no < len(b) {
			var name string
			if wide {
				for i := no; i+1 < len(b) && (b[i] != 0 || b[i+1] != 0); i += 2 {
					name += string(rune(binary.LittleEndian.Uint16(b[i:])))
				}
			} else {
				end := no
				for end < len(b) && b[end] != 0 {
					end++
				}
				name = string(b[no:end])
			}
			if name != "" && name != "*.mdf" {
				cand := filepath.Join(filepath.Dir(path), filepath.Base(strings.ReplaceAll(name, "\\", "/")))
				if _, err := os.Stat(cand); err == nil {
					mdf = cand
				}
			}
		}
	}
	if mdf == "" {
		return fmt.Errorf("rawdisc: no .mdf for %s", filepath.Base(path))
	}
	f, fsize, err := d.addFile(mdf)
	if err != nil {
		return err
	}
	for i, e := range blocks {
		ss := int64(e.secSize)
		if ss != rawSector && ss != rawSector+subSize {
			if e.ctl&4 != 0 {
				return ErrNotRaw // cooked data track: no raw sectors stored
			}
			continue
		}
		var n int64
		if e.idxOff > 0 && e.idxOff+8 <= len(b) {
			n = int64(le32(b[e.idxOff:])) + int64(le32(b[e.idxOff+4:]))
		}
		if n <= 0 {
			end := fsize
			if i+1 < len(blocks) {
				end = blocks[i+1].off
			}
			n = (end - e.off) / ss
		}
		if e.off+n*ss > fsize {
			n = (fsize - e.off) / ss
		}
		audio := e.ctl&4 == 0
		d.segments = append(d.segments, segment{f: f, off: e.off, n: n, start: e.plba, size: ss, audio: audio})
		mode := 1
		switch e.mode & 0x0f {
		case 0x9:
			mode = 0
		case 0xb, 0xc, 0xd:
			mode = 2
		}
		d.Tracks = append(d.Tracks, Track{Number: e.point, Audio: audio, Mode: mode, Control: byte(e.ctl & 0x0f), Start: e.plba, Index0: -1, Session: e.session})
	}
	if len(d.segments) == 0 {
		return ErrNotRaw
	}
	last := d.segments[len(d.segments)-1]
	if leadOut < 0 {
		leadOut = last.start + last.n
	}
	d.LeadOut = leadOut
	for _, t := range d.Tracks {
		if !t.Audio {
			d.base = t.Start
			break
		}
	}
	d.Format = "mds/mdf"
	return nil
}

// finish lines up cooked sector 0 with the disc and sets the cooked length.
func (d *Disc) finish() {
	total := int64(0)
	for _, s := range d.segments {
		if e := s.start + s.n; e > total {
			total = e
		}
	}
	if d.LeadOut <= 0 {
		d.LeadOut = total
	}
	if d.cooked > 0 {
		// The cooked view starts at the data track. If its length runs past
		// the lead-out counted from disc LBA 0, the view starts at LBA 0.
		if d.base+d.cooked > d.LeadOut && d.cooked <= d.LeadOut {
			d.base = 0
		}
	} else {
		d.cooked = d.LeadOut - d.base
	}
}

// Base returns the disc LBA of cooked sector 0.
func (d *Disc) Base() int64 { return d.base }

// Sectors returns the number of cooked sectors.
func (d *Disc) Sectors() int64 { return d.cooked }

func (d *Disc) locate(dlba int64) (segment, int64, bool) {
	for _, s := range d.segments {
		if dlba >= s.start && dlba < s.start+s.n {
			return s, s.off + (dlba-s.start)*s.size, true
		}
	}
	return segment{}, 0, false
}

// RawSector reads the 2352-byte sector at cooked LBA lba. ok is false when
// the sector is not stored in the image.
func (d *Disc) RawSector(lba int64) (sec []byte, audio bool, ok bool) {
	s, off, found := d.locate(lba + d.base)
	if !found {
		return nil, false, false
	}
	buf := make([]byte, rawSector)
	n, _ := s.f.ReadAt(buf, off)
	if n < rawSector {
		return nil, false, false
	}
	return buf, s.audio || d.audioAt(lba+d.base), true
}

// audioAt reports whether disc LBA dlba lies in an audio track.
func (d *Disc) audioAt(dlba int64) bool {
	audio := false
	for _, t := range d.Tracks {
		st := t.Start
		if t.Index0 >= 0 && t.Index0 < st {
			st = t.Index0
		}
		if dlba >= st {
			audio = t.Audio
		}
	}
	return audio
}

// Subchannel returns the 96-byte deinterleaved PW subchannel for cooked LBA,
// or nil when the image has none.
func (d *Disc) Subchannel(lba int64) []byte {
	dlba := lba + d.base
	if d.sub != nil {
		buf := make([]byte, subSize)
		n, _ := d.sub.ReadAt(buf, (dlba-d.subBase)*subSize)
		if n == subSize {
			return buf
		}
		return nil
	}
	s, off, found := d.locate(dlba)
	if !found || s.size != rawSector+subSize {
		return nil
	}
	packed := make([]byte, subSize)
	if n, _ := s.f.ReadAt(packed, off+rawSector); n != subSize {
		return nil
	}
	return unpackSub(packed)
}

// unpackSub converts Alcohol's interleaved subchannel (each byte holds one
// bit of P..W, bit 7 = P) to the deinterleaved 96-byte layout (12 bytes per
// channel, P first).
func unpackSub(p []byte) []byte {
	out := make([]byte, subSize)
	for i := 0; i < subSize; i++ {
		for ch := 0; ch < 8; ch++ {
			bit := (p[i] >> (7 - ch)) & 1
			out[ch*12+i/8] |= bit << (7 - i%8)
		}
	}
	return out
}

// C2 returns the stored 294-byte C2 error block for cooked LBA, or nil.
func (d *Disc) C2(lba int64) []byte {
	if d.c2 == nil {
		return nil
	}
	buf := make([]byte, 294)
	if n, _ := d.c2.ReadAt(buf, (lba+d.base)*294); n != 294 {
		return nil
	}
	return buf
}
