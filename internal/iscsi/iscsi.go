// Package iscsi is a small userspace iSCSI target that presents each LanDisc
// slot as a removable CD-ROM (SCSI peripheral device type 0x05).
//
// It speaks enough of RFC 3720 and SCSI MMC-3 for discovery and read-only CD
// access on Linux, macOS, and Windows (Microsoft iSCSI Initiator 2.08+ / cdrom.sys):
// two-stage and single-stage login, text SendTargets, REPORT LUNS, INQUIRY
// (standard + VPD 0x00/0x80/0x83), TEST UNIT READY, REQUEST SENSE, READ CAPACITY,
// READ(10)/READ(12), READ TOC/PMA/ATIP, GET CONFIGURATION, READ DISC INFORMATION,
// READ TRACK INFORMATION, GET EVENT STATUS NOTIFICATION, MODE SENSE(6)/(10),
// MECHANISM STATUS, START STOP UNIT, and PREVENT ALLOW MEDIUM REMOVAL.
// A slot swap or eject raises UNIT ATTENTION "NOT READY TO READY CHANGE,
// MEDIUM MAY HAVE CHANGED" (06/28/00).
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
	"strconv"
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

	defaultMaxRecvDataSegment = 8192
	maxRecvDataSegmentCap     = 262144
)

// Slot is the media state of one CD LUN.
type Slot struct {
	Name       string
	ISOPath    string // cooked 2048-byte image; empty means no medium
	Generation uint64
	Loaded     bool
	// SourcePath is the original library image, used to read raw 2352-byte
	// sectors when the image stores them. Image is its library name.
	SourcePath string
	Image      string
	// Loading means the slot is changing and its media must not be served.
	Loading bool
}

// Server is an iSCSI CD-ROM target.
type Server struct {
	Listen     string
	TargetIQN  string // prefix, default iqn.2026-12.productions.crazyp.landisc
	EjectDelay time.Duration
	// Advertise, if set, is the host (or host:port) returned in SendTargets
	// TargetAddress. Use it when the address the target sees on the connection
	// is not reachable by the initiator, for example QEMU user networking,
	// where the connection arrives from 127.0.0.1.
	Advertise string
	// ReproduceReadErrors controls whether READ(10)/READ(12) of a raw-image
	// sector stored with a bad EDC fails with MEDIUM ERROR. nil means on.
	ReproduceReadErrors *bool
	// ReadErrorsOff lists library images (paths or file names) for which
	// read-error reproduction is turned off.
	ReadErrorsOff []string
	// Vendor, Product, Revision customize standard INQUIRY strings (8, 16, 4 ASCII chars).
	Vendor   string
	Product  string
	Revision string
	// Profile forces an MMC profile ("cd", "dvd", "bd", "hddvd", or ""/"auto").
	Profile string
	// ProfileOverrides maps library paths or file names to an MMC profile.
	ProfileOverrides map[string]string

	// CD audio playback emulation state, one per slot.
	audioMu     sync.Mutex
	audioStates map[string]*audioState
	clock       func() time.Time // test hook; nil means time.Now
	Log         *slog.Logger
	Slots       func() []Slot

	mu       sync.Mutex
	gens     map[string]uint64
	media    mediaTracker // initiator, slot and LUN; survives disconnects
	gaps     map[string]*gapState
	raw      rawState
	recovery recoveryState
	profiles profileState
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
	s             *Server
	c             net.Conn
	r             *bufio.Reader
	id            string
	initiator     string
	discovery     bool
	target        string
	slot          string
	pendingUA     bool
	statSN        uint32
	expCmdSN      uint32
	cmdSNInit     bool
	maxRecv       int
	position      discPosition
	readSpeedKB   uint16
	reportedMedia *mediaKey // UA consumed by the current command
}

