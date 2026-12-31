package rawdisc

// Alcohol 120% MDS/MDF reader.
//
// Format sources (public documentation of the reverse-engineered format):
//   - Martin Korth (nocash), PSXSPX, "CDROM Disk Images MDS/MDF (Alcohol 120%)":
//     https://problemkaputt.de/psxspx-cdrom-disk-images-mds-mdf-alcohol-120.htm
//   - libmirage MDS parser (GPL, used only as a format reference, no code copied):
//     https://github.com/cdemu/cdemu/tree/master/libmirage/images/image-mds
//
// Layout summary:
//   header 0x58 bytes: "MEDIA DESCRIPTOR", medium type at 0x12 (0x10 and up =
//   DVD), session count at 0x14, session block offset at 0x50, offset of the
//   extra data blocks (DPM / read errors) at 0x54.
//   session block 0x18 bytes: session number at 0x08, data block count at
//   0x0a, data block offset at 0x14.
//   track block 0x50 bytes: mode at 0x00 (low nibble: 1/9 audio, 2/A Mode 1,
//   0/3/7/B Mode 2, 4/C Mode 2 Form 1, 5/D Mode 2 Form 2), subchannel at 0x01
//   (8 = 96 interleaved bytes after each sector), ADR/Control at 0x02 with the
//   nibbles swapped (control in the low nibble), point at 0x04, lead-out MSF
//   at 0x09..0x0b for point A2, extra block offset at 0x0c, sector size at
//   0x10, start sector (PLBA) at 0x24, MDF offset at 0x28, filename block
//   offset at 0x34.
//   extra block 8 bytes: pregap sectors, track sectors. Pregap sectors are
//   not stored in the MDF. For DVD media the extra offset field holds the
//   track length instead.

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// How a sector is stored in the image file.
const (
	storeRaw        = iota // 2352-byte sector
	storeUser2048          // Mode 1 user data only
	storeMode2_2336        // Mode 2 sector without the 16-byte sync
	storeForm1_2048        // Mode 2 Form 1 user data only
	storeForm2             // Mode 2 Form 2 user data (2324 bytes, maybe +4 EDC)
)

type mdsTrack struct {
	mode, subch, ctl, point int
	secSize                 int
	pregap, length          int64
	haveExtra               bool
	plba                    int64
	off                     int64
	fnOff                   int
	session                 int
}

