// Package netdrive implements a clean-room mTCP NetDrive server over UDP.
//
// The wire format follows Michael Brutman's public "mTCP NetDrive Protocol
// Notes" (http://www.brutman.com/mTCP/Netdrive_protocol, last updated
// 2026-12-21). No mTCP source code was used.
//
// All numeric fields are little-endian.
//
// Common header, protocol versions 1 and 2 (14 bytes):
//
//	0  2  protocol version
//	2  2  session number (0 on the connect request)
//	4  2  sequence number
//	6  1  operation
//	7  1  result code (response)
//	8  4  start LBA
//	12 2  LBA count
//
// Protocol version 3 (16 bytes) adds a 2-byte command extension at offset 14.
package netdrive

import (
	"encoding/binary"
	"errors"
)

const (
	opConnect     = 1
	opDisconnect  = 2
	opRead        = 3
	opWrite       = 4
	opWriteVerify = 5
	opMarkCP      = 6
	opGotoCP      = 7
	opListCP      = 8
	opMediaStatus = 9 // LanDisc v0.4.0 optional extension
	opReadAhead   = 128

	clientUnknown = 0
	clientBlock   = 1 // MS-DOS block device, 512-byte sectors
	clientOptical = 2 // MS-DOS optical device driven by MSCDEX

	resultOK   = 0
	resultFail = 1

	flagReadOnly = 1 << 0

	mediaFlagLoaded     = 1 << 0
	mediaFlagSlotBacked = 1 << 1

	headerV12 = 14
	headerV3  = 16

	// maxPayload keeps a response inside one unfragmented Ethernet UDP datagram.
	maxPayload = 1024
)

var errShort = errors.New("packet too short")

type header struct {
	Version  uint16
	Session  uint16
	Sequence uint16
	Op       uint8
	Result   uint8
	StartLBA uint32
	Count    uint16
	CmdExt   uint16
}

func headerLen(version uint16) int {
	if version >= 3 {
		return headerV3
	}
	return headerV12
}

func parseHeader(b []byte) (header, error) {
	if len(b) < headerV12 {
		return header{}, errShort
	}
	h := header{
		Version:  binary.LittleEndian.Uint16(b[0:2]),
		Session:  binary.LittleEndian.Uint16(b[2:4]),
		Sequence: binary.LittleEndian.Uint16(b[4:6]),
		Op:       b[6],
		Result:   b[7],
		StartLBA: binary.LittleEndian.Uint32(b[8:12]),
		Count:    binary.LittleEndian.Uint16(b[12:14]),
	}
	if h.Version >= 3 {
		if len(b) < headerV3 {
			return header{}, errShort
		}
		h.CmdExt = binary.LittleEndian.Uint16(b[14:16])
	}
	return h, nil
}

func (h header) append(dst []byte) []byte {
	var buf [headerV3]byte
	binary.LittleEndian.PutUint16(buf[0:2], h.Version)
	binary.LittleEndian.PutUint16(buf[2:4], h.Session)
	binary.LittleEndian.PutUint16(buf[4:6], h.Sequence)
	buf[6] = h.Op
	buf[7] = h.Result
	binary.LittleEndian.PutUint32(buf[8:12], h.StartLBA)
	binary.LittleEndian.PutUint16(buf[12:14], h.Count)
	n := headerLen(h.Version)
	if n == headerV3 {
		binary.LittleEndian.PutUint16(buf[14:16], h.CmdExt)
	}
	return append(dst, buf[:n]...)
}

type connectReq struct {
	MAC        [6]byte
	ClientType uint16
	BlockSize  uint16
	OS         string
	Image      string
}

func parseConnect(h header, b []byte) (connectReq, error) {
	off := headerLen(h.Version)
	var req connectReq
	if len(b) < off+6 {
		return req, errShort
	}
	copy(req.MAC[:], b[off:off+6])
	off += 6
	if h.Version >= 2 {
		if len(b) < off+44 {
			return req, errShort
		}
		req.ClientType = binary.LittleEndian.Uint16(b[off : off+2])
		req.BlockSize = binary.LittleEndian.Uint16(b[off+2 : off+4])
		osField := b[off+4 : off+44]
		req.OS = cstring(osField)
		off += 44
	} else {
		req.ClientType = clientBlock
		req.BlockSize = 512
	}
	if off > len(b) {
		return req, errShort
	}
	name := b[off:]
	if len(name) > 256 {
		name = name[:256]
	}
	req.Image = cstring(name)
	if req.Image == "" {
		return req, errors.New("missing image name")
	}
	return req, nil
}

func cstring(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

// readHint is the protocol v3 read payload.
type readHint struct {
	MaxAhead  uint16
	Remaining uint16
	DelayMS   uint16
}

func parseReadHint(h header, b []byte) readHint {
	if h.Version < 3 {
		return readHint{}
	}
	off := headerV3
	if len(b) < off+6 {
		return readHint{}
	}
	return readHint{
		MaxAhead:  binary.LittleEndian.Uint16(b[off : off+2]),
		Remaining: binary.LittleEndian.Uint16(b[off+2 : off+4]),
		DelayMS:   binary.LittleEndian.Uint16(b[off+4 : off+6]),
	}
}

func fail(h header, msg string) []byte {
	h.Result = resultFail
	out := h.append(nil)
	return append(out, msg...)
}