func (s *Server) serveConn(nc net.Conn) {
	defer nc.Close()
	cn := &conn{
		s:       s,
		c:       nc,
		r:       bufio.NewReader(nc),
		id:      nc.RemoteAddr().String(),
		maxRecv: defaultMaxRecvDataSegment,
	}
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
		cn.noteCmdSN(h)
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

func (cn *conn) noteCmdSN(h []byte) {
	cmdSN := binary.BigEndian.Uint32(h[24:28])
	immediate := (h[0] & 0x40) != 0
	if !cn.cmdSNInit {
		cn.cmdSNInit = true
		cn.expCmdSN = cmdSN
		if !immediate {
			cn.expCmdSN++
		}
		return
	}
	if !immediate {
		cn.expCmdSN = cmdSN + 1
	}
}

func pad4(b []byte) []byte {
	if n := len(b) % 4; n != 0 {
		b = append(b, make([]byte, 4-n)...)
	}
	return b
}

func (cn *conn) writePDU(h []byte, data []byte) error {
	return cn.writePDUAdvStat(h, data, true)
}

func (cn *conn) writePDUAdvStat(h []byte, data []byte, advStatSN bool) error {
	if advStatSN {
		binary.BigEndian.PutUint32(h[24:28], cn.statSN)
		cn.statSN++
	}
	binary.BigEndian.PutUint32(h[28:32], cn.expCmdSN)
	binary.BigEndian.PutUint32(h[32:36], cn.expCmdSN+16)
	dlen := len(data)
	h[5] = byte(dlen >> 16)
	h[6] = byte(dlen >> 8)
	h[7] = byte(dlen)
	_, err := cn.c.Write(append(h, pad4(append([]byte(nil), data...))...))
	return err
}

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
	if v := keys["InitiatorName"]; v != "" {
		cn.initiator = strings.ToLower(v)
	}
	if t := keys["TargetName"]; t != "" {
		cn.target = t
		cn.slot = slotFromIQN(t, cn.s.prefix())
	}
	if v := keys["MaxRecvDataSegmentLength"]; v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 512 {
			if n > maxRecvDataSegmentCap {
				n = maxRecvDataSegmentCap
			}
			cn.maxRecv = n
		}
	}

	reqT := (h[1] & 0x80) != 0
	csg := (h[1] >> 2) & 0x03
	nsg := h[1] & 0x03

	resp := make([]byte, 48)
	resp[0] = opLoginResp
	copy(resp[8:14], h[8:14])   // ISID
	copy(resp[16:20], h[16:20]) // initiator task tag

	var pairs []string
	switch {
	case reqT && csg == 0 && nsg == 1:
		// Stage 1: SecurityNegotiation -> LoginOperationalNegotiation
		resp[1] = 0x80 | (0 << 2) | 1
		binary.BigEndian.PutUint16(resp[14:16], 0) // TSIH 0 until FullFeaturePhase
		pairs = []string{
			"TargetPortalGroupTag=1",
			"AuthMethod=None",
		}
	case reqT && nsg == 3:
		// Transition to FullFeaturePhase (handles both two-stage csg=1->3 and single-stage csg=0->3)
		resp[1] = 0x80 | (csg << 2) | 3
		binary.BigEndian.PutUint16(resp[14:16], 1) // TSIH
		pairs = append(pairs, "TargetPortalGroupTag=1")
		if csg == 0 {
			pairs = append(pairs, "AuthMethod=None")
		}
		pairs = append(pairs,
			"HeaderDigest=None",
			"DataDigest=None",
			fmt.Sprintf("MaxRecvDataSegmentLength=%d", maxRecvDataSegmentCap),
			"DefaultTime2Wait=2",
			"DefaultTime2Retain=0",
			"ErrorRecoveryLevel=0",
		)
		if !cn.discovery {
			pairs = append(pairs,
				"MaxConnections=1",
				"InitialR2T=Yes",
				"ImmediateData=Yes",
				"MaxBurstLength=262144",
				"FirstBurstLength=65536",
				"MaxOutstandingR2T=1",
				"DataPDUInOrder=Yes",
				"DataSequenceInOrder=Yes",
			)
		}
	default:
		// Stay in current stage
		resp[1] = csg << 2
		binary.BigEndian.PutUint16(resp[14:16], 0)
		pairs = []string{"TargetPortalGroupTag=1"}
		if csg == 0 {
			pairs = append(pairs, "AuthMethod=None")
		}
	}

	return cn.writePDU(resp, encodeText(pairs...))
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
		host, port, _ := net.SplitHostPort(cn.c.LocalAddr().String())
		if host == "" || host == "::" {
			host = "127.0.0.1"
		}
		if adv := strings.TrimSpace(cn.s.Advertise); adv != "" {
			if ah, ap, err := net.SplitHostPort(adv); err == nil {
				host, port = ah, ap
			} else {
				host = adv
			}
		}
		for _, sl := range cn.s.Slots() {
			pairs = append(pairs, "TargetName="+cn.s.prefix()+":"+sl.Name)
			pairs = append(pairs, fmt.Sprintf("TargetAddress=%s:%s,1", host, port))
		}
		body = encodeText(pairs...)
	}
	resp := make([]byte, 48)
	resp[0] = opTextResp
	resp[1] = 0x80
	copy(resp[16:20], h[16:20])
	binary.BigEndian.PutUint32(resp[20:24], 0xffffffff) // TTT = reserved (final response)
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
			if !sl.Loading {
				cn.s.noteGeneration(sl)
			}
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

func clampAlloc(buf []byte, allocLen int) []byte {
	if allocLen < len(buf) {
		return buf[:allocLen]
	}
	return buf
}

func lbaToMSF(lba uint32) [4]byte {
	frames := lba + 150
	m := frames / (75 * 60)
	if m > 255 {
		m = 255
	}
	s := (frames / 75) % 60
	f := frames % 75
	return [4]byte{0, byte(m), byte(s), byte(f)}
}

func putTrackAddr(dst []byte, lba uint32, msf bool) {
	if msf {
		m := lbaToMSF(lba)
		copy(dst, m[:])
		return
	}
	binary.BigEndian.PutUint32(dst, lba)
}

func (cn *conn) mediumBlocks64() uint64 {
	size := cn.mediumSize()
	if size <= 0 {
		return 0
	}
	return uint64((size + 2047) / 2048)
}

func (cn *conn) mediumBlocks() uint32 {
	b := cn.mediumBlocks64()
	if b > 0xffffffff {
		return 0xffffffff
	}
	return uint32(b)
}

