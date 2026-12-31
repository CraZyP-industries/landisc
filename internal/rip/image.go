package rip

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
)

const (
	sectorSize = 2352
	subSize    = 96
)

var syncPattern = []byte{0x00, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x00}

func toBCD(x int) byte { return byte(x/10)<<4 | byte(x%10) }

// edcTable is the CD-ROM EDC CRC-32 table (reversed polynomial 0xD8018001),
// the same one LanDisc uses to find unreadable sectors.
var edcTable = func() (t [256]uint32) {
	for i := range t {
		e := uint32(i)
		for j := 0; j < 8; j++ {
			if e&1 != 0 {
				e = (e >> 1) ^ 0xD8018001
			} else {
				e >>= 1
			}
		}
		t[i] = e
	}
	return t
}()

func edc(b []byte) uint32 {
	var c uint32
	for _, x := range b {
		c = (c >> 8) ^ edcTable[(c^uint32(x))&0xff]
	}
	return c
}

// MarkUnreadable turns a data sector into one LanDisc reports as unreadable.
// A sector that already has a broken sync or a bad EDC is kept as it is.
// Otherwise the stored EDC is inverted, so the sector's contents survive but
// the EDC check fails, as on a protected disc with deliberately bad sectors.
// mode is the track mode (1 or 2) used when the sector has to be rebuilt.
func MarkUnreadable(s []byte, lba int64, mode int) {
	if len(s) < sectorSize {
		return
	}
	if !hasSync(s) {
		if allZero(s) {
			rebuildSector(s, lba, mode)
		} else {
			return // broken sync already marks it unreadable
		}
	}
	switch s[15] {
	case 1:
		v := binary.LittleEndian.Uint32(s[2064:2068])
		if edc(s[:2064]) == v {
			binary.LittleEndian.PutUint32(s[2064:2068], v^0xffffffff)
		}
	case 2:
		if s[18]&0x20 != 0 {
			v := binary.LittleEndian.Uint32(s[2348:2352])
			if v == 0 || edc(s[16:2348]) == v {
				if v == 0 {
					v = edc(s[16:2348])
				}
				binary.LittleEndian.PutUint32(s[2348:2352], v^0xffffffff)
				if binary.LittleEndian.Uint32(s[2348:2352]) == 0 {
					binary.LittleEndian.PutUint32(s[2348:2352], 1)
				}
			}
		} else {
			v := binary.LittleEndian.Uint32(s[2072:2076])
			if edc(s[16:2072]) == v {
				binary.LittleEndian.PutUint32(s[2072:2076], v^0xffffffff)
			}
		}
	default:
		rebuildSector(s, lba, mode)
		MarkUnreadable(s, lba, mode)
	}
}

func hasSync(s []byte) bool {
	return len(s) >= 12 && string(s[:12]) == string(syncPattern)
}

func allZero(s []byte) bool {
	for _, b := range s {
		if b != 0 {
			return false
		}
	}
	return true
}

// rebuildSector writes a blank Mode 1 or Mode 2 Form 1 sector with a valid header.
func rebuildSector(s []byte, lba int64, mode int) {
	for i := range s[:sectorSize] {
		s[i] = 0
	}
	copy(s, syncPattern)
	f := lba + 150
	s[12], s[13], s[14] = toBCD(int(f/4500)), toBCD(int((f/75)%60)), toBCD(int(f%75))
	if mode == 2 {
		s[15] = 2
		copy(s[16:20], []byte{0, 0, 0x08, 0})
		copy(s[20:24], s[16:20])
		binary.LittleEndian.PutUint32(s[2072:2076], edc(s[16:2072]))
		return
	}
	s[15] = 1
	binary.LittleEndian.PutUint32(s[2064:2068], edc(s[:2064]))
}

// DeinterleaveSub converts the interleaved P-W subchannel returned by READ CD
// (one bit per channel in each byte, P in bit 7) to the deinterleaved layout
// of .sub files (12 bytes per channel, P first).
func DeinterleaveSub(p []byte) []byte {
	out := make([]byte, subSize)
	for i := 0; i < subSize && i < len(p); i++ {
		for ch := 0; ch < 8; ch++ {
			out[ch*12+i/8] |= ((p[i] >> (7 - ch)) & 1) << (7 - i%8)
		}
	}
	return out
}

// SynthSub builds a normal deinterleaved subchannel record for disc LBA lba.
func SynthSub(t *TOC, lba int64) []byte {
	tr := t.TrackAt(lba)
	q := make([]byte, 12)
	q[0] = tr.Control<<4 | 1
	q[1] = toBCD(tr.Number)
	q[2] = 1
	rel := lba - tr.Start
	if rel < 0 {
		rel = -rel
		q[2] = 0
	}
	q[3], q[4], q[5] = toBCD(int(rel/4500)), toBCD(int((rel/75)%60)), toBCD(int(rel%75))
	a := lba + 150
	q[7], q[8], q[9] = toBCD(int(a/4500)), toBCD(int((a/75)%60)), toBCD(int(a%75))
	crc := crc16(q[:10])
	q[10], q[11] = byte(crc>>8), byte(crc)
	out := make([]byte, subSize)
	copy(out[12:24], q)
	return out
}

func crc16(b []byte) uint16 {
	crc := uint16(0)
	for _, x := range b {
		crc ^= uint16(x) << 8
		for i := 0; i < 8; i++ {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return ^crc
}

// WriteCUE writes a CUE sheet for the TOC. binName is the BIN file name.
func WriteCUE(w io.Writer, t *TOC, binName string) error {
	bw := bufio.NewWriter(w)
	fmt.Fprintf(bw, "FILE %q BINARY\n", binName)
	base := t.Tracks[0].Start
	for i, tr := range t.Tracks {
		mode := "MODE1/2352"
		switch {
		case tr.Audio():
			mode = "AUDIO"
		case tr.Mode2:
			mode = "MODE2/2352"
		}
		fmt.Fprintf(bw, "  TRACK %02d %s\n", tr.Number, mode)
		start := tr.Start - base
		if i > 0 && tr.Session != t.Tracks[i-1].Session && start >= 150 {
			// Gap between sessions: the pregap belongs to this track.
			fmt.Fprintf(bw, "    INDEX 00 %s\n", cueMSF(start-150))
		}
		fmt.Fprintf(bw, "    INDEX 01 %s\n", cueMSF(start))
	}
	return bw.Flush()
}

func cueMSF(f int64) string {
	if f < 0 {
		f = 0
	}
	return fmt.Sprintf("%02d:%02d:%02d", f/4500, (f/75)%60, f%75)
}
