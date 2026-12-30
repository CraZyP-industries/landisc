package iscsi

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

const (
	opDataOut       = 0x05
	recoveryTB      = 0x20
	recoveryRC      = 0x10
	recoveryPER     = 0x04
	recoveryDTE     = 0x02
	recoveryDCR     = 0x01
	recoveryChange  = 0x37
	maxModeListSize = 4096
)

type recoveryPage [12]byte

func defaultRecoveryPage() recoveryPage {
	return recoveryPage{0x01, 0x0a, 0x00, 0x03}
}

// Mode settings belong to a drive (slot), and persist across media changes
// and reconnects. They are not saved across a server restart.
type recoveryState struct {
	mu    sync.Mutex
	pages map[string]recoveryPage
}

func (cn *conn) recoveryKey() string {
	if sl, ok := cn.current(); ok {
		return strings.ToLower(sl.Name)
	}
	return strings.ToLower(cn.slot)
}

func (cn *conn) recovery() recoveryPage {
	key := cn.recoveryKey()
	r := &cn.s.recovery
	r.mu.Lock()
	defer r.mu.Unlock()
	if p, ok := r.pages[key]; ok {
		return p
	}
	return defaultRecoveryPage()
}

func supportedRecovery(v byte) bool {
	switch v {
	case 0x00, 0x01, 0x04, 0x05, 0x06, 0x07,
		0x10, 0x11, 0x14, 0x15,
		0x20, 0x21, 0x24, 0x25, 0x26, 0x27,
		0x30, 0x31, 0x34, 0x35:
		return true
	}
	return false
}

// mediaError sends any data allowed by the error recovery page, followed by
// a separate SCSI response carrying MEDIUM ERROR and the first bad LBA.
func (cn *conn) mediaError(itt uint32, req []byte, data []byte, bad int64) error {
	sense := senseDataLBA(0x03, 0x11, 0x05, uint32(bad))
	expLen := int(binary.BigEndian.Uint32(req[20:24]))
	overflow := false
	original := len(data)
	if expLen > 0 && len(data) > expLen {
		data = data[:expLen]
		overflow = true
	}
	if len(data) > 0 {
		chunkSize := cn.maxRecv
		if chunkSize <= 0 {
			chunkSize = defaultMaxRecvDataSegment
		}
		var sn uint32
		for off := 0; off < len(data); off += chunkSize {
			end := off + chunkSize
			if end > len(data) {
				end = len(data)
			}
			p := make([]byte, 48)
			p[0] = opDataIn
			if end == len(data) {
				p[1] = 0x80 // end of the data sequence; status follows separately
			}
			binary.BigEndian.PutUint32(p[16:20], itt)
			binary.BigEndian.PutUint32(p[36:40], sn)
			binary.BigEndian.PutUint32(p[40:44], uint32(off))
			if err := cn.writePDUAdvStat(p, data[off:end], false); err != nil {
				return err
			}
			sn++
		}
	}
	resp := make([]byte, 48)
	resp[0] = opSCSIResp
	resp[1] = 0x80
	resp[3] = statusCheckCond
	binary.BigEndian.PutUint32(resp[16:20], itt)
	if overflow {
		resp[1] |= 0x04
		binary.BigEndian.PutUint32(resp[44:48], uint32(original-expLen))
	} else if len(data) > 0 && len(data) < expLen {
		resp[1] |= 0x02
		binary.BigEndian.PutUint32(resp[44:48], uint32(expLen-len(data)))
	}
	payload := make([]byte, 2+len(sense))
	binary.BigEndian.PutUint16(payload, uint16(len(sense)))
	copy(payload[2:], sense)
	return cn.writePDU(resp, payload)
}

