package iscsi

import (
	"encoding/binary"

	"github.com/CraZyP-industries/landisc/internal/rawdisc"
)

type discPosition struct {
	set        bool
	generation uint64
	source     string
	lba        int64
}

func (cn *conn) setPosition(lba int64) {
	if sl, ok := cn.current(); ok {
		cn.position = discPosition{set: true, generation: sl.Generation, source: sl.SourcePath, lba: lba}
	}
}

// currentPosition is the last sector processed by a read on this connection.
// A newly inserted disc starts at logical sector 0.
func (cn *conn) currentPosition() int64 {
	sl, ok := cn.current()
	p := cn.position
	if ok && p.set && p.generation == sl.Generation && p.source == sl.SourcePath &&
		p.lba >= 0 && p.lba < int64(cn.mediumBlocks()) {
		return p.lba
	}
	return 0
}

func discNumber(n int) byte {
	if n >= 0 && n <= 99 {
		return toBCD(byte(n))
	}
	return byte(n)
}

func binaryNumber(b byte) byte {
	if b == 0xaa {
		return b
	}
	return bcdByte(b)
}

// interleaveSub converts the image layout (12 bytes per channel) to the
// layout on the disc and in MMC-3 READ CD replies: one bit of each channel
// per byte, with P in bit 7 and W in bit 0.
func interleaveSub(sub []byte) []byte {
	out := make([]byte, 96)
	for i := 0; i < 96; i++ {
		for ch := 0; ch < 8; ch++ {
			out[i] |= ((sub[ch*12+i/8] >> (7 - i%8)) & 1) << (7 - ch)
		}
	}
	return out
}

// handleReadSubChannel answers READ SUB-CHANNEL (0x42).
func (cn *conn) handleReadSubChannel(itt uint32, h, cdb []byte) error {
	msf := cdb[1]&0x02 != 0
	subQ := cdb[2]&0x40 != 0
	format := cdb[3]
	allocLen := int(binary.BigEndian.Uint16(cdb[7:9]))
	_, d := cn.rawDisc()
	blocks := int64(cn.mediumBlocks())
	astatus, apos, aplaying := cn.audioStatus()
	hdr := func(n int) []byte {
		out := make([]byte, 4)
		out[1] = astatus // audio status (0x15: no audio status to report)
		binary.BigEndian.PutUint16(out[2:4], uint16(n))
		return out
	}
	getQ := func(lba int64) []byte {
		if d != nil {
			return qSub(d, lba)
		}
		return synthCookedQ(lba, blocks)
	}
	switch format {
	case 0x01: // CD-ROM current position
		if !subQ {
			return cn.dataIn(itt, h, clampAlloc(hdr(0), allocLen), statusGood)
		}
		lba := cn.currentPosition()
		if aplaying {
			// While emulated CD audio plays, report the play position.
			lba = apos
			if lba >= blocks && blocks > 0 {
				lba = blocks - 1
			}
		}
		q := getQ(lba)
		if adr := q[0] & 0x0f; adr == 2 || adr == 3 {
			q = extrapolatePosition(d, lba, blocks, q)
		}
		adrCtl := q[0]<<4 | q[0]>>4
		out := append(hdr(12), format, adrCtl, binaryNumber(q[1]), binaryNumber(q[2]))
		abs := int64(bcdByte(q[7]))*60*75 + int64(bcdByte(q[8]))*75 + int64(bcdByte(q[9])) - 150
		rel := int64(bcdByte(q[3]))*60*75 + int64(bcdByte(q[4]))*75 + int64(bcdByte(q[5]))
		ab := make([]byte, 4)
		rl := make([]byte, 4)
		if abs < 0 {
			abs = 0
		}
		putTrackAddr(ab, uint32(abs), msf)
		if msf {
			// Relative time has no 150-frame lead-in offset.
			m := framesToMSF(rel)
			rl[1], rl[2], rl[3] = m[1], m[2], m[3]
		} else {
			if q[2] == 0 {
				rel = -rel
			}
			putTrackAddr(rl, uint32(int32(rel)), false)
		}
		out = append(out, ab...)
		out = append(out, rl...)
		return cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)
	case 0x02, 0x03: // Media catalog number, ISRC
		if !subQ {
			return cn.dataIn(itt, h, clampAlloc(hdr(0), allocLen), statusGood)
		}
		out := make([]byte, 24)
		copy(out, hdr(20))
		out[4] = format
		if format == 0x03 {
			out[5], out[6] = 0x14, cdb[6]
		}
		if subQ && d != nil {
			fillIdentification(out, d, format, cdb[6])
		}
		return cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)
	}
	return cn.check(itt, h, 0x05, 0x24, 0x00)
}

// extrapolatePosition supplies position data when the current Q frame holds
// a catalog number or ISRC (MMC-3, section 5.22.2).
func extrapolatePosition(d *rawdisc.Disc, lba, blocks int64, current []byte) []byte {
	if d == nil {
		return synthCookedQ(lba, blocks)
	}
	// Identification frames are infrequent; limit the backward search.
	for back := int64(1); back <= 100 && lba-back >= 0; back++ {
		prev := d.Subchannel(lba - back)
		if prev == nil {
			break
		}
		q := prev[12:24]
		if q[0]&0x0f != 1 {
			continue
		}
		if crc16(q[:10]) != binary.BigEndian.Uint16(q[10:12]) {
			continue
		}
		out := make([]byte, 16)
		copy(out, q)
		abs := (int64(bcdByte(q[7]))*60+int64(bcdByte(q[8])))*75 + int64(bcdByte(q[9])) + back
		rel := (int64(bcdByte(q[3]))*60+int64(bcdByte(q[4])))*75 + int64(bcdByte(q[5]))
		if q[2] == 0 {
			rel -= back
		} else {
			rel += back
		}
		// At a track boundary, use the track layout instead.
		if trackAt(d, lba+d.Base()).Start != trackAt(d, lba-back+d.Base()).Start || rel < 0 {
			break
		}
		a, r := framesToMSF(abs), framesToMSF(rel)
		out[3], out[4], out[5] = toBCD(r[1]), toBCD(r[2]), toBCD(r[3])
		out[7], out[8], out[9] = toBCD(a[1]), toBCD(a[2]), toBCD(a[3])
		binary.BigEndian.PutUint16(out[10:12], crc16(out[:10]))
		return out
	}
	out := synthQ(d, lba)
	out[0] = current[0]&0xf0 | 1
	return out
}

func fillIdentification(out []byte, d *rawdisc.Disc, format, track byte) {
	var id rawdisc.Identification
	if format == 0x02 {
		id = d.Catalog()
	} else {
		id = d.ISRC(int(track))
	}
	if id.Value == "" {
		return
	}
	if format == 0x03 {
		out[5] = 3<<4 | id.Control
	}
	out[8] = 0x80
	copy(out[9:9+len(id.Value)], id.Value)
	if format == 0x02 {
		out[8+15] = id.Frame
	} else {
		out[8+14] = id.Frame
	}
}
