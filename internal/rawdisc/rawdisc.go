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
//   - BlindWrite 5/6 .b6t/.b5t with its .b6i/.b5i (2352-byte sectors, or 2368/2448 with subchannel)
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

// Subchannel layout stored inline after each sector in a segment.
const (
	subNone     = iota
	subPacked96 // 96 interleaved PW bytes (Alcohol MDS/MDF)
	subLinear96 // 96 deinterleaved PW bytes (BlindWrite B6T/B6I)
	subQ16      // 16-byte Q subchannel: 12 Q bytes + 4 trailing bytes (BlindWrite B6T/B6I)
)

type segment struct {
	f       *os.File
	off     int64 // byte offset in f of the first sector
	n       int64 // sectors
	start   int64 // disc LBA of the first sector
	size    int64 // stored bytes per sector (2352, 2368, 2448, etc.)
	audio   bool
	store   byte // how the sector is stored in the file (storeRaw...)
	subKind byte // inline subchannel layout (subNone...)
}

// Disc is an opened raw disc image.
type Disc struct {
	Path      string
	Format    string
	segments  []segment
	files     []*os.File
	sub       *os.File // CloneCD .sub, 96 bytes per sector
	subBase   int64    // disc LBA of the first .sub sector
	c2        *os.File // optional 294-byte C2 block per sector
	Tracks    []Track
	LeadOut   int64 // disc LBA of the lead-out
	base      int64 // disc LBA of cooked sector 0
	cooked    int64 // cooked sector count (matches the slot's disc.iso)
	bad       []bool
	badCount  int
	badReady  bool
	ids       identificationCache
	ccdTOC    [][11]byte
	b6tMCN    string
	dpm       *DPM
	cdText    []byte
	dvdBCA    []byte
	dvdStruct []byte
	ecm       *ecmReader
	chd       *chdReader
}

// DPM holds Data Position Measurement timing data recorded in an Alcohol MDS
// (or similar) descriptor. Each entry is the measured angular/time delta for a
// block of Resolution sectors starting at Start.
type DPM struct {
	Start      uint32
	Resolution uint32
	Entries    []uint32
}

// HasDPM reports whether the disc image recorded a DPM timing table.
func (d *Disc) HasDPM() bool { return d != nil && d.dpm != nil && len(d.dpm.Entries) > 0 }

// DPM returns the recorded DPM table, or nil when none was stored.
func (d *Disc) DPM() *DPM {
	if d == nil {
		return nil
	}
	return d.dpm
}

// DPMValue returns the recorded DPM value for disc LBA, if covered and valid.
func (d *Disc) DPMValue(lba int64) (uint32, bool) {
	if !d.HasDPM() || d.dpm.Resolution == 0 || lba < int64(d.dpm.Start) {
		return 0, false
	}
	idx := (uint64(lba) - uint64(d.dpm.Start)) / uint64(d.dpm.Resolution)
	if idx >= uint64(len(d.dpm.Entries)) {
		return 0, false
	}
	v := d.dpm.Entries[idx]
	if v == 0xffffffff {
		return 0, false
	}
	return v, true
}

// CDText returns raw CD-TEXT bytes recorded by the image, or nil if none.
func (d *Disc) CDText() []byte {
	if d == nil || len(d.cdText) == 0 {
		return nil
	}
	return append([]byte(nil), d.cdText...)
}

// DVDBCA returns raw DVD Burst Cutting Area bytes recorded by the image, or nil if none.
func (d *Disc) DVDBCA() []byte {
	if d == nil || len(d.dvdBCA) == 0 {
		return nil
	}
	return append([]byte(nil), d.dvdBCA...)
}

// DVDStruct returns raw DVD Physical Format structure bytes recorded by the image, or nil if none.
func (d *Disc) DVDStruct() []byte {
	if d == nil || len(d.dvdStruct) == 0 {
		return nil
	}
	return append([]byte(nil), d.dvdStruct...)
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
	case ".b6t", ".b5t":
		err = d.openB6T(path)
	case ".nrg":
		err = d.openNRG(path)
	case ".cdi":
		err = d.openCDI(path)
	case ".mdx":
		err = d.openMDX(path)
	case ".toc":
		err = d.openTOC(path)
	case ".ecm":
		err = d.openECM(path)
	case ".chd":
		err = d.openCHD(path)
	default:
		err = d.openBare(path)
	}
	if err != nil {
		d.Close()
		return nil, err
	}
	if len(d.segments) == 0 && d.ecm == nil && d.chd == nil {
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
	if d.ecm != nil {
		d.ecm.Close()
		d.ecm = nil
	}
	if d.chd != nil {
		d.chd.Close()
		d.chd = nil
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
	if d.chd != nil && !d.chd.isDVD && d.chd.unitBytes == chdCDFrame {
		return true
	}
	for _, s := range d.segments {
		if s.hasSub() {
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

// openMDS is implemented in mds.go.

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
	if d.ecm != nil {
		dlba := lba + d.base
		if dlba < 0 || dlba >= d.LeadOut {
			return nil, false, false
		}
		buf := make([]byte, rawSector)
		n, _ := d.ecm.ReadAt(buf, dlba*rawSector)
		if n < rawSector {
			return nil, false, false
		}
		return buf, d.audioAt(dlba), true
	}
	if d.chd != nil {
		dlba := lba + d.base
		tm, frameIdx, found := d.chd.locateFrame(dlba)
		if !found {
			return nil, false, false
		}
		unit, err := d.chd.readUnit(frameIdx)
		if err != nil {
			return nil, false, false
		}
		if d.chd.isDVD || len(unit) == 2048 {
			return expandSector(storeUser2048, unit[:2048], dlba, false), false, true
		}
		return d.chd.exposeSector(tm, unit, dlba), tm.audio, true
	}
	s, off, found := d.locate(lba + d.base)
	if !found {
		return nil, false, false
	}
	if s.store != storeRaw {
		src := make([]byte, s.mainSize())
		if n, _ := s.f.ReadAt(src, off); n < len(src) {
			return nil, false, false
		}
		audio := s.audio || d.audioAt(lba+d.base)
		return expandSector(s.store, src, lba+d.base, audio), audio, true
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
	if d.chd != nil && !d.chd.isDVD && d.chd.unitBytes == chdCDFrame {
		tm, frameIdx, found := d.chd.locateFrame(dlba)
		if !found {
			return nil
		}
		unit, err := d.chd.readUnit(frameIdx)
		if err != nil || len(unit) < chdCDFrame {
			return nil
		}
		if tm.subType == "RW" {
			return unit[rawSector:chdCDFrame]
		}
		return unpackSub(unit[rawSector:chdCDFrame])
	}
	if d.sub != nil {
		buf := make([]byte, subSize)
		n, _ := d.sub.ReadAt(buf, (dlba-d.subBase)*subSize)
		if n == subSize {
			return buf
		}
		return nil
	}
	s, off, found := d.locate(dlba)
	if !found || !s.hasSub() {
		return nil
	}
	switch s.subKind {
	case subLinear96:
		buf := make([]byte, subSize)
		if n, _ := s.f.ReadAt(buf, off+s.mainSize()); n != subSize {
			return nil
		}
		return buf
	case subQ16:
		q := make([]byte, 16)
		if n, _ := s.f.ReadAt(q, off+s.mainSize()); n != 16 {
			return nil
		}
		out := make([]byte, subSize)
		copy(out[12:24], q[:12])
		return out
	default:
		packed := make([]byte, subSize)
		if n, _ := s.f.ReadAt(packed, off+s.mainSize()); n != subSize {
			return nil
		}
		return unpackSub(packed)
	}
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