// receiveDataOut collects the rest of a small initiator-to-target transfer.
// InitialR2T is Yes, so the initiator waits for R2T for non-immediate data.
func (cn *conn) receiveDataOut(itt uint32, h, data []byte, size int) ([]byte, error) {
	out := append([]byte(nil), data...)
	if len(out) == size {
		return out, nil
	}
	const ttt = 1
	r2t := make([]byte, 48)
	r2t[0] = opR2T
	r2t[1] = 0x80
	copy(r2t[8:16], h[8:16])
	binary.BigEndian.PutUint32(r2t[16:20], itt)
	binary.BigEndian.PutUint32(r2t[20:24], ttt)
	binary.BigEndian.PutUint32(r2t[40:44], uint32(len(out)))
	binary.BigEndian.PutUint32(r2t[44:48], uint32(size-len(out)))
	if err := cn.writePDUAdvStat(r2t, nil, false); err != nil {
		return nil, err
	}
	_ = cn.c.SetReadDeadline(time.Now().Add(30 * time.Second))
	defer cn.c.SetReadDeadline(time.Time{})
	for len(out) < size {
		p := make([]byte, 48)
		if _, err := io.ReadFull(cn.r, p); err != nil {
			return nil, err
		}
		dlen := int(p[5])<<16 | int(p[6])<<8 | int(p[7])
		if dlen > maxRecvDataSegmentCap {
			return nil, fmt.Errorf("iscsi: oversized data-out PDU")
		}
		buf := make([]byte, dlen+(4-dlen%4)%4)
		if _, err := io.ReadFull(cn.r, buf); err != nil {
			return nil, err
		}
		buf = buf[:dlen]
		switch p[0] & 0x3f {
		case opNopOut:
			if err := cn.nop(p); err != nil {
				return nil, err
			}
		case opDataOut:
			off := int(binary.BigEndian.Uint32(p[40:44]))
			if binary.BigEndian.Uint32(p[16:20]) != itt ||
				binary.BigEndian.Uint32(p[20:24]) != ttt ||
				off != len(out) || dlen == 0 || len(out)+dlen > size {
				return nil, fmt.Errorf("iscsi: invalid data-out PDU for MODE SELECT")
			}
			out = append(out, buf...)
		default:
			return nil, fmt.Errorf("iscsi: unexpected PDU during MODE SELECT: 0x%02x", p[0]&0x3f)
		}
	}
	return out, nil
}

// handleModeSelect supports MODE SELECT(6) and MODE SELECT(10) for the
// read/write error recovery page (01h).
func (cn *conn) handleModeSelect(itt uint32, h, cdb, data []byte) error {
	ten := cdb[0] == 0x55
	size := int(cdb[4])
	header := 4
	if ten {
		size = int(binary.BigEndian.Uint16(cdb[7:9]))
		header = 8
	}
	if size == 0 && len(data) == 0 {
		return cn.good(itt, h)
	}
	expected := int(binary.BigEndian.Uint32(h[20:24]))
	if size == 0 || size > maxModeListSize || expected != size || len(data) > size || h[1]&0x20 == 0 {
		return cn.check(itt, h, 0x05, 0x24, 0x00)
	}
	params, err := cn.receiveDataOut(itt, h, data, size)
	if err != nil {
		return err
	}
	if cdb[1]&0x01 != 0 {
		return cn.check(itt, h, 0x05, 0x39, 0x00) // saving parameters not supported
	}
	invalid := func() error { return cn.check(itt, h, 0x05, 0x26, 0x00) }
	if len(params) < header {
		return invalid()
	}
	descLen := int(params[3])
	if ten {
		descLen = int(binary.BigEndian.Uint16(params[6:8]))
	}
	if header+descLen > len(params) {
		return invalid()
	}
	if descLen != 0 {
		if descLen != 8 {
			return invalid()
		}
		desc := params[header : header+8]
		blockLen := int(desc[5])<<16 | int(desc[6])<<8 | int(desc[7])
		if blockLen != 2048 && blockLen != 0 {
			return invalid()
		}
	}
	next := cn.recovery()
	for off := header + descLen; off < len(params); {
		if len(params)-off < 2 {
			return invalid()
		}
		n := 2 + int(params[off+1])
		if off+n > len(params) {
			return invalid()
		}
		p := params[off : off+n]
		off += n
		if p[0] != 0x01 {
			return invalid()
		}
		def := defaultRecoveryPage()
		if len(p) != len(def) || !supportedRecovery(p[2]) {
			return invalid()
		}
		if !bytes.Equal(p[4:], def[4:]) {
			return invalid()
		}
		copy(next[:], p)
	}
	key := cn.recoveryKey()
	r := &cn.s.recovery
	r.mu.Lock()
	if r.pages == nil {
		r.pages = make(map[string]recoveryPage)
	}
	r.pages[key] = next
	r.mu.Unlock()
	return cn.good(itt, h)
}
