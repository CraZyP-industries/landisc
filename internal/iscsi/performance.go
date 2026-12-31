package iscsi

import "encoding/binary"

// GET PERFORMANCE (MMC-4 section 5.8) Type field values.
const (
	perfTypePerformance = 0x00
)

// Nominal read speeds in units of 1000 bytes/second, as GET PERFORMANCE
// reports them. On CD media MMC counts 2352-byte sectors, so 1x is
// 150 * 2352 = 176.4 kB/s; on DVD media 1x is 1385 kB/s.
const (
	perfCDSpeed  = 48 * 150 * 2352 / 1000 // 48x CD: 8467
	perfDVDSpeed = 16 * 1385              // 16x DVD: 22160
)

// handleGetPerformance answers GET PERFORMANCE (0xAC).
//
// Type 00h (performance) returns the 8-byte performance header and, for
// nominal performance, one descriptor covering the whole medium with a fixed
// speed at both ends (MMC-4 tables 118 to 120). A drive with no performance
// exceptions returns only the header when exceptions are requested.
// Other Type values (01h unusable area, 02h defect status, 03h write speed)
// describe writable media, so a read-only drive answers CHECK CONDITION /
// ILLEGAL REQUEST / INVALID FIELD IN CDB, as MMC-4 section 5.8.3 requires
// for unusable area data on non-writable media.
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

	blocks := int64(cn.mediumBlocks())
	speed := uint32(perfCDSpeed)
	if cn.isDVD() {
		speed = perfDVDSpeed
	}
	end := blocks - 1
	if end < 0 {
		end = 0
	}

	// Descriptors that would be returned if the descriptor limit allowed.
	available := 0
	if except != 0x02 {
		available = 1
		// The Starting LBA is only meaningful for the entire performance list.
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
