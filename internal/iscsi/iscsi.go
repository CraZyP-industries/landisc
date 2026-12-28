// Package iscsi is a small userspace iSCSI target that presents each LanDisc
// slot as a removable CD-ROM (SCSI peripheral device type 0x05).
//
// It speaks enough of RFC 3720 for discovery and read-only CD access:
// login, text SendTargets, SCSI INQUIRY, TEST UNIT READY, READ CAPACITY,
// READ(10)/READ(12), MODE SENSE, and REQUEST SENSE. A slot swap or eject
// raises UNIT ATTENTION "NOT READY TO READY CHANGE, MEDIUM MAY HAVE CHANGED".
package iscsi

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	opNopOut   = 0x00
	opSCSICmd  = 0x01
	opLoginReq = 0x03
	opTextReq  = 0x04
	opLogout   = 0x06

	opNopIn      = 0x20
	opSCSIResp   = 0x21
	opLoginResp  = 0x23
	opTextResp   = 0x24
	opDataIn     = 0x25
	opLogoutResp = 0x26
	opR2T        = 0x31

	statusGood      = 0x00
	statusCheckCond = 0x02
)

// Slot is the media state of one CD LUN.
type Slot struct {
	Name       string
	ISOPath    string // cooked 2048-byte image; empty means no medium
	Generation uint64
	Loaded     bool
}

// Server is an iSCSI CD-ROM target.
type Server struct {
	Listen     string
	TargetIQN  string // prefix, default iqn.2026-12.productions.crazyp.landisc
	EjectDelay time.Duration
	Log        *slog.Logger
	Slots      func() []Slot

	mu   sync.Mutex
	gens map[string]uint64
	seen map[string]map[string]uint64 // connection -> slot -> generation
	gaps map[string]*gapState
}

type gapState struct {
	gen   uint64
	until time.Time
	timer *time.Timer
	known bool
}

func (s *Server) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

func (s *Server) prefix() string {
	if s.TargetIQN != "" {
		return s.TargetIQN
	}
	return "iqn.2026-12.productions.crazyp.landisc"
}

// ListenAndServe runs until ctx is cancelled.
func (s *Server) ListenAndServe(ctx context.Context, addr string) error {
	if addr == "" {
		addr = s.Listen
	}
	if addr == "" {
		addr = ":3260"
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	s.log().Info("iscsi listening", "addr", ln.Addr().String())
	go func() {
		<-ctx.Done()
		s.stopGaps()
		ln.Close()
	}()
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go s.serveConn(c)
	}
}

type conn struct {
	s         *Server
	c         net.Conn
	r         *bufio.Reader
	id        string
	discovery bool
	target    string
	slot      string
	pendingUA bool
	statSN    uint32
	maxRecv   int
}

func (s *Server) serveConn(nc net.Conn) {
	defer nc.Close()
	cn := &conn{s: s, c: nc, r: bufio.NewReader(nc), id: nc.RemoteAddr().String(), maxRecv: 262144}
	for {
		h := make([]byte, 48)
		if _, err := io.ReadFull(cn.r, h); err != nil {
			return
		}
		dlen := int(h[5])<<16 | int(h[6])<<8 | int(h[7])
		pad := (4 - dlen%4) % 4
		data := make([]byte, dlen+pad)
		if dlen+pad > 0 {
			if _, err := io.ReadFull(cn.r, data); err != nil {
				return
			}
		}
		data = data[:dlen]
		op := h[0] & 0x3f
		switch op {
		case opLoginReq:
			if err := cn.login(h, data); err != nil {
				return
			}
		case opTextReq:
			if err := cn.text(h, data); err != nil {
				return
			}
		case opSCSICmd:
			if err := cn.scsi(h, data); err != nil {
				return
			}
		case opNopOut:
			if err := cn.nop(h); err != nil {
				return
			}
		case opLogout:
			_ = cn.logout(h)
			return
		default:
			cn.s.log().Debug("iscsi unsupported opcode", "op", op)
			return
		}
	}
}

func pad4(b []byte) []byte {
	if n := len(b) % 4; n != 0 {
		b = append(b, make([]byte, 4-n)...)
	}
	return b
}

func (cn *conn) writePDU(h []byte, data []byte) error {
	binary.BigEndian.PutUint32(cn.headerSN(h), cn.statSN)
	cn.statSN++
	dlen := len(data)
	h[5] = byte(dlen >> 16)
	h[6] = byte(dlen >> 8)
	h[7] = byte(dlen)
	_, err := cn.c.Write(append(h, pad4(append([]byte(nil), data...))...))
	return err
}