func (cn *conn) scsi(h, data []byte) error {
	cdb := h[32:48]
	itt := binary.BigEndian.Uint32(h[16:20])
	lun := binary.BigEndian.Uint64(h[8:16])

	// Handle non-zero LUNs cleanly per SPC-3 so initiators don't create ghost drives.
	if lun != 0 {
		switch cdb[0] {
		case 0x12: // INQUIRY
			inq := make([]byte, 36)
			inq[0] = 0x7f // peripheral qualifier 3 (not supported), device type 0x1f
			inq[2] = 0x05
			inq[3] = 0x02
			inq[4] = 31
			n := int(cdb[4])
			if n == 0 || n > len(inq) {
				n = len(inq)
			}
			return cn.dataIn(itt, h, inq[:n], statusGood)
		case 0xa0: // REPORT LUNS
			return cn.handleReportLuns(itt, h, cdb)
		case 0x03: // REQUEST SENSE
			sense := senseData(0x05, 0x25, 0x00)
			return cn.dataIn(itt, h, clampAlloc(sense, int(cdb[4])), statusGood)
		default:
			return cn.check(itt, h, 0x05, 0x25, 0x00)
		}
	}

	cn.reportedMedia = nil
	defer func() { cn.reportedMedia = nil }()
	if sl, ok := cn.current(); ok && sl.Loading {
		switch cdb[0] {
		case 0x12: // INQUIRY
			return cn.handleInquiry(itt, h, cdb)
		case 0xa0: // REPORT LUNS
			return cn.handleReportLuns(itt, h, cdb)
		case 0x46: // GET CONFIGURATION
			return cn.handleGetConfiguration(itt, h, cdb)
		case 0x4a: // GET EVENT STATUS NOTIFICATION
			return cn.handleGESN(itt, h, cdb)
		case 0x03: // REQUEST SENSE
			return cn.dataIn(itt, h, clampAlloc(senseData(0x02, 0x04, 0x01), int(cdb[4])), statusGood)
		default:
			// Keep pending media-change notifications until the load ends.
			return cn.check(itt, h, 0x02, 0x04, 0x01)
		}
	}

	// Only commands that deliver a UNIT ATTENTION consume it. Other commands,
	// such as INQUIRY and GESN, leave it pending for the next media command.
	var lunChanged bool
	if reportsMediaChange(cdb) {
		lunChanged = cn.mediaChanged()
	} else {
		lunChanged = cn.peekMediaChanged()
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
		return cn.dataIn(itt, h, clampAlloc(sense, int(cdb[4])), statusGood)

	case 0x12: // INQUIRY
		return cn.handleInquiry(itt, h, cdb)

	case 0xa0: // REPORT LUNS
		return cn.handleReportLuns(itt, h, cdb)

	case 0x25: // READ CAPACITY (10)
		if lunChanged {
			cn.pendingUA = true
			return cn.check(itt, h, 0x06, 0x28, 0x00)
		}
		if !cn.mediumReady() {
			return cn.check(itt, h, 0x02, 0x3a, 0x00)
		}
		blocks := cn.mediumBlocks()
		if blocks > 0 {
			blocks--
		}
		out := make([]byte, 8)
		binary.BigEndian.PutUint32(out[0:], blocks)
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
		if nblk == 0 {
			return cn.good(itt, h)
		}
		blocks := cn.mediumBlocks()
		if uint64(lba)+uint64(nblk) > uint64(blocks) {
			// LOGICAL BLOCK ADDRESS OUT OF RANGE
			return cn.check(itt, h, 0x05, 0x21, 0x00)
		}
		cn.setPosition(int64(lba) + int64(nblk) - 1)
		// Audio sectors have no 2048-byte user data. A real drive refuses
		// READ(10)/READ(12) there with ILLEGAL MODE FOR THIS TRACK.
		for b := int64(lba); b < int64(lba)+int64(nblk); b++ {
			if cn.audioSector(b) {
				return cn.check(itt, h, 0x05, 0x64, 0x00)
			}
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
		// Raw images: a sector stored with a bad EDC is unreadable on a real
		// drive. Report MEDIUM ERROR / UNRECOVERED READ ERROR / L-EC
		// UNCORRECTABLE ERROR with the first bad LBA.
		if e, d := cn.rawDisc(); d != nil && cn.reproduceErrors(e) {
			if bad := d.FirstBad(int64(lba), int64(nblk)); bad >= 0 {
				mode := cn.recovery()[2]
				if mode&recoveryRC == 0 {
					cn.setPosition(bad)
				}
				end := (bad - int64(lba)) * 2048
				switch {
				case mode&recoveryRC != 0:
					end = int64(len(buf))
				case mode&recoveryTB != 0:
					end += 2048
				}
				return cn.mediaError(itt, h, buf[:end], bad)
			}
		}
		return cn.dataIn(itt, h, buf, statusGood)

	case 0xbe, 0xb9: // READ CD, READ CD MSF
		if lunChanged {
			cn.pendingUA = true
			return cn.check(itt, h, 0x06, 0x28, 0x00)
		}
		if !cn.mediumReady() {
			return cn.check(itt, h, 0x02, 0x3a, 0x00)
		}
		return cn.handleReadCD(itt, h, cdb)

	case 0x42: // READ SUB-CHANNEL
		if lunChanged {
			cn.pendingUA = true
			return cn.check(itt, h, 0x06, 0x28, 0x00)
		}
		if !cn.mediumReady() {
			return cn.check(itt, h, 0x02, 0x3a, 0x00)
		}
		return cn.handleReadSubChannel(itt, h, cdb)

	case 0x43: // READ TOC/PMA/ATIP
		if lunChanged {
			cn.pendingUA = true
			return cn.check(itt, h, 0x06, 0x28, 0x00)
		}
		if !cn.mediumReady() {
			return cn.check(itt, h, 0x02, 0x3a, 0x00)
		}
		return cn.handleReadTOC(itt, h, cdb)

	case 0x46: // GET CONFIGURATION
		return cn.handleGetConfiguration(itt, h, cdb)

	case 0x51: // READ DISC INFORMATION
		if lunChanged {
			cn.pendingUA = true
			return cn.check(itt, h, 0x06, 0x28, 0x00)
		}
		if !cn.mediumReady() {
			return cn.check(itt, h, 0x02, 0x3a, 0x00)
		}
		return cn.handleReadDiscInfo(itt, h, cdb)

	case 0x52: // READ TRACK INFORMATION
		if lunChanged {
			cn.pendingUA = true
			return cn.check(itt, h, 0x06, 0x28, 0x00)
		}
		if !cn.mediumReady() {
			return cn.check(itt, h, 0x02, 0x3a, 0x00)
		}
		return cn.handleReadTrackInfo(itt, h, cdb)

	case 0x4a: // GET EVENT STATUS NOTIFICATION
		return cn.handleGESN(itt, h, cdb)

	case 0x1a, 0x5a: // MODE SENSE (6), MODE SENSE (10)
		return cn.handleModeSense(itt, h, cdb)

	case 0x15, 0x55: // MODE SELECT (6), MODE SELECT (10)
		return cn.handleModeSelect(itt, h, cdb, data)

	case 0x9e: // SERVICE ACTION IN (16) -> READ CAPACITY (16)
		if cdb[1]&0x1f != 0x10 {
			return cn.check(itt, h, 0x05, 0x24, 0x00)
		}
		if lunChanged {
			cn.pendingUA = true
			return cn.check(itt, h, 0x06, 0x28, 0x00)
		}
		if !cn.mediumReady() {
			return cn.check(itt, h, 0x02, 0x3a, 0x00)
		}
		blocks := cn.mediumBlocks64()
		if blocks > 0 {
			blocks--
		}
		allocLen := int(binary.BigEndian.Uint32(cdb[10:14]))
		out := make([]byte, 32)
		binary.BigEndian.PutUint64(out[0:8], blocks)
		binary.BigEndian.PutUint32(out[8:12], 2048)
		return cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)

	case 0xa3: // SEND KEY (CSS/AACS/CPRM authentication not supported)
		return cn.check(itt, h, 0x05, 0x20, 0x00)

	case 0xa4: // REPORT KEY (RPC state format 0x08 only)
		if lunChanged {
			cn.pendingUA = true
			return cn.check(itt, h, 0x06, 0x28, 0x00)
		}
		return cn.handleReportKey(itt, h, cdb)

	case 0xac: // GET PERFORMANCE
		return cn.handleGetPerformance(itt, h, cdb)

	case 0xad: // READ DISC STRUCTURE
		if lunChanged {
			cn.pendingUA = true
			return cn.check(itt, h, 0x06, 0x28, 0x00)
		}
		if !cn.mediumReady() {
			return cn.check(itt, h, 0x02, 0x3a, 0x00)
		}
		return cn.handleReadDiscStructure(itt, h, cdb)

	case 0xbb: // SET CD SPEED
		return cn.handleSetCDSpeed(itt, h, cdb)

	case 0xbd: // MECHANISM STATUS
		allocLen := int(binary.BigEndian.Uint16(cdb[8:10]))
		out := make([]byte, 8)
		return cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)

	case 0x45, 0x47, 0xa5: // PLAY AUDIO (10), PLAY AUDIO MSF, PLAY AUDIO (12)
		return cn.handlePlayAudio(itt, h, cdb, lunChanged)

	case 0x48: // PLAY AUDIO TRACK INDEX
		return cn.handlePlayTrackIndex(itt, h, cdb, lunChanged)

	case 0x4b: // PAUSE/RESUME
		return cn.handlePauseResume(itt, h, cdb, lunChanged)

	case 0xba: // SCAN
		return cn.handleScan(itt, h, cdb, lunChanged)

	case 0x4e: // STOP PLAY/SCAN
		if ok, err := cn.audioReady(itt, h, lunChanged); !ok {
			return err
		}
		cn.stopAudio()
		return cn.good(itt, h)

	case 0x1b, 0x1e, 0x35: // START STOP UNIT, PREVENT ALLOW, SYNCHRONIZE CACHE
		if cdb[0] == 0x1b {
			cn.stopAudio()
		}
		return cn.good(itt, h)

	default:
		cn.s.log().Info("iscsi unsupported scsi opcode", "opcode", fmt.Sprintf("0x%02x", cdb[0]), "slot", cn.slot)
		return cn.check(itt, h, 0x05, 0x20, 0x00)
	}
}