func (d *Disc) openMDS(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if len(b) < 0x58 || string(b[:16]) != "MEDIA DESCRIPTOR" {
		return ErrNotRaw
	}
	dvd := le16(b[0x12:]) >= 0x10
	sessions := le16(b[0x14:])
	sessOff := int(le32(b[0x50:]))
	d.dpm = parseMDSDPM(b, int(le32(b[0x54:])))
	mdf := sibling(path, ".mdf")
	var blocks []mdsTrack
	leadOut := int64(-1)
	for s := 0; s < sessions; s++ {
		so := sessOff + s*0x18
		if sessOff <= 0 || so+0x18 > len(b) {
			break
		}
		sessNum := le16(b[so+0x08:])
		if sessNum <= 0 {
			sessNum = s + 1
		}
		total := int(b[so+0x0a])
		dbo := int(le32(b[so+0x14:]))
		for i := 0; i < total; i++ {
			o := dbo + i*0x50
			if dbo <= 0 || o+0x50 > len(b) {
				break
			}
			e := mdsTrack{mode: int(b[o]), subch: int(b[o+1]), ctl: int(b[o+2] & 0x0f), point: int(b[o+4]), session: sessNum}
			if e.point >= 0xa0 || e.point == 0 {
				if e.point == 0xa2 && s == sessions-1 {
					leadOut = int64(b[o+9])*60*75 + int64(b[o+10])*75 + int64(b[o+11]) - 150
				}
				continue
			}
			extra := int(le32(b[o+0x0c:]))
			e.secSize = le16(b[o+0x10:])
			e.plba = int64(int32(le32(b[o+0x24:])))
			e.off = int64(binary.LittleEndian.Uint64(b[o+0x28:]))
			e.fnOff = int(le32(b[o+0x34:]))
			if dvd {
				if extra > 0 {
					e.length = int64(extra)
				}
			} else if extra > 0 && extra+8 <= len(b) {
				e.pregap = int64(le32(b[extra:]))
				e.length = int64(le32(b[extra+4:]))
				e.haveExtra = true
			}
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
	cooked := false
	for i, e := range blocks {
		ss := int64(e.secSize)
		main := ss
		switch ss {
		case rawSector + subSize, 2048 + subSize, 2336 + subSize, 2324 + subSize, 2328 + subSize:
			main -= subSize
		}
		audio := e.ctl&4 == 0
		store := byte(storeRaw)
		switch main {
		case rawSector:
			store = storeRaw
		case 2048:
			store = storeUser2048
			if m := e.mode & 0x0f; m == 0x04 || m == 0x0c {
				store = storeForm1_2048
			}
		case 2336:
			store = storeMode2_2336
		case 2324, 2328:
			store = storeForm2
		default:
			if audio {
				continue
			}
			return ErrNotRaw
		}
		if store != storeRaw {
			cooked = true
		}
		var end int64
		if i+1 < len(blocks) {
			end = blocks[i+1].off
		} else {
			end = fsize
		}
		avail := (end - e.off) / ss
		n := e.length
		start := e.plba
		// Some images may store the pregap before INDEX 01. Detect it from
		// the distance to the next track (or the end of the file).
		if e.pregap > 0 && e.haveExtra && avail >= e.pregap+e.length && e.length > 0 {
			n = e.pregap + e.length
			start = e.plba - e.pregap
		}
		if n <= 0 || n > avail {
			n = avail
		}
		if n <= 0 {
			continue
		}
		subKind := byte(subNone)
		if main != ss {
			subKind = subPacked96
		}
		d.segments = append(d.segments, segment{f: f, off: e.off, n: n, start: start, size: ss, audio: audio, store: store, subKind: subKind})
		mode := 1
		switch e.mode & 0x0f {
		case 0x1, 0x9:
			mode = 0
		case 0x0, 0x3, 0x4, 0x5, 0x7, 0xb, 0xc, 0xd:
			mode = 2
		}
		if audio {
			mode = 0
		}
		tr := Track{Number: e.point, Audio: audio, Mode: mode, Control: byte(e.ctl & 0x0f), Start: e.plba, Index0: -1, Session: e.session}
		if e.pregap > 0 {
			tr.Index0 = e.plba - e.pregap
		}
		d.Tracks = append(d.Tracks, tr)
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
	if cooked {
		d.Format = "mds/mdf cooked"
	}
	return nil
}

func putBCDHeader(s []byte, dlba int64, mode byte) {
	s[0] = 0
	for i := 1; i < 11; i++ {
		s[i] = 0xff
	}
	f := dlba + 150
	bcd := func(x int64) byte { return byte((x/10)<<4 + x%10) }
	s[12], s[13], s[14], s[15] = bcd(f/(75*60)), bcd((f/75)%60), bcd(f%75), mode
}

func putLE32(b []byte, v uint32) { binary.LittleEndian.PutUint32(b, v) }

// expandSector rebuilds a 2352-byte sector from a stored partial sector.
func expandSector(store byte, src []byte, dlba int64, audio bool) []byte {
	s := make([]byte, rawSector)
	switch store {
	case storeUser2048:
		if audio {
			copy(s, src)
			return s
		}
		putBCDHeader(s, dlba, 1)
		copy(s[16:2064], src)
		putLE32(s[2064:2068], EDC(s[:2064]))
	case storeMode2_2336:
		putBCDHeader(s, dlba, 2)
		copy(s[16:], src)
	case storeForm1_2048:
		putBCDHeader(s, dlba, 2)
		copy(s[16:24], []byte{0, 0, 0x08, 0, 0, 0, 0x08, 0})
		copy(s[24:2072], src)
		putLE32(s[2072:2076], EDC(s[16:2072]))
	case storeForm2:
		putBCDHeader(s, dlba, 2)
		copy(s[16:24], []byte{0, 0, 0x28, 0, 0, 0, 0x28, 0})
		copy(s[24:], src)
	default:
		copy(s, src)
	}
	return s
}

// mainSize returns the stored main-channel size of a segment.
func (s segment) mainSize() int64 {
	if s.subKind == subQ16 && s.size > 16 {
		return s.size - 16
	}
	if s.size == rawSector+subSize || s.size > rawSector && s.store == storeRaw {
		return rawSector
	}
	if s.size > subSize && s.hasSub() {
		return s.size - subSize
	}
	return s.size
}

func (s segment) hasSub() bool {
	if s.subKind != subNone {
		return true
	}
	switch s.size {
	case rawSector + subSize, 2048 + subSize, 2336 + subSize, 2324 + subSize, 2328 + subSize:
		return true
	}
	return false
}

// parseMDSDPM parses the Alcohol 120% Data Position Measurement table referenced
// by MDS header offset 0x54. Returns nil if absent or truncated.
func parseMDSDPM(b []byte, dpmOff int) *DPM {
	if dpmOff <= 0 || dpmOff+8 > len(b) {
		return nil
	}
	numBlocks := int(le32(b[dpmOff:]))
	if numBlocks <= 0 || dpmOff+4+numBlocks*4 > len(b) {
		return nil
	}
	// Use the first valid DPM block.
	for i := 0; i < numBlocks; i++ {
		rel := int(le32(b[dpmOff+4+i*4:]))
		off := dpmOff + rel
		if rel <= 0 || off+12 > len(b) {
			continue
		}
		start := le32(b[off:])
		res := le32(b[off+4:])
		count := int(le32(b[off+8:]))
		if res == 0 || count <= 0 || count > 1_000_000 || off+12+count*4 > len(b) {
			continue
		}
		entries := make([]uint32, count)
		for j := 0; j < count; j++ {
			entries[j] = le32(b[off+12+j*4:])
		}
		return &DPM{Start: start, Resolution: res, Entries: entries}
	}
	return nil
}