func (cn *conn) headerSN(h []byte) []byte { return h[24:28] }

func parseText(data []byte) map[string]string {
	out := map[string]string{}
	for _, kv := range strings.Split(string(data), "\x00") {
		k, v, ok := strings.Cut(kv, "=")
		if ok {
			out[k] = v
		}
	}
	return out
}

func encodeText(pairs ...string) []byte {
	var b []byte
	for _, p := range pairs {
		b = append(b, p...)
		b = append(b, 0)
	}
	return b
}

func (cn *conn) login(h, data []byte) error {
	keys := parseText(data)
	if keys["SessionType"] == "Discovery" {
		cn.discovery = true
	}
	if t := keys["TargetName"]; t != "" {
		cn.target = t
		cn.slot = slotFromIQN(t, cn.s.prefix())
	}
	resp := make([]byte, 48)
	resp[0] = opLoginResp
	resp[1] = 0x80 | (h[1] & 0x0c) | ((h[1] & 0x0c) >> 2) // transit to full feature; keep CSG as NSG roughly
	// Set current stage = login operational (1) or security (0). Use full feature 3.
	resp[1] = 0x80 | (3 << 2) | 3
	copy(resp[8:14], h[8:14])                                                    // ISID
	binary.BigEndian.PutUint16(resp[14:16], 1)                                   // TSIH
	copy(resp[16:20], h[16:20])                                                  // initiator task tag
	binary.BigEndian.PutUint32(resp[28:32], binary.BigEndian.Uint32(h[24:28])+1) // exp cmd sn
	binary.BigEndian.PutUint32(resp[32:36], binary.BigEndian.Uint32(h[24:28])+1)
	body := encodeText(
		"TargetPortalGroupTag=1",
		"AuthMethod=None",
		"HeaderDigest=None",
		"DataDigest=None",
		"MaxConnections=1",
		"InitialR2T=Yes",
		"ImmediateData=Yes",
		"MaxBurstLength=262144",
		"FirstBurstLength=65536",
		"DefaultTime2Wait=2",
		"DefaultTime2Retain=0",
		"MaxOutstandingR2T=1",
		"DataPDUInOrder=Yes",
		"DataSequenceInOrder=Yes",
		"ErrorRecoveryLevel=0",
	)
	return cn.writePDU(resp, body)
}

func slotFromIQN(target, prefix string) string {
	target = strings.ToLower(target)
	prefix = strings.ToLower(prefix)
	if i := strings.LastIndex(target, ":"); i >= 0 {
		return target[i+1:]
	}
	return strings.TrimPrefix(target, prefix)
}

func (cn *conn) text(h, data []byte) error {
	keys := parseText(data)
	var body []byte
	if strings.EqualFold(keys["SendTargets"], "All") || keys["SendTargets"] != "" {
		var pairs []string
		for _, sl := range cn.s.Slots() {
			pairs = append(pairs, "TargetName="+cn.s.prefix()+":"+sl.Name)
			host, _, _ := net.SplitHostPort(cn.c.LocalAddr().String())
			if host == "" || host == "::" {
				host = "127.0.0.1"
			}
			_, port, _ := net.SplitHostPort(cn.c.LocalAddr().String())
			pairs = append(pairs, fmt.Sprintf("TargetAddress=%s:%s,1", host, port))
		}
		body = encodeText(pairs...)
	}
	resp := make([]byte, 48)
	resp[0] = opTextResp
	resp[1] = 0x80
	copy(resp[16:20], h[16:20])
	binary.BigEndian.PutUint32(resp[28:32], binary.BigEndian.Uint32(h[24:28])+1)
	binary.BigEndian.PutUint32(resp[32:36], binary.BigEndian.Uint32(h[24:28])+1)
	return cn.writePDU(resp, body)
}

func (cn *conn) nop(h []byte) error {
	resp := make([]byte, 48)
	resp[0] = opNopIn
	resp[1] = 0x80
	copy(resp[16:20], h[16:20])
	binary.BigEndian.PutUint32(resp[20:24], 0xffffffff)
	return cn.writePDU(resp, nil)
}

func (cn *conn) logout(h []byte) error {
	resp := make([]byte, 48)
	resp[0] = opLogoutResp
	resp[1] = 0x80
	copy(resp[16:20], h[16:20])
	return cn.writePDU(resp, nil)
}

func (cn *conn) current() (Slot, bool) {
	for _, sl := range cn.s.Slots() {
		if strings.EqualFold(sl.Name, cn.slot) {
			cn.s.noteGeneration(sl)
			return sl, true
		}
	}
	return Slot{}, false
}