func (cn *conn) handleInquiry(itt uint32, h, cdb []byte) error {
	evpd := (cdb[1] & 0x01) != 0
	page := cdb[2]
	allocLen := int(binary.BigEndian.Uint16(cdb[3:5]))
	if allocLen == 0 {
		allocLen = 36
	}
	if !evpd {
		if page != 0 {
			return cn.check(itt, h, 0x05, 0x24, 0x00)
		}
		inq := make([]byte, 36)
		inq[0] = 0x05 // CD-ROM / MMC
		inq[1] = 0x80 // RMB=1 removable
		inq[2] = 0x05 // SPC-3
		inq[3] = 0x02 // response data format 2
		inq[4] = 31
		putASCIIField(inq[8:16], cn.s.Vendor, "LanDisc ")
		putASCIIField(inq[16:32], cn.s.Product, "Virtual CD-ROM  ")
		putASCIIField(inq[32:36], cn.s.Revision, "0.4 ")
		return cn.dataIn(itt, h, clampAlloc(inq, allocLen), statusGood)
	}

	switch page {
	case 0x00: // Supported VPD Pages
		out := []byte{0x05, 0x00, 0x00, 0x03, 0x00, 0x80, 0x83}
		return cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)
	case 0x80: // Unit Serial Number
		serial := "LANDISC-" + strings.ToUpper(cn.slot)
		if cn.slot == "" {
			serial = "LANDISC-0"
		}
		out := make([]byte, 4+len(serial))
		out[0] = 0x05
		out[1] = 0x80
		out[3] = byte(len(serial))
		copy(out[4:], serial)
		return cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)
	case 0x83: // Device Identification
		// Designator 1: T10 Vendor ID based (ASCII)
		id := fmt.Sprintf("LanDisc %s", cn.slot)
		desc := make([]byte, 4+len(id))
		desc[0] = 0x02 // ASCII
		desc[1] = 0x01 // T10 vendor ID based
		desc[3] = byte(len(id))
		copy(desc[4:], id)
		out := make([]byte, 4+len(desc))
		out[0] = 0x05
		out[1] = 0x83
		binary.BigEndian.PutUint16(out[2:4], uint16(len(desc)))
		copy(out[4:], desc)
		return cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)
	default:
		return cn.check(itt, h, 0x05, 0x24, 0x00)
	}
}

