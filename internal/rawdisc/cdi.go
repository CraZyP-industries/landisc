package rawdisc

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
)

// Padus DiscJuggler (.cdi) v2, v3, and v3.5 reader.
//
// Footer (last 8 bytes):
//   - uint32 LE version: 0x80000004 (v2), 0x80000005 (v3), 0x80000006 (v3.5)
//   - uint32 LE offset:  for v2/v3, offset from start of file; for v3.5, distance back from EOF.
const (
	cdiV2  = 0x80000004
	cdiV3  = 0x80000005
	cdiV35 = 0x80000006
)

func (d *Disc) openCDI(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	size := st.Size()
	if size < 16 {
		f.Close()
		return ErrNotRaw
	}

	var tail [8]byte
	if _, err := f.ReadAt(tail[:], size-8); err != nil {
		f.Close()
		return err
	}
	ver := binary.LittleEndian.Uint32(tail[0:4])
	hdrOff := int64(binary.LittleEndian.Uint32(tail[4:8]))
	var pos int64
	switch ver {
	case cdiV2:
		d.Format = "cdi-v2"
		pos = hdrOff
	case cdiV3:
		d.Format = "cdi-v3"
		pos = hdrOff
	case cdiV35:
		d.Format = "cdi-v3.5"
		pos = size - hdrOff
	default:
		f.Close()
		return ErrNotRaw
	}
	if pos < 0 || pos >= size-8 {
		f.Close()
		return fmt.Errorf("rawdisc: invalid cdi header offset in %s", filepath.Base(path))
	}
	metaLen := size - 8 - pos
	if metaLen > 16<<20 {
		f.Close()
		return fmt.Errorf("rawdisc: cdi header too large in %s", filepath.Base(path))
	}
	meta := make([]byte, metaLen)
	if _, err := f.ReadAt(meta, pos); err != nil {
		f.Close()
		return err
	}

	p := 0
	readU16 := func() (uint16, bool) {
		if p+2 > len(meta) {
			return 0, false
		}
		v := binary.LittleEndian.Uint16(meta[p : p+2])
		p += 2
		return v, true
	}
	readU32 := func() (uint32, bool) {
		if p+4 > len(meta) {
			return 0, false
		}
		v := binary.LittleEndian.Uint32(meta[p : p+4])
		p += 4
		return v, true
	}

	numSessions, ok := readU16()
	if !ok || numSessions == 0 {
		f.Close()
		return fmt.Errorf("rawdisc: invalid cdi session count in %s", filepath.Base(path))
	}

	d.files = append(d.files, f)
	var dataOff int64
	trackNum := 1
	var leadOut int64

	for sess := 1; sess <= int(numSessions); sess++ {
		numTracks, ok := readU16()
		if !ok {
			break
		}
		for t := 0; t < int(numTracks); t++ {
			// Skip optional extra data flag (4 bytes) + 20-byte track start marker.
			if p+4 > len(meta) {
				break
			}
			extra := binary.LittleEndian.Uint32(meta[p : p+4])
			p += 4
			if extra != 0 {
				p += 8
			}
			// Two 10-byte track start markers (00 00 01 00 00 00 FF FF FF FF).
			p += 20
			// 4 reserved bytes + filename length (1 byte) + filename.
			if p+5 > len(meta) {
				break
			}
			p += 4
			fnLen := int(meta[p])
			p += 1 + fnLen
			// Skip 11 + 4 + 4 bytes (unknown/image flags), then read new format marker.
			p += 19
			if p+4 > len(meta) {
				break
			}
			if binary.LittleEndian.Uint32(meta[p:p+4]) == 0x80000000 {
				p += 8
			}
			p += 2

			pregapLen, ok1 := readU32()
			trackLen, ok2 := readU32()
			if !ok1 || !ok2 {
				break
			}
			p += 6 // 6 reserved bytes
			mode, ok3 := readU32()
			if !ok3 {
				break
			}
			p += 12 // unknown
			startLBA, ok4 := readU32()
			totalLen, ok5 := readU32()
			if !ok4 || !ok5 {
				break
			}
			p += 16 // unknown
			secSizeCode, ok6 := readU32()
			if !ok6 {
				break
			}
			p += 29 // control / trailing fields
			if ver != cdiV2 {
				p += 5
				if p+4 <= len(meta) && binary.LittleEndian.Uint32(meta[p:p+4]) == 0xffffffff {
					p += 78
				}
			}

			secSz, store, subKind := cdiSectorLayout(secSizeCode, mode)
			audio := mode == 0
			modeNum := int(mode)
			ctl := byte(0x04)
			if audio {
				ctl = 0x00
			}
			// CDI stores pregap + trackLen = totalLen sectors sequentially in file.
			nSec := int64(totalLen)
			if nSec <= 0 {
				nSec = int64(pregapLen) + int64(trackLen)
			}
			if nSec > 0 && dataOff+nSec*secSz <= pos {
				idx0 := int64(-1)
				if pregapLen > 0 {
					idx0 = int64(startLBA)
				}
				d.segments = append(d.segments, segment{
					f: f, off: dataOff, n: nSec, start: int64(startLBA),
					size: secSz, audio: audio, store: store, subKind: subKind,
				})
				d.Tracks = append(d.Tracks, Track{
					Number: trackNum, Audio: audio, Mode: modeNum, Control: ctl,
					Start: int64(startLBA) + int64(pregapLen), Index0: idx0, Session: sess,
				})
				if end := int64(startLBA) + nSec; end > leadOut {
					leadOut = end
				}
			}
			dataOff += nSec * secSz
			trackNum++
		}
		// Session footer (12 bytes for v2/v3, 13 bytes for v3.5).
		if ver == cdiV35 {
			p += 13
		} else {
			p += 12
		}
	}
	d.LeadOut = leadOut
	if len(d.segments) == 0 {
		d.Close()
		return fmt.Errorf("rawdisc: no readable tracks in cdi %s", filepath.Base(path))
	}
	return nil
}

func cdiSectorLayout(code, mode uint32) (secSz int64, store, subKind byte) {
	switch code {
	case 0:
		secSz = 2048
		if mode == 2 {
			store = storeForm1_2048
		} else {
			store = storeUser2048
		}
	case 1:
		secSz = 2336
		store = storeMode2_2336
	case 2:
		secSz = 2352
		store = storeRaw
	case 3:
		secSz = 2368
		store = storeRaw
		subKind = subQ16
	case 4:
		secSz = 2448
		store = storeRaw
		subKind = subPacked96
	default:
		secSz = 2352
		store = storeRaw
	}
	return
}
