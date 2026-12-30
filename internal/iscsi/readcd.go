package iscsi

import (
	"encoding/binary"
	"os"

	"github.com/CraZyP-industries/landisc/internal/rawdisc"
)

// sectorSource returns the 2352-byte sector and audio flag for cooked LBA.
// For cooked images it builds a Mode 1 sector from the 2048-byte block.
func (cn *conn) sectorSource(d *rawdisc.Disc, lba int64) (sec []byte, audio bool, ok bool) {
	if d != nil {
		return d.RawSector(lba)
	}
	sl, _ := cn.current()
	f, err := os.Open(sl.ISOPath)
	if err != nil {
		return nil, false, false
	}
	defer f.Close()
	user := make([]byte, 2048)
	n, _ := f.ReadAt(user, lba*2048)
	if n == 0 {
		return nil, false, false
	}
	return synthRaw(user, lba), false, true
}

// handleReadCD answers READ CD (0xBE) and READ CD MSF (0xB9).
func (cn *conn) handleReadCD(itt uint32, h, cdb []byte) error {
	var start, n int64
	if cdb[0] == 0xbe {
		start = int64(int32(binary.BigEndian.Uint32(cdb[2:6])))
		n = int64(cdb[6])<<16 | int64(cdb[7])<<8 | int64(cdb[8])
	} else {
		start = msfToLBA(cdb[3], cdb[4], cdb[5])
		n = msfToLBA(cdb[6], cdb[7], cdb[8]) - start
	}
	if n <= 0 {
		return cn.good(itt, h)
	}
	if start < 0 || start+n > int64(cn.mediumBlocks()) {
		return cn.check(itt, h, 0x05, 0x21, 0x00)
	}
	flags := cdb[9]
	sync_ := flags&0x80 != 0
	hdr := (flags >> 5) & 0x03
	user := flags&0x10 != 0
	edc := flags&0x08 != 0
	errField := (flags >> 1) & 0x03
	subSel := cdb[10] & 0x07
	if errField == 3 || subSel > 4 || subSel == 3 {
		return cn.check(itt, h, 0x05, 0x24, 0x00)
	}
	entry, d := cn.rawDisc()
	checkErrors := d != nil && cn.reproduceErrors(entry)
	mode := cn.recovery()[2]
	badLBA := int64(-1)
	var out []byte
	for i := int64(0); i < n; i++ {
		lba := start + i
		sec, audio, ok := cn.sectorSource(d, lba)
		if !ok {
			return cn.check(itt, h, 0x03, 0x11, 0x00)
		}
		// Audio has no EDC. Mode 1 and Mode 2 use the same stored-EDC
		// checks as READ(10) and READ(12).
		bad := checkErrors && !audio && d.Bad(lba)
		if bad && badLBA < 0 {
			badLBA = lba
		}
		if bad && mode&recoveryRC == 0 && mode&recoveryTB == 0 {
			return cn.mediaError(itt, h, out, badLBA)
		}
		mode2 := !audio && sec[15] == 2
		if sync_ {
			out = append(out, sec[0:12]...)
		}
		switch hdr {
		case 1: // header (4)
			out = append(out, sec[12:16]...)
		case 2: // sub-header (8), Mode 2 only
			if mode2 {
				out = append(out, sec[16:24]...)
			}
		case 3: // all headers
			out = append(out, sec[12:16]...)
			if mode2 {
				out = append(out, sec[16:24]...)
			}
		}
		if user {
			switch {
			case audio:
				out = append(out, sec[0:2352]...)
			case mode2 && sec[18]&0x20 != 0:
				out = append(out, sec[24:2348]...) // Form 2 user data (2324 + 4 EDC bytes kept apart below)
			case mode2:
				out = append(out, sec[24:2072]...)
			default:
				out = append(out, sec[16:2064]...)
			}
		}
		if edc {
			if audio {
				out = append(out, make([]byte, 0)...)
			} else {
				out = append(out, sec[2064:2352]...) // EDC, zeros, ECC (288 bytes)
			}
		}
		if errField != 0 {
			c2 := []byte(nil)
			if d != nil {
				c2 = d.C2(lba)
			}
			if c2 == nil {
				c2 = make([]byte, 294)
				if d != nil && d.Bad(lba) {
					for j := range c2 {
						c2[j] = 0xff
					}
				}
			}
			out = append(out, c2...)
			if errField == 2 {
				blk := byte(0)
				if d != nil && d.Bad(lba) {
					blk = 0x80
				}
				out = append(out, blk, 0)
			}
		}
		if subSel != 0 {
			var sub []byte
			if d != nil {
				sub = d.Subchannel(lba)
			}
			if sub == nil {
				if d != nil {
					sub = synthPW(synthQ(d, lba))
				} else {
					sub = synthPW(synthCookedQ(lba, int64(cn.mediumBlocks())))
				}
			}
			switch subSel {
			case 1:
				out = append(out, sub...)
			case 2:
				out = append(out, sub[12:28]...)
			case 4:
				out = append(out, sub[24:96]...)
			}
		}
		if bad && mode&recoveryRC == 0 {
			return cn.mediaError(itt, h, out, badLBA)
		}
	}
	if badLBA >= 0 {
		return cn.mediaError(itt, h, out, badLBA)
	}
	return cn.dataIn(itt, h, out, statusGood)
}