func (cn *conn) handleReportLuns(itt uint32, h, cdb []byte) error {
	allocLen := int(binary.BigEndian.Uint32(cdb[6:10]))
	out := make([]byte, 16)
	binary.BigEndian.PutUint32(out[0:4], 8) // 1 LUN * 8 bytes
	// out[8:16] = 0 (LUN 0)
	return cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)
}

func (cn *conn) handleReadTOC(itt uint32, h, cdb []byte) error {
	msf := (cdb[1] & 0x02) != 0
	format := cdb[2] & 0x0f
	if format == 0 && (cdb[9]>>6) != 0 {
		format = cdb[9] >> 6
	}
	startTrack := cdb[6]
	allocLen := int(binary.BigEndian.Uint16(cdb[7:9]))
	blocks := cn.mediumBlocks()

	if done, err := cn.rawTOC(itt, h, cdb); done {
		return err
	}

	switch format {
	case 0x00: // Formatted TOC
		if startTrack > 1 && startTrack != 0xaa {
			return cn.check(itt, h, 0x05, 0x24, 0x00)
		}
		var out []byte
		if startTrack <= 1 {
			out = make([]byte, 4+16)
			binary.BigEndian.PutUint16(out[0:2], 18)
			out[2] = 1 // first track
			out[3] = 1 // last track
			// Track 1 descriptor (data track: ADR=1, CONTROL=4)
			out[5] = 0x14
			out[6] = 0x01
			putTrackAddr(out[8:12], 0, msf)
			// Lead-out descriptor (track 0xAA)
			out[13] = 0x14
			out[14] = 0xaa
			putTrackAddr(out[16:20], blocks, msf)
		} else {
			out = make([]byte, 4+8)
			binary.BigEndian.PutUint16(out[0:2], 10)
			out[2] = 1
			out[3] = 1
			out[5] = 0x14
			out[6] = 0xaa
			putTrackAddr(out[8:12], blocks, msf)
		}
		return cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)

	case 0x01: // Multi-session Information
		out := make([]byte, 12)
		binary.BigEndian.PutUint16(out[0:2], 10)
		out[2] = 1 // first complete session
		out[3] = 1 // last complete session
		out[5] = 0x14
		out[6] = 0x01
		putTrackAddr(out[8:12], 0, msf)
		return cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)

	case 0x02: // Raw Full TOC (always MSF per MMC-3)
		lo := lbaToMSF(blocks)
		out := make([]byte, 4+4*11)
		binary.BigEndian.PutUint16(out[0:2], uint16(len(out)-2))
		out[2] = 1 // first session
		out[3] = 1 // last session
		// A0: first track = 1, disc type = 0x00 (CD-ROM)
		copy(out[4:15], []byte{1, 0x14, 0, 0xa0, 0, 0, 0, 0, 1, 0x00, 0})
		// A1: last track = 1
		copy(out[15:26], []byte{1, 0x14, 0, 0xa1, 0, 0, 0, 0, 1, 0, 0})
		// A2: lead-out MSF
		copy(out[26:37], []byte{1, 0x14, 0, 0xa2, 0, 0, 0, 0, lo[1], lo[2], lo[3]})
		// Track 1: MSF 00:02:00
		copy(out[37:48], []byte{1, 0x14, 0, 0x01, 0, 0, 0, 0, 0, 2, 0})
		return cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)

	case 0x05: // CD-TEXT (served verbatim only when recorded in the image)
		if _, d := cn.rawDisc(); d != nil {
			if cdt := d.CDText(); len(cdt) > 0 {
				out := make([]byte, 4+len(cdt))
				binary.BigEndian.PutUint16(out[0:2], uint16(len(cdt)+2))
				copy(out[4:], cdt)
				return cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)
			}
		}
		return cn.check(itt, h, 0x05, 0x24, 0x00)

	default:
		return cn.check(itt, h, 0x05, 0x24, 0x00)
	}
}