func (s *Server) noteGeneration(sl Slot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gaps == nil {
		s.gaps = map[string]*gapState{}
	}
	g := s.gaps[sl.Name]
	if g == nil {
		s.gaps[sl.Name] = &gapState{gen: sl.Generation, known: true}
		return
	}
	if g.gen == sl.Generation {
		return
	}
	if g.timer != nil {
		g.timer.Stop()
		g.timer = nil
	}
	g.gen = sl.Generation
	if s.EjectDelay > 0 {
		g.until = time.Now().Add(s.EjectDelay)
		name := sl.Name
		g.timer = time.AfterFunc(s.EjectDelay, func() {
			s.mu.Lock()
			if cur := s.gaps[name]; cur != nil && cur.gen == sl.Generation {
				cur.timer = nil
			}
			s.mu.Unlock()
		})
	} else {
		g.until = time.Time{}
	}
}

func (s *Server) inGap(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.gaps[name]
	if g == nil || g.until.IsZero() {
		return false
	}
	if time.Now().Before(g.until) {
		return true
	}
	g.until = time.Time{}
	return false
}

func (s *Server) stopGaps() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, g := range s.gaps {
		if g.timer != nil {
			g.timer.Stop()
			g.timer = nil
		}
	}
}

func (cn *conn) scsi(h, data []byte) error {
	cdb := h[32:48]
	itt := binary.BigEndian.Uint32(h[16:20])
	var lunChanged bool
	if cdb[0] == 0x12 {
		lunChanged = cn.peekMediaChanged()
	} else {
		lunChanged = cn.mediaChanged()
	}
	switch cdb[0] {
	case 0x00: // TEST UNIT READY
		if lunChanged {
			cn.pendingUA = true
			return cn.check(itt, h, 0x06, 0x28, 0x00)
		}
		if !cn.mediumReady() {
			return cn.check(itt, h, 0x02, 0x3a, 0x00)
		}
		return cn.good(itt, h)
	case 0x03: // REQUEST SENSE
		sense := senseData(0, 0, 0)
		if lunChanged || cn.pendingUA {
			sense = senseData(0x06, 0x28, 0x00)
			cn.pendingUA = false
		} else if !cn.mediumReady() {
			sense = senseData(0x02, 0x3a, 0x00)
		}
		n := int(cdb[4])
		if n > len(sense) {
			n = len(sense)
		}
		return cn.dataIn(itt, h, sense[:n], statusGood)
	case 0x12: // INQUIRY
		_ = lunChanged
		inq := make([]byte, 36)
		inq[0] = 0x05 // CD-ROM
		inq[1] = 0x80 // removable
		inq[2] = 0x05
		inq[3] = 0x02
		inq[4] = 31
		copy(inq[8:], "LanDisc ")
		copy(inq[16:], "Virtual CD-ROM  ")
		copy(inq[32:], "0.1 ")
		n := int(cdb[4])
		if n == 0 || n > len(inq) {
			n = len(inq)
		}
		if lunChanged {
			// still answer inquiry; media change reported on TUR/read
		}
		return cn.dataIn(itt, h, inq[:n], statusGood)
	case 0x25: // READ CAPACITY (10)
		if lunChanged {
			cn.pendingUA = true
			return cn.check(itt, h, 0x06, 0x28, 0x00)
		}
		if !cn.mediumReady() {
			return cn.check(itt, h, 0x02, 0x3a, 0x00)
		}
		size := cn.mediumSize()
		blocks := size / 2048
		if blocks > 0 {
			blocks--
		}
		out := make([]byte, 8)
		binary.BigEndian.PutUint32(out[0:], uint32(blocks))
		binary.BigEndian.PutUint32(out[4:], 2048)
		return cn.dataIn(itt, h, out, statusGood)
	case 0x28, 0xa8: // READ (10), READ (12)
		if lunChanged {
			cn.pendingUA = true
			return cn.check(itt, h, 0x06, 0x28, 0x00)
		}
		if !cn.mediumReady() {
			return cn.check(itt, h, 0x02, 0x3a, 0x00)
		}
		var lba, nblk uint32
		if cdb[0] == 0x28 {
			lba = binary.BigEndian.Uint32(cdb[2:6])
			nblk = uint32(binary.BigEndian.Uint16(cdb[7:9]))
		} else {
			lba = binary.BigEndian.Uint32(cdb[2:6])
			nblk = binary.BigEndian.Uint32(cdb[6:10])
		}
		buf := make([]byte, int(nblk)*2048)
		sl, _ := cn.current()
		f, err := os.Open(sl.ISOPath)
		if err != nil {
			return cn.check(itt, h, 0x02, 0x3a, 0x00)
		}
		_, err = f.ReadAt(buf, int64(lba)*2048)
		f.Close()
		if err != nil && err != io.EOF {
			return cn.check(itt, h, 0x03, 0x11, 0x00)
		}
		return cn.dataIn(itt, h, buf, statusGood)
	case 0x1a, 0x5a: // MODE SENSE
		out := []byte{0, 0, 0, 0}
		return cn.dataIn(itt, h, out, statusGood)
	case 0x1b: // START STOP UNIT
		return cn.good(itt, h)
	case 0x1e: // PREVENT ALLOW
		return cn.good(itt, h)
	default:
		return cn.check(itt, h, 0x05, 0x20, 0x00)
	}
}

