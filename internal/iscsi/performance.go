package iscsi

import "encoding/binary"

// GET PERFORMANCE (MMC-4 section 5.8) Type field values.
const (
	perfTypePerformance = 0x00
)

// Nominal read speeds in units of 1000 bytes/second, as GET PERFORMANCE
// reports them. On CD media MMC counts 2352-byte sectors, so 1x is
// 150 * 2352 = 176.4 kB/s; on DVD 1x is 1385 kB/s; on BD 1x is 4496 kB/s;
// on HD DVD 1x is 4569 kB/s.
const (
	perfCDSpeed    = 48 * 150 * 2352 / 1000 // 48x CD: 8467
	perfDVDSpeed   = 16 * 1385              // 16x DVD: 22160
	perfBDSpeed    = 6 * 4496               // 6x BD: 26976
	perfHDDVDSpeed = 4 * 4569               // 4x HD DVD: 18276
)

func (cn *conn) nominalSpeedKB() uint32 {
	switch cn.activeProfile() {
	case ProfileDVD:
		return perfDVDSpeed
	case ProfileBD:
		return perfBDSpeed
	case ProfileHDDVD:
		return perfHDDVDSpeed
	default:
		return perfCDSpeed
	}
}

// handleSetCDSpeed answers SET CD SPEED (0xBB, MMC-3/MMC-5).
// Accepts the requested read speed in kB/s (0xFFFF = maximum nominal speed)
// and stores it so MODE SENSE Page 0x2A reports the selected speed.
func (cn *conn) handleSetCDSpeed(itt uint32, h, cdb []byte) error {
	req := binary.BigEndian.Uint16(cdb[2:4])
	maxSpd := uint16(min(cn.nominalSpeedKB(), 0xfffe))
	if req == 0xffff || req == 0 || req > maxSpd {
		cn.readSpeedKB = maxSpd
	} else {
		cn.readSpeedKB = req
	}
	return cn.good(itt, h)
}

// handleGetPerformance answers GET PERFORMANCE (0xAC).
func (cn *conn) handleGetPerformance(itt uint32, h, cdb []byte) error {
	if cdb[10] != perfTypePerformance {
		return cn.check(itt, h, 0x05, 0x24, 0x00)
	}
	dataType := cdb[1] & 0x1f
	except := dataType & 0x03
	write := dataType&0x04 != 0
	if except == 0x03 {
		return cn.check(itt, h, 0x05, 0x24, 0x00)
	}
	maxDesc := int(binary.BigEndian.Uint16(cdb[8:10]))
	start := int64(binary.BigEndian.Uint32(cdb[2:6]))

	blocks := int64(cn.mediumBlocks64())
	speed := cn.nominalSpeedKB()
	end := blocks - 1
	if end < 0 {
		end = 0
	}

	available := 0
	if except != 0x02 {
		available = 1
		if except == 0x01 && start > end {
			available = 0
		}
	}
	out := make([]byte, 8)
	binary.BigEndian.PutUint32(out[0:4], uint32(4+16*available))
	if write {
		out[4] |= 0x02
	}
	if except == 0x02 {
		out[4] |= 0x01
	}
	if available > 0 && maxDesc > 0 {
		first := int64(0)
		if except == 0x01 && start > 0 {
			first = start
		}
		d := make([]byte, 16)
		binary.BigEndian.PutUint32(d[0:4], uint32(first))
		binary.BigEndian.PutUint32(d[4:8], speed)
		binary.BigEndian.PutUint32(d[8:12], uint32(end))
		binary.BigEndian.PutUint32(d[12:16], speed)
		out = append(out, d...)
	}
	return cn.dataIn(itt, h, out, statusGood)
}