func putASCIIField(dst []byte, val, fallback string) {
	s := val
	if s == "" {
		s = fallback
	}
	for i := range dst {
		if i < len(s) {
			dst[i] = s[i]
		} else {
			dst[i] = ' '
		}
	}
}

func (cn *conn) handleGetConfiguration(itt uint32, h, cdb []byte) error {
	rt := cdb[1] & 0x03
	startFeature := binary.BigEndian.Uint16(cdb[2:4])
	allocLen := int(binary.BigEndian.Uint16(cdb[7:9]))
	ready := cn.mediumReady()

	type feature struct {
		code    uint16
		current bool
		data    []byte
	}
	prof := cn.activeProfile()
	curBit := byte(0)
	if ready {
		curBit = 0x01
	}
	profCur := func(p uint16) byte {
		if ready && prof == p {
			return 0x01
		}
		return 0x00
	}
	profileList := []byte{
		0x00, 0x00, 0x03, 0x10, // Feature 0x0000, Persistent+Current, 4 profiles * 4B = 16B
		0x00, 0x08, profCur(ProfileCD), 0x00, // CD-ROM
		0x00, 0x10, profCur(ProfileDVD), 0x00, // DVD-ROM
		0x00, 0x40, profCur(ProfileBD), 0x00, // BD-ROM
		0x00, 0x50, profCur(ProfileHDDVD), 0x00, // HD DVD-ROM
	}
	cdReadFeature := []byte{0x00, 0x1e, profCur(ProfileCD), 0x04, 0x00, 0x00, 0x00, 0x00}
	if _, d := cn.rawDisc(); d != nil && d.HasC2() {
		cdReadFeature[4] |= 0x02 // C2 Flags, only when a stored C2 file exists
	}
	dvdReadFeature := []byte{0x00, 0x1f, profCur(ProfileDVD), 0x04, 0x01, 0x00, 0x00, 0x00} // Multi110=1
	bdReadFeature := []byte{0x00, 0x40, profCur(ProfileBD), 0x1c, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}
	hddvdReadFeature := []byte{0x00, 0x50, profCur(ProfileHDDVD), 0x04, 0x00, 0x00, 0x00, 0x00}

	features := []feature{
		{
			code:    0x0000, // Profile List
			current: true,
			data:    profileList,
		},
		{
			code:    0x0001, // Core
			current: true,
			data:    []byte{0x00, 0x01, 0x03, 0x08, 0x00, 0x00, 0x00, 0x01, 0x01, 0x00, 0x00, 0x00},
		},
		{
			code:    0x0002, // Morphing
			current: true,
			data:    []byte{0x00, 0x02, 0x03, 0x04, 0x00, 0x00, 0x00, 0x00},
		},
		{
			code:    0x0003, // Removable Medium (tray, eject, lock)
			current: true,
			data:    []byte{0x00, 0x03, 0x03, 0x04, 0x29, 0x00, 0x00, 0x00},
		},
		{
			code:    0x0010, // Random Readable (2048-byte blocks)
			current: ready,
			data:    []byte{0x00, 0x10, curBit, 0x08, 0x00, 0x00, 0x08, 0x00, 0x00, 0x01, 0x00, 0x00},
		},
		{
			code:    0x001e, // CD Read
			current: ready && prof == ProfileCD,
			data:    cdReadFeature,
		},
		{
			code:    0x001f, // DVD Read
			current: ready && prof == ProfileDVD,
			data:    dvdReadFeature,
		},
		{
			code:    0x0040, // BD Read
			current: ready && prof == ProfileBD,
			data:    bdReadFeature,
		},
		{
			code:    0x0050, // HD DVD Read
			current: ready && prof == ProfileHDDVD,
			data:    hddvdReadFeature,
		},
	}

	out := make([]byte, 8)
	if ready {
		binary.BigEndian.PutUint16(out[6:8], prof)
	}
	for _, f := range features {
		if f.code < startFeature {
			continue
		}
		if rt == 0x01 && !f.current {
			continue
		}
		if rt == 0x02 && f.code != startFeature {
			continue
		}
		out = append(out, f.data...)
	}
	binary.BigEndian.PutUint32(out[0:4], uint32(len(out)-4))
	return cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)
}

