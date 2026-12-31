package iscsi

import "encoding/binary"

// handleReadDiscStructure answers READ DISC STRUCTURE (0xAD, MMC-5/MMC-6).
//
// Supported formats:
//   - 0x00: Physical Format Information (DVD / HD DVD) or Disc Information (BD),
//           returning dumped bytes verbatim if the raw image stored them, or
//           accurate single/dual/multi-layer geometry derived from disc size.
//   - 0x01: Copyright Information (reports none / region-free; no decryption).
//   - 0x03: Burst Cutting Area (BCA) — returned ONLY when the image recorded
//           dumped BCA bytes; otherwise ILLEGAL REQUEST / INVALID FIELD IN CDB.
//   - 0x04: Manufacturing Information (zero-filled 2048 bytes).
//   - 0xFF: READ DISC STRUCTURE Capabilities List.
//
// Copy-protection key/authentication formats (0x02 CSS Disc Key, 0x80-0x86 AACS)
// are deliberately rejected with ILLEGAL REQUEST / INVALID FIELD IN CDB (05/24/00).
func (cn *conn) handleReadDiscStructure(itt uint32, h, cdb []byte) error {
	mediaType := cdb[1] & 0x0f
	format := cdb[7]
	allocLen := int(binary.BigEndian.Uint16(cdb[8:10]))

	prof := cn.activeProfile()
	blocks := cn.mediumBlocks64()

	var payload []byte
	switch format {
	case 0x00: // Physical Format Information (DVD/HD DVD) or Disc Information (BD)
		// If the raw image recorded actual DVD physical structure bytes, serve them verbatim.
		if mediaType == 0x00 {
			if _, d := cn.rawDisc(); d != nil {
				if raw := d.DVDStruct(); len(raw) > 0 {
					payload = raw
					break
				}
			}
		}
		if mediaType == 0x01 || prof == ProfileBD {
			payload = buildBDDiscInfo(blocks)
		} else if prof == ProfileHDDVD {
			payload = buildHDDVDPhysicalFormat(blocks)
		} else {
			payload = buildDVDPhysicalFormat(blocks)
		}

	case 0x01: // Copyright Information
		// Byte 0: Copyright Protection System Type (0x00 = none)
		// Byte 1: Region Management Information (0x00 = all regions permitted)
		payload = []byte{0x00, 0x00, 0x00, 0x00}

	case 0x03: // BCA (Burst Cutting Area) — only when actually stored in the image
		if _, d := cn.rawDisc(); d != nil {
			if bca := d.DVDBCA(); len(bca) > 0 {
				payload = bca
				break
			}
		}
		return cn.check(itt, h, 0x05, 0x24, 0x00)

	case 0x04: // Manufacturing Information
		payload = make([]byte, 2048)

	case 0xff: // READ DISC STRUCTURE Capabilities List
		type capEntry struct {
			code byte
			size uint16
		}
		caps := []capEntry{
			{0x00, 2052},
			{0x01, 8},
		}
		if _, d := cn.rawDisc(); d != nil && len(d.DVDBCA()) > 0 {
			caps = append(caps, capEntry{0x03, uint16(4 + len(d.DVDBCA()))})
		}
		caps = append(caps,
			capEntry{0x04, 2052},
			capEntry{0xff, 0},
		)
		payload = make([]byte, len(caps)*4)
		for i, c := range caps {
			payload[i*4] = c.code
			payload[i*4+1] = 0x40 // RDS=1 (readable), WDS=0 (not writable)
			binary.BigEndian.PutUint16(payload[i*4+2:], c.size)
		}

	default:
		// Includes 0x02 (CSS Disc Key) and 0x80-0x86 (AACS): not supported.
		return cn.check(itt, h, 0x05, 0x24, 0x00)
	}

	out := make([]byte, 4+len(payload))
	binary.BigEndian.PutUint16(out[0:2], uint16(len(payload)+2))
	copy(out[4:], payload)
	return cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)
}