func (cn *conn) mediumReady() bool {
	sl, ok := cn.current()
	if !ok || !sl.Loaded || sl.ISOPath == "" || cn.s.inGap(sl.Name) {
		return false
	}
	st, err := os.Stat(sl.ISOPath)
	return err == nil && st.Size() > 0
}

func (cn *conn) mediumSize() int64 {
	sl, ok := cn.current()
	if !ok {
		return 0
	}
	st, err := os.Stat(sl.ISOPath)
	if err != nil {
		return 0
	}
	return st.Size()
}

func (cn *conn) mediaChanged() bool {
	return cn.mediaChangedMode(true)
}

func (cn *conn) peekMediaChanged() bool {
	return cn.mediaChangedMode(false)
}

func (cn *conn) mediaChangedMode(consume bool) bool {
	sl, ok := cn.current()
	if !ok {
		return false
	}
	if cn.s.inGap(sl.Name) {
		return false
	}
	cn.s.mu.Lock()
	defer cn.s.mu.Unlock()
	if cn.s.seen == nil {
		cn.s.seen = map[string]map[string]uint64{}
	}
	m := cn.s.seen[cn.id]
	if m == nil {
		m = map[string]uint64{}
		cn.s.seen[cn.id] = m
		m[sl.Name] = sl.Generation
		return false
	}
	prev, ok := m[sl.Name]
	if consume {
		m[sl.Name] = sl.Generation
	}
	return ok && prev != sl.Generation
}

func senseData(key, asc, ascq byte) []byte {
	s := make([]byte, 18)
	s[0] = 0x70
	s[2] = key
	s[7] = 10
	s[12] = asc
	s[13] = ascq
	return s
}

func (cn *conn) good(itt uint32, req []byte) error {
	return cn.scsiResp(itt, req, statusGood, nil)
}

func (cn *conn) check(itt uint32, req []byte, key, asc, ascq byte) error {
	return cn.scsiResp(itt, req, statusCheckCond, senseData(key, asc, ascq))
}

func (cn *conn) scsiResp(itt uint32, req []byte, status byte, sense []byte) error {
	resp := make([]byte, 48)
	resp[0] = opSCSIResp
	resp[1] = 0x80
	resp[3] = status
	binary.BigEndian.PutUint32(resp[16:20], itt)
	copy(resp[28:36], req[24:28]) // placeholder overwritten by statSN
	var data []byte
	if len(sense) > 0 {
		data = make([]byte, 2+len(sense))
		binary.BigEndian.PutUint16(data[0:2], uint16(len(sense)))
		copy(data[2:], sense)
	}
	binary.BigEndian.PutUint32(resp[28:32], binary.BigEndian.Uint32(req[24:28])+1)
	binary.BigEndian.PutUint32(resp[32:36], binary.BigEndian.Uint32(req[24:28])+1)
	return cn.writePDU(resp, data)
}

func (cn *conn) dataIn(itt uint32, req []byte, data []byte, status byte) error {
	// One Data-In PDU with F and S bits, status included.
	resp := make([]byte, 48)
	resp[0] = opDataIn
	resp[1] = 0x80 | 0x01 // F | S
	resp[3] = status
	binary.BigEndian.PutUint32(resp[16:20], itt)
	binary.BigEndian.PutUint32(resp[28:32], binary.BigEndian.Uint32(req[24:28])+1)
	binary.BigEndian.PutUint32(resp[32:36], binary.BigEndian.Uint32(req[24:28])+1)
	binary.BigEndian.PutUint32(resp[36:40], 0) // data SN
	return cn.writePDU(resp, data)
}

// SlotPath returns the cooked image path for a slot directory.
func SlotPath(slotsDir, name string) string {
	return filepath.Join(slotsDir, name, "raw", "disc.iso")
}