func (cn *conn) handleReadDiscInfo(itt uint32, h, cdb []byte) error {
	allocLen := int(binary.BigEndian.Uint16(cdb[7:9]))
	out := make([]byte, 34)
	binary.BigEndian.PutUint16(out[0:2], 32)
	out[2] = 0x0e // complete disc (2), complete last session (3 << 2)
	out[3] = 1    // first track
	out[4] = 1    // number of sessions (LSB)
	out[5] = 1    // first track in last session (LSB)
	out[6] = 1    // last track in last session (LSB)
	out[8] = 0x00 // CD-ROM disc type
	return cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)
}

func (cn *conn) handleReadTrackInfo(itt uint32, h, cdb []byte) error {
	allocLen := int(binary.BigEndian.Uint16(cdb[7:9]))
	blocks := cn.mediumBlocks()
	out := make([]byte, 36)
	binary.BigEndian.PutUint16(out[0:2], 34)
	out[2] = 1    // track 1
	out[3] = 1    // session 1
	out[5] = 0x04 // data track
	out[6] = 0x01 // mode 1
	binary.BigEndian.PutUint32(out[8:12], 0)
	binary.BigEndian.PutUint32(out[24:28], blocks)
	return cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)
}

func (cn *conn) handleGESN(itt uint32, h, cdb []byte) error {
	polled := (cdb[1] & 0x01) != 0
	if !polled {
		return cn.check(itt, h, 0x05, 0x24, 0x00)
	}
	reqClass := cdb[4]
	allocLen := int(binary.BigEndian.Uint16(cdb[7:9]))
	const supportedMediaClass = 0x10 // bit 4 = Media

	if reqClass&supportedMediaClass == 0 {
		out := []byte{0x00, 0x02, 0x80, supportedMediaClass} // NEA=1
		return cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)
	}

	changed := cn.gesnMediaChanged()
	ready := cn.mediumReady()
	var eventCode byte
	if changed {
		if ready {
			eventCode = 0x02 // New Media
		} else {
			eventCode = 0x03 // Media Removal
		}
	}
	var mediaStatus byte
	if ready {
		mediaStatus = 0x02 // Media Present
	}
	out := []byte{
		0x00, 0x06, // event data length (8 - 2)
		0x04,                // notification class 4 = Media
		supportedMediaClass, // supported event classes
		eventCode,
		mediaStatus,
		0x00, // start slot
		0x00, // end slot
	}
	return cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)
}

func (cn *conn) handleModeSense(itt uint32, h, cdb []byte) error {
	is10 := cdb[0] == 0x5a
	pageCode := cdb[2] & 0x3f
	var allocLen int
	if is10 {
		allocLen = int(binary.BigEndian.Uint16(cdb[7:9]))
	} else {
		allocLen = int(cdb[4])
	}

	medType := byte(0x70) // door closed, no disc
	if cn.mediumReady() {
		medType = 0x01 // 120mm CD-ROM data
		if cn.isDVD() {
			medType = 0x41 // 120mm DVD-ROM
		}
	}

	var pages []byte
	pc := cdb[2] >> 6 // 0 current, 1 changeable, 2 default, 3 saved
	if pc == 3 {
		return cn.check(itt, h, 0x05, 0x39, 0x00) // saving parameters not supported
	}
	recovery := cn.recovery()
	if pc == 2 {
		recovery = defaultRecoveryPage()
	} else if pc == 1 {
		recovery = recoveryPage{0x01, 0x0a, recoveryChange, 0xff}
	}
	page01 := recovery[:]
	page0d := []byte{0x0d, 0x06, 0x00, 0x05, 0x00, 0x3c, 0x00, 0x4b} // CD Device Parameters: 60 s/m, 75 f/s
	page0e := cn.audioControlPage()
	curSpeed := uint16(0x1b90) // default 40x (~7056 KB/s)
	if cn.readSpeedKB > 0 {
		curSpeed = cn.readSpeedKB
	}
	// Page 0x2A: MM Capabilities and Mechanical Status (read-only CD/DVD/BD, tray, lock, eject)
	page2a := []byte{
		0x2a, 0x18, // page code 0x2A, page length 24
		0x09, 0x00, // reads CD-R/CD-ROM (0x01) + DVD-ROM (0x08), writes nothing
		0x71, 0x00, // audio play (0x01) | mode 2 form 1 (0x10) | mode 2 form 2 (0x20) | multi-session (0x40)
		0x29, 0x00, // tray loading (1<<5) | eject (1<<3) | lock (1<<0)
		0x1b, 0x90, // max read speed ~7056 KB/s (40x)
		0x00, 0x00, // volume levels
		0x00, 0x80, // buffer size 128 KB
		byte(curSpeed >> 8), byte(curSpeed), // current read speed
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	}
	if _, d := cn.rawDisc(); d != nil {
		// Raw images: READ CD can return CD-DA sectors, and the stored
		// subchannel (when the image has one) carries R-W. C2 pointers are
		// only reported when a stored C2 file is present.
		page2a[5] |= 0x01
		if d.HasSubchannel() {
			page2a[5] |= 0x04
		}
		if d.HasC2() {
			page2a[5] |= 0x10
		}
	}

	if pc == 1 {
		for i := 2; i < len(page0d); i++ {
			page0d[i] = 0
		}
		for i := 2; i < len(page0e); i++ {
			page0e[i] = 0
		}
		for i := 2; i < len(page2a); i++ {
			page2a[i] = 0
		}
	}

	switch pageCode {
	case 0x00:
		// Header only
	case 0x01:
		pages = append(pages, page01...)
	case 0x0d:
		pages = append(pages, page0d...)
	case 0x0e:
		pages = append(pages, page0e...)
	case 0x2a:
		pages = append(pages, page2a...)
	case 0x3f:
		pages = append(pages, page01...)
		pages = append(pages, page0d...)
		pages = append(pages, page0e...)
		pages = append(pages, page2a...)
	default:
		return cn.check(itt, h, 0x05, 0x24, 0x00)
	}

	var out []byte
	if is10 {
		out = make([]byte, 8+len(pages))
		binary.BigEndian.PutUint16(out[0:2], uint16(6+len(pages)))
		out[2] = medType
		out[3] = 0x80 // WP (write protected)
		copy(out[8:], pages)
	} else {
		out = make([]byte, 4+len(pages))
		out[0] = byte(3 + len(pages))
		out[1] = medType
		out[2] = 0x80 // WP (write protected)
		copy(out[4:], pages)
	}
	return cn.dataIn(itt, h, clampAlloc(out, allocLen), statusGood)
}

