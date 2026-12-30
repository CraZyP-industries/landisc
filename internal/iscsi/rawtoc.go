package iscsi

import (
	"encoding/binary"

	"github.com/CraZyP-industries/landisc/internal/rawdisc"
)

// cookedTracks returns the tracks of a raw disc with LBAs relative to cooked
// sector 0, and the cooked lead-out. ok is false when the plain single-track
// TOC already describes the disc.
func (cn *conn) cookedTracks() ([]rawdisc.Track, int64, bool) {
	_, d := cn.rawDisc()
	if d == nil || len(d.Tracks) == 0 {
		return nil, 0, false
	}
	base := d.Base()
	var ts []rawdisc.Track
	for _, t := range d.Tracks {
		t.Start -= base
		if t.Index0 >= 0 {
			t.Index0 -= base
		}
		ts = append(ts, t)
	}
	lead := d.LeadOut - base
	if lead != int64(cn.mediumBlocks()) {
		lead = int64(cn.mediumBlocks())
	}
	multi := len(ts) > 1 || ts[0].Audio || ts[0].Start != 0 || ts[0].Number != 1
	return ts, lead, multi
}

func adrCtl(t rawdisc.Track) byte { return 0x10 | (t.Control & 0x0f) }

// rawTOC builds READ TOC formats 0, 1 and 2 from the raw disc track layout.
func (cn *conn) rawTOC(itt uint32, h, cdb []byte) (bool, error) {
	ts, lead, multi := cn.cookedTracks()
	if !multi {
		_, d := cn.rawDisc()
		format := cdb[2] & 0x0f
		if format == 0 && cdb[9]>>6 != 0 {
			format = cdb[9] >> 6
		}
		if format != 2 || d == nil || d.Base() != 0 || len(d.CCDTOC()) == 0 {
			return false, nil
		}
	}
	msf := (cdb[1] & 0x02) != 0
	format := cdb[2] & 0x0f
	if format == 0 && (cdb[9]>>6) != 0 {
		format = cdb[9] >> 6
	}
	startTrack := cdb[6]
	allocLen := int(binary.BigEndian.Uint16(cdb[7:9]))
	first, last := ts[0].Number, ts[len(ts)-1].Number
	sessions := ts[len(ts)-1].Session
	if sessions < 1 {
		sessions = 1
	}
	if format == 0x02 {
		if _, d := cn.rawDisc(); d != nil && d.Base() == 0 {
			if stored := d.CCDTOC(); len(stored) > 0 {
				lastSession := sessions
				for _, e := range stored {
					if int(e[0]) > lastSession {
						lastSession = int(e[0])
					}
				}
				out := []byte{0, 0, 1, byte(lastSession)}
				found := startTrack == 0
				for _, e := range stored {
					if e[0] == startTrack {
						found = true
					}
					if e[0] >= startTrack {
						out = append(out, e[:]...)
					}
				}
				if !found {
					return true, cn.check(itt, h, 0x05, 0x24, 0x00)
				}
				binary.BigEndian.PutUint16(out[0:2], uint16(len(out)-2))
				return true, cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)
			}
		}
	}
	switch format {
	case 0x00:
		if startTrack == 0xaa {
			out := make([]byte, 12)
			binary.BigEndian.PutUint16(out[0:2], 10)
			out[2], out[3] = byte(first), byte(last)
			out[5] = adrCtl(ts[len(ts)-1])
			out[6] = 0xaa
			putTrackAddr(out[8:12], uint32(lead), msf)
			return true, cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)
		}
		var sel []rawdisc.Track
		for _, t := range ts {
			if startTrack == 0 || t.Number >= int(startTrack) {
				sel = append(sel, t)
			}
		}
		if len(sel) == 0 && startTrack != 0 {
			return true, cn.check(itt, h, 0x05, 0x24, 0x00)
		}
		out := make([]byte, 4+8*(len(sel)+1))
		binary.BigEndian.PutUint16(out[0:2], uint16(len(out)-2))
		out[2], out[3] = byte(first), byte(last)
		for i, t := range sel {
			o := 4 + 8*i
			out[o+1] = adrCtl(t)
			out[o+2] = byte(t.Number)
			st := t.Start
			if st < 0 {
				st = 0
			}
			putTrackAddr(out[o+4:o+8], uint32(st), msf)
		}
		o := 4 + 8*len(sel)
		out[o+1] = adrCtl(ts[len(ts)-1])
		out[o+2] = 0xaa
		putTrackAddr(out[o+4:o+8], uint32(lead), msf)
		return true, cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)
	case 0x01:
		lt := ts[0]
		for _, t := range ts {
			if t.Session == sessions {
				lt = t
				break
			}
		}
		out := make([]byte, 12)
		binary.BigEndian.PutUint16(out[0:2], 10)
		out[2], out[3] = 1, byte(sessions)
		out[5] = adrCtl(lt)
		out[6] = byte(lt.Number)
		st := lt.Start
		if st < 0 {
			st = 0
		}
		putTrackAddr(out[8:12], uint32(st), msf)
		return true, cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)
	case 0x02:
		// Raw TOC: A0, A1, A2 and one entry per track, all MSF, binary like the single-track reply.
		out := make([]byte, 4)
		out[2], out[3] = 1, byte(sessions)
		bcdMSF := func(lba int64) (byte, byte, byte) {
			if lba < 0 {
				lba = 0
			}
			m := lbaToMSF(uint32(lba))
			return m[1], m[2], m[3]
		}
		discType := byte(0x00)
		if ts[0].Audio && len(ts) == 1 {
			discType = 0x00
		}
		a0 := []byte{1, adrCtl(ts[0]), 0, 0xa0, 0, 0, 0, 0, byte(first), discType, 0}
		a1 := []byte{1, adrCtl(ts[len(ts)-1]), 0, 0xa1, 0, 0, 0, 0, byte(last), 0, 0}
		lm, ls, lf := bcdMSF(lead)
		a2 := []byte{1, adrCtl(ts[len(ts)-1]), 0, 0xa2, 0, 0, 0, 0, lm, ls, lf}
		out = append(out, a0...)
		out = append(out, a1...)
		out = append(out, a2...)
		for _, t := range ts {
			m, s, f := bcdMSF(t.Start)
			sess := t.Session
			if sess < 1 {
				sess = 1
			}
			out = append(out, byte(sess), adrCtl(t), 0, byte(t.Number), 0, 0, 0, 0, m, s, f)
		}
		binary.BigEndian.PutUint16(out[0:2], uint16(len(out)-2))
		return true, cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)
	}
	return false, nil
}