// synthPW builds deinterleaved PW subchannel bytes from a formatted Q.
func synthPW(q []byte) []byte {
	sub := make([]byte, 96)
	copy(sub[12:28], q)
	return sub
}

func synthCookedQ(lba, blocks int64) []byte {
	q := make([]byte, 16)
	q[0] = 0x14
	if lba >= blocks {
		q[1] = 0xaa
	} else {
		q[1] = 0x01
	}
	q[2] = 0x01
	m := framesToMSF(lba)
	q[3], q[4], q[5] = toBCD(m[1]), toBCD(m[2]), toBCD(m[3])
	a := lbaToMSF(uint32(lba))
	q[7], q[8], q[9] = toBCD(a[1]), toBCD(a[2]), toBCD(a[3])
	binary.BigEndian.PutUint16(q[10:12], crc16(q[:10]))
	return q
}

// handleReadSubChannel answers READ SUB-CHANNEL (0x42).
func (cn *conn) handleReadSubChannel(itt uint32, h, cdb []byte) error {
	msf := cdb[1]&0x02 != 0
	subQ := cdb[2]&0x40 != 0
	format := cdb[3]
	allocLen := int(binary.BigEndian.Uint16(cdb[7:9]))
	_, d := cn.rawDisc()
	blocks := int64(cn.mediumBlocks())
	hdr := func(n int) []byte {
		out := make([]byte, 4)
		out[1] = 0x15 // audio status: no audio status to report
		binary.BigEndian.PutUint16(out[2:4], uint16(n))
		return out
	}
	switch format {
	case 0x01: // CD-ROM current position
		if !subQ {
			return cn.dataIn(itt, h, clampAlloc(hdr(0), allocLen), statusGood)
		}
		lba := int64(0)
		var q []byte
		if d != nil {
			q = qSub(d, lba)
		} else {
			q = synthCookedQ(lba, blocks)
		}
		out := append(hdr(12), format, q[0], q[1], q[2])
		abs := int64(bcdByte(q[7]))*60*75 + int64(bcdByte(q[8]))*75 + int64(bcdByte(q[9])) - 150
		rel := int64(bcdByte(q[3]))*60*75 + int64(bcdByte(q[4]))*75 + int64(bcdByte(q[5]))
		ab := make([]byte, 4)
		rl := make([]byte, 4)
		if abs < 0 {
			abs = 0
		}
		putTrackAddr(ab, uint32(abs), msf)
		putTrackAddr(rl, uint32(rel), msf)
		out = append(out, ab...)
		out = append(out, rl...)
		return cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)
	case 0x02, 0x03: // Media catalog number, ISRC: none recorded
		out := append(hdr(20), format, 0, 0, 0)
		if format == 0x03 {
			t := cdb[6]
			out = append(out, 0x14, t)
		} else {
			out = append(out, 0, 0)
		}
		out = append(out, make([]byte, 16)...)
		return cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)
	}
	return cn.check(itt, h, 0x05, 0x24, 0x00)
}