func (cn *conn) mediumReady() bool {
	sl, ok := cn.current()
	if !ok || sl.Loading || !sl.Loaded || sl.ISOPath == "" || cn.s.inGap(sl.Name) {
		return false
	}
	st, err := os.Stat(sl.ISOPath)
	return err == nil && st.Size() > 0
}

// isDVD reports whether the loaded image uses a DVD, BD, or HD DVD profile.
func (cn *conn) isDVD() bool {
	p := cn.activeProfile()
	return p == ProfileDVD || p == ProfileBD || p == ProfileHDDVD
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
	// A load may have started after the initial check for this command.
	if key == 0x02 && asc == 0x3a && ascq == 0x00 {
		if sl, ok := cn.current(); ok && sl.Loading {
			asc, ascq = 0x04, 0x01
		}
	}
	err := cn.scsiResp(itt, req, statusCheckCond, senseData(key, asc, ascq))
	if err != nil && key == 0x06 && asc == 0x28 && cn.reportedMedia != nil {
		cn.restoreMediaChange(*cn.reportedMedia)
	}
	return err
}

func (cn *conn) scsiResp(itt uint32, req []byte, status byte, sense []byte) error {
	resp := make([]byte, 48)
	resp[0] = opSCSIResp
	resp[1] = 0x80
	resp[3] = status
	binary.BigEndian.PutUint32(resp[16:20], itt)
	expLen := binary.BigEndian.Uint32(req[20:24])
	if expLen > 0 && status == statusGood {
		resp[1] |= 0x02 // U (underflow)
		binary.BigEndian.PutUint32(resp[44:48], expLen)
	}
	var data []byte
	if len(sense) > 0 {
		data = make([]byte, 2+len(sense))
		binary.BigEndian.PutUint16(data[0:2], uint16(len(sense)))
		copy(data[2:], sense)
	}
	return cn.writePDU(resp, data)
}

func (cn *conn) dataIn(itt uint32, req []byte, data []byte, status byte) error {
	expLen := int(binary.BigEndian.Uint32(req[20:24]))
	var underflow, overflow uint32
	if expLen > 0 {
		if len(data) > expLen {
			overflow = uint32(len(data) - expLen)
			data = data[:expLen]
		} else if len(data) < expLen {
			underflow = uint32(expLen - len(data))
		}
	}
	if len(data) == 0 {
		return cn.scsiResp(itt, req, status, nil)
	}
	chunkSize := cn.maxRecv
	if chunkSize <= 0 {
		chunkSize = defaultMaxRecvDataSegment
	}
	var dataSN uint32
	for off := 0; off < len(data); off += chunkSize {
		end := off + chunkSize
		if end > len(data) {
			end = len(data)
		}
		last := end == len(data)
		resp := make([]byte, 48)
		resp[0] = opDataIn
		if last {
			resp[1] = 0x80 | 0x01 // F | S
			resp[3] = status
			if underflow > 0 {
				resp[1] |= 0x02
				binary.BigEndian.PutUint32(resp[44:48], underflow)
			} else if overflow > 0 {
				resp[1] |= 0x04
				binary.BigEndian.PutUint32(resp[44:48], overflow)
			}
		}
		binary.BigEndian.PutUint32(resp[16:20], itt)
		binary.BigEndian.PutUint32(resp[36:40], dataSN)
		binary.BigEndian.PutUint32(resp[40:44], uint32(off))
		if err := cn.writePDUAdvStat(resp, data[off:end], last); err != nil {
			return err
		}
		dataSN++
	}
	return nil
}

// SlotPath returns the cooked image path for a slot directory.
func SlotPath(slotsDir, name string) string {
	return filepath.Join(slotsDir, name, "raw", "disc.iso")
}