func buildDVDPhysicalFormat(blocks uint64) []byte {
	p := make([]byte, 2048)
	p[0] = 0x01 // Book Type = 0 (DVD-ROM), Part Version = 1
	p[1] = 0x02 // Disc Size = 0 (120mm), Max Rate = 2 (10.08 Mbps)
	dualLayer := blocks > dvdSLMaxBlocks
	if dualLayer {
		// Number of Layers = 1 (2 layers, bits 6..5 = 01b -> 0x20),
		// Track Path = 1 (OTP, bit 4 = 0x10), Layer Type = 1 (embossed).
		p[2] = 0x31
	} else {
		// Number of Layers = 0 (1 layer), Track Path = 0 (PTP), Layer Type = 1 (embossed).
		p[2] = 0x01
	}
	p[3] = 0x00 // Linear Density 0.267 um/bit, Track Density 0.74 um/track

	const startPSN = uint32(0x030000)
	endPSN := startPSN
	if blocks > 0 {
		if blocks-1 > 0x00ffffff-uint64(startPSN) {
			endPSN = 0x00ffffff
		} else {
			endPSN = startPSN + uint32(blocks-1)
		}
	}
	// Bytes 4..7: Starting PSN of Data Area (byte 4 = 0, bytes 5..7 = 24-bit PSN)
	binary.BigEndian.PutUint32(p[4:8], startPSN)
	// Bytes 8..11: End PSN of Data Area
	binary.BigEndian.PutUint32(p[8:12], endPSN)
	// Bytes 12..15: End PSN in Layer 0 (non-zero for OTP dual-layer)
	if dualLayer {
		l0Blocks := blocks / 2
		if l0Blocks > dvdSLMaxBlocks {
			l0Blocks = dvdSLMaxBlocks
		}
		l0End := startPSN + uint32(l0Blocks-1)
		binary.BigEndian.PutUint32(p[12:16], l0End)
	}
	return p
}

func buildHDDVDPhysicalFormat(blocks uint64) []byte {
	p := make([]byte, 2048)
	p[0] = 0x01 // Book Type = 0 (HD DVD-ROM), Part Version = 1
	p[1] = 0x04 // 120mm, 36.55 Mbps
	dualLayer := blocks > hddvdSLMaxBlocks
	if dualLayer {
		p[2] = 0x31 // 2 layers, OTP, embossed
	} else {
		p[2] = 0x01 // 1 layer, PTP, embossed
	}
	const startPSN = uint32(0x030000)
	endPSN := startPSN
	if blocks > 0 {
		endPSN = startPSN + uint32(blocks-1)
	}
	binary.BigEndian.PutUint32(p[4:8], startPSN)
	binary.BigEndian.PutUint32(p[8:12], endPSN)
	if dualLayer {
		l0End := startPSN + uint32(blocks/2-1)
		binary.BigEndian.PutUint32(p[12:16], l0End)
	}
	return p
}

func buildBDDiscInfo(blocks uint64) []byte {
	// MMC-6 BD Disc Information Unit (64 bytes minimum, pad to 112 bytes).
	p := make([]byte, 112)
	p[0] = 'D'
	p[1] = 'I'
	p[2] = 0x01 // DI Format = 1 (BD-ROM)
	p[3] = 0x01 // Number of DI units in each DI block
	copy(p[8:11], "BDO") // Disc Type Identifier: BD-ROM
	// Disc size (120mm = 0) | Class (0) | Version (1)
	p[11] = 0x01
	var layers byte = 1
	switch {
	case blocks > bdTLMaxBlocks:
		layers = 4 // BD-XL 128 GB
	case blocks > bdDLMaxBlocks:
		layers = 3 // BD-XL 100 GB
	case blocks > bdSLMaxBlocks:
		layers = 2 // BD-50 DL
	}
	// Byte 12: Number of layers in bits 7..4, channel bit length in bits 3..0
	p[12] = (layers << 4) | 0x01
	// Byte 13: Layer type (0x01 = BD-ROM embossed)
	p[13] = 0x01
	// Bytes 24..27: Last PSN of User Data Area (starting PSN 0x100000)
	const bdStartPSN = uint32(0x100000)
	lastPSN := bdStartPSN
	if blocks > 0 {
		lastPSN = bdStartPSN + uint32(blocks-1)
	}
	binary.BigEndian.PutUint32(p[24:28], lastPSN)
	return p
}

// handleReportKey answers REPORT KEY (0xA4).
//
// ONLY Key Format 0x08 (RPC State / Region Playback Control) with Key Class
// 0x00 is implemented, reporting an RPC-II region-free drive so DVD/BD software
// can query drive region status cleanly. All CSS/AACS/CPRM authentication
// handshake formats (AGID, Challenge, Key1, Title Key, ASF, Key Classes != 0)
// return ILLEGAL REQUEST / INVALID FIELD IN CDB (05/24/00).
func (cn *conn) handleReportKey(itt uint32, h, cdb []byte) error {
	keyClass := cdb[7]
	keyFormat := cdb[10] & 0x3f
	allocLen := int(binary.BigEndian.Uint16(cdb[8:10]))

	if keyClass != 0x00 || keyFormat != 0x08 {
		return cn.check(itt, h, 0x05, 0x24, 0x00)
	}
	out := []byte{
		0x00, 0x06, // Data length (6 bytes following)
		0x00, 0x00, // Reserved
		0x24,       // Type Code = 00b (NONE), Vendor Resets = 4 (100b), User Changes = 4 (100b)
		0x00,       // Region Mask: all 8 regions permitted
		0x01,       // RPC Scheme = 01h (RPC-II)
		0x00,       // Reserved
	}
	return cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)
}
