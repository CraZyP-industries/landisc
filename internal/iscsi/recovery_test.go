package iscsi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/CraZyP-industries/landisc/internal/rawdisc"
)

func cdRead(op byte, lba, n int, flags, sub byte) []byte {
	c := make([]byte, 12)
	c[0] = op
	if op == 0xb9 {
		put := func(dst []byte, l int) {
			f := l + 150
			dst[0], dst[1], dst[2] = byte(f/(60*75)), byte((f/75)%60), byte(f%75)
		}
		put(c[3:6], lba)
		put(c[6:9], lba+n)
	} else {
		binary.BigEndian.PutUint32(c[2:6], uint32(lba))
		c[6], c[7], c[8] = byte(n>>16), byte(n>>8), byte(n)
	}
	c[9], c[10] = flags, sub
	return c
}

type cdResult struct {
	status byte
	data   []byte
	sense  []byte
}

func collectCD(t *testing.T, m *mmcClient) cdResult {
	t.Helper()
	var res cdResult
	_ = m.c.SetReadDeadline(time.Now().Add(5 * time.Second))
	defer m.c.SetReadDeadline(time.Time{})
	var sn uint32
	for {
		h, d, err := readPDU(m.r)
		if err != nil {
			t.Fatal(err)
		}
		switch h[0] & 0x3f {
		case opDataIn:
			if int(be32(h[40:44])) != len(res.data) || be32(h[36:40]) != sn {
				t.Fatalf("data-in out of order: %x", h)
			}
			sn++
			res.data = append(res.data, d...)
			if h[1]&0x01 != 0 {
				res.status = h[3]
				return res
			}
		case opSCSIResp:
			res.status = h[3]
			if len(d) >= 2 {
				res.sense = append([]byte(nil), d[2:]...)
			}
			return res
		default:
			t.Fatalf("unexpected PDU %x", h[0])
		}
	}
}

func cdCmd(m *mmcClient, cdb []byte, size int) cdResult {
	m.t.Helper()
	h := make([]byte, 48)
	h[0], h[1] = opSCSICmd, 0x80
	binary.BigEndian.PutUint32(h[20:24], uint32(size))
	m.cmdSN++
	binary.BigEndian.PutUint32(h[24:28], m.cmdSN)
	copy(h[32:], cdb)
	if err := writePDU(m.c, h, nil); err != nil {
		m.t.Fatal(err)
	}
	return collectCD(m.t, m)
}

func recoveryParams(ten bool, mode byte) []byte {
	n := 4
	if ten {
		n = 8
	}
	p := defaultRecoveryPage()
	p[2] = mode
	return append(make([]byte, n), p[:]...)
}

func sendModeParams(m *mmcClient, ten bool, params []byte, r2t bool, cdbFlags byte) cdResult {
	m.t.Helper()
	cdb := make([]byte, 16)
	if ten {
		cdb[0] = 0x55
		binary.BigEndian.PutUint16(cdb[7:9], uint16(len(params)))
	} else {
		cdb[0] = 0x15
		cdb[4] = byte(len(params))
	}
	cdb[1] = 0x10 | cdbFlags
	h := make([]byte, 48)
	h[0], h[1] = opSCSICmd, 0x80|0x20
	binary.BigEndian.PutUint32(h[16:20], 77)
	binary.BigEndian.PutUint32(h[20:24], uint32(len(params)))
	m.cmdSN++
	binary.BigEndian.PutUint32(h[24:28], m.cmdSN)
	copy(h[32:], cdb)
	immediate := params
	if r2t {
		immediate = params[:2]
	}
	if err := writePDU(m.c, h, immediate); err != nil {
		m.t.Fatal(err)
	}
	if r2t {
		_ = m.c.SetReadDeadline(time.Now().Add(5 * time.Second))
		rh, d, err := readPDU(m.r)
		_ = m.c.SetReadDeadline(time.Time{})
		if err != nil {
			m.t.Fatal(err)
		}
		if rh[0]&0x3f != opR2T {
			res := cdResult{status: rh[3]}
			if len(d) >= 2 {
				res.sense = d[2:]
			}
			return res
		}
		off := int(be32(rh[40:44]))
		if off != len(immediate) || int(be32(rh[44:48])) != len(params)-off {
			m.t.Fatalf("bad R2T %x", rh)
		}
		for i := 0; off < len(params); i++ {
			end := off + 7
			if end > len(params) {
				end = len(params)
			}
			p := make([]byte, 48)
			p[0], p[1] = opDataOut, 0
			if end == len(params) {
				p[1] = 0x80
			}
			copy(p[16:24], rh[16:24])
			binary.BigEndian.PutUint32(p[36:40], uint32(i))
			binary.BigEndian.PutUint32(p[40:44], uint32(off))
			if err := writePDU(m.c, p, params[off:end]); err != nil {
				m.t.Fatal(err)
			}
			off = end
		}
	}
	return collectCD(m.t, m)
}

func setRecovery(t *testing.T, m *mmcClient, mode byte) {
	t.Helper()
	if r := sendModeParams(m, false, recoveryParams(false, mode), false, 0); r.status != statusGood {
		t.Fatalf("MODE SELECT %02x: status %x sense %x", mode, r.status, r.sense)
	}
}

func wantCDGood(t *testing.T, r cdResult, want []byte) {
	t.Helper()
	if r.status != statusGood || !bytes.Equal(r.data, want) {
		t.Fatalf("want success with %d matching bytes; status %x, got %d bytes, sense %x", len(want), r.status, len(r.data), r.sense)
	}
}

func wantCDError(t *testing.T, r cdResult, key, asc, ascq byte) {
	t.Helper()
	if r.status != statusCheckCond || len(r.sense) < 14 ||
		r.sense[2]&15 != key || r.sense[12] != asc || r.sense[13] != ascq {
		t.Fatalf("want sense %02x/%02x/%02x; status %x sense %x data %d bytes", key, asc, ascq, r.status, r.sense, len(r.data))
	}
}

func wantMediaError(t *testing.T, r cdResult, lba int, data []byte) {
	t.Helper()
	wantCDError(t, r, 3, 0x11, 5)
	if r.sense[0]&0x80 == 0 || be32(r.sense[3:7]) != uint32(lba) {
		t.Fatalf("want error LBA %d, sense %x", lba, r.sense)
	}
	if !bytes.Equal(r.data, data) {
		t.Fatalf("LBA %d: transferred %d bytes, want %d matching bytes", lba, len(r.data), len(data))
	}
}

func joinRaw(raw [][]byte, from, to int) []byte {
	var out []byte
	for _, s := range raw[from:to] {
		out = append(out, s...)
	}
	return out
}

func TestReadCDErrorRecovery(t *testing.T) {
	rc := newRawClient(t, 32, []int{0, 5, 7}, nil)
	m := rc.mmcClient
	for _, op := range []byte{0xbe, 0xb9} {
		setRecovery(t, m, 0)
		wantCDGood(t, cdCmd(m, cdRead(op, 1, 4, 0xf8, 0), 4*2352), joinRaw(rc.raw, 1, 5))
		wantMediaError(t, cdCmd(m, cdRead(op, 0, 1, 0xf8, 0), 2352), 0, nil)
		wantMediaError(t, cdCmd(m, cdRead(op, 5, 1, 0x10, 0), 2048), 5, nil)
		wantMediaError(t, cdCmd(m, cdRead(op, 2, 8, 0xf8, 0), 8*2352), 5, joinRaw(rc.raw, 2, 5))

		setRecovery(t, m, recoveryTB)
		wantMediaError(t, cdCmd(m, cdRead(op, 2, 8, 0xf8, 0), 8*2352), 5, joinRaw(rc.raw, 2, 6))

		setRecovery(t, m, recoveryRC)
		wantMediaError(t, cdCmd(m, cdRead(op, 2, 8, 0xf8, 0), 8*2352), 5, joinRaw(rc.raw, 2, 10))
		wantCDGood(t, cdCmd(m, cdRead(op, 10, 4, 0xf8, 0), 4*2352), joinRaw(rc.raw, 10, 14))

		setRecovery(t, m, recoveryDCR)
		wantMediaError(t, cdCmd(m, cdRead(op, 5, 1, 0xf8, 0), 2352), 5, nil)
	}

	for _, op := range []byte{0x28, 0xa8} {
		c := read10(3, 6)
		if op == 0xa8 {
			c = make([]byte, 12)
			c[0] = op
			binary.BigEndian.PutUint32(c[2:6], 3)
			binary.BigEndian.PutUint32(c[6:10], 6)
		}
		for _, tc := range []struct {
			mode byte
			end  int
		}{{0, 5}, {recoveryTB, 6}, {recoveryRC, 9}} {
			setRecovery(t, m, tc.mode)
			wantMediaError(t, cdCmd(m, c, 6*2048), 5, rc.cooked[3*2048:tc.end*2048])
		}
	}

	// C2 data is still available together with the error when TB is set.
	setRecovery(t, m, recoveryTB|recoveryDCR)
	r := cdCmd(m, cdRead(0xbe, 5, 1, 0xfc, 0), 2352+296)
	want := append(append([]byte(nil), rc.raw[5]...), bytes.Repeat([]byte{0xff}, 294)...)
	want = append(want, 0x80, 0)
	wantMediaError(t, r, 5, want)
}

func TestModeSelectRecoveryPage(t *testing.T) {
	var srv *Server
	rc := newRawClient(t, 16, []int{5}, func(s *Server) { srv = s })
	m := rc.mmcClient

	sensePage := func(ten bool, pc byte) cdResult {
		if ten {
			return cdCmd(m, []byte{0x5a, 0, pc<<6 | 1, 0, 0, 0, 0, 0, 255, 0}, 255)
		}
		return cdCmd(m, []byte{0x1a, 0, pc<<6 | 1, 0, 255, 0}, 255)
	}
	for _, ten := range []bool{false, true} {
		for _, r2t := range []bool{false, true} {
			r := sendModeParams(m, ten, recoveryParams(ten, recoveryTB), r2t, 0)
			if r.status != statusGood {
				t.Fatalf("select ten=%v: %x %x", ten, r.status, r.sense)
			}
			hdr := 4
			if ten {
				hdr = 8
			}
			cur := defaultRecoveryPage()
			cur[2] = recoveryTB
			for pc, want := range []recoveryPage{cur, {1, 10, 0x37, 0xff}, defaultRecoveryPage()} {
				got := sensePage(ten, byte(pc))
				if got.status != statusGood || len(got.data) != hdr+12 || !bytes.Equal(got.data[hdr:], want[:]) {
					t.Fatalf("sense pc=%d: status %x data %x", pc, got.status, got.data)
				}
			}
			setRecovery(t, m, 0)
		}
	}
	wantCDError(t, sensePage(false, 3), 5, 0x39, 0)

	setRecovery(t, m, recoveryRC)
	for i := 0; i < 6; i++ {
		p := recoveryParams(false, recoveryTB)
		flags := byte(0)
		switch i {
		case 0:
			p[6] = 0x08 // reserved bit
		case 1:
			p[6] = recoveryDTE // DTE requires PER
		case 2:
			p[4] = 0x0e // unsupported page
		case 3:
			p = append(p, 1, 10, 0) // truncated second page; first must not apply
		case 4:
			p[3] = 7 // bad block descriptor length
		case 5:
			flags = 1 // save
		}
		r := sendModeParams(m, false, p, false, flags)
		if i == 5 {
			wantCDError(t, r, 5, 0x39, 0)
		} else {
			wantCDError(t, r, 5, 0x26, 0)
		}
		cn := &conn{s: srv, slot: "disc1"}
		if got := cn.recovery()[2]; got != recoveryRC {
			t.Fatalf("invalid request %d changed mode to %02x", i, got)
		}
	}

}

func syntheticMixedClient(t *testing.T) (*mmcClient, [][]byte) {
	t.Helper()
	dir := t.TempDir()
	mode2 := func(lba int, form2, noEDC, bad bool) []byte {
		s := rawMode1(lba, byte(lba+31))
		s[15] = 2
		sub := byte(0x08)
		if form2 {
			sub |= 0x20
		}
		copy(s[16:24], []byte{0, 0, sub, 0, 0, 0, sub, 0})
		if form2 {
			clear(s[2348:])
			if !noEDC {
				binary.LittleEndian.PutUint32(s[2348:], rawdisc.EDC(s[16:2348]))
			}
		} else {
			binary.LittleEndian.PutUint32(s[2072:], rawdisc.EDC(s[16:2072]))
		}
		if bad {
			s[300] ^= 0x5a
		}
		return s
	}
	raw := [][]byte{
		mode2(0, false, false, false),
		mode2(1, false, false, true),
		mode2(2, true, false, false),
		mode2(3, true, true, false),
		mode2(4, true, false, true),
		bytes.Repeat([]byte{0x42}, 2352),
		rawMode1(6, 9),
	}
	var img, cooked []byte
	for _, s := range raw {
		img = append(img, s...)
		cooked = append(cooked, s[16:2064]...)
	}
	src := filepath.Join(dir, "mixed.cue")
	cue := "FILE \"mixed.bin\" BINARY\n  TRACK 01 MODE2/2352\n    INDEX 01 00:00:00\n  TRACK 02 AUDIO\n    INDEX 01 00:00:05\n"
	if err := os.WriteFile(filepath.Join(dir, "mixed.bin"), img, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte(cue), 0o644); err != nil {
		t.Fatal(err)
	}
	iso := filepath.Join(dir, "disc.iso")
	if err := os.WriteFile(iso, cooked, 0o644); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	srv := &Server{Slots: func() []Slot {
		return []Slot{{Name: "disc1", ISOPath: iso, Generation: 1, Loaded: true, SourcePath: src, Image: "mixed.cue"}}
	}}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go srv.ListenAndServe(ctx, addr)
	var c net.Conn
	for i := 0; i < 100; i++ {
		if c, err = net.Dial("tcp", addr); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	m := &mmcClient{t: t, c: c, r: bufio.NewReader(c), iso: iso}
	login(t, c, m.r, "InitiatorName=iqn.mixedtest\x00SessionType=Normal\x00TargetName=iqn.2026-12.productions.crazyp.landisc:disc1\x00")
	m.cmd([]byte{0, 0, 0, 0, 0, 0}, 0)
	return m, raw
}

func TestReadCDMode2AndAudio(t *testing.T) {
	m, raw := syntheticMixedClient(t)
	for _, op := range []byte{0xbe, 0xb9} {
		setRecovery(t, m, 0)
		wantCDGood(t, cdCmd(m, cdRead(op, 0, 1, 0xf0, 0), 2072), raw[0][:2072])
		wantMediaError(t, cdCmd(m, cdRead(op, 0, 2, 0xf0, 0), 2*2072), 1, raw[0][:2072])
		wantCDGood(t, cdCmd(m, cdRead(op, 2, 2, 0xf0, 0), 2*2348), append(append([]byte(nil), raw[2][:2348]...), raw[3][:2348]...))
		wantMediaError(t, cdCmd(m, cdRead(op, 4, 1, 0x10, 0), 2324), 4, nil)

		setRecovery(t, m, recoveryTB)
		for _, lba := range []int{1, 4} {
			end := 2072
			if lba == 4 {
				end = 2348
			}
			wantMediaError(t, cdCmd(m, cdRead(op, lba, 1, 0xf0, 0), end), lba, raw[lba][:end])
		}

		for _, mode := range []byte{0, recoveryTB, recoveryRC} {
			setRecovery(t, m, mode)
			wantCDGood(t, cdCmd(m, cdRead(op, 5, 2, 0x10, 0), 2*2352), joinRaw(raw, 5, 7))
		}
	}
}

func TestReadCDErrorReproductionOff(t *testing.T) {
	off := false
	for i := 0; i < 3; i++ {
		rc := newRawClient(t, 16, []int{5}, func(s *Server) {
			if i == 0 {
				s.ReproduceReadErrors = &off
			} else if i == 1 {
				s.ReadErrorsOff = []string{"g.cue"}
			}
		})
		if i == 2 {
			if err := os.WriteFile(rc.source+".landisc", []byte("reproduce_read_errors: false\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		for _, op := range []byte{0xbe, 0xb9} {
			wantCDGood(t, cdCmd(rc.mmcClient, cdRead(op, 4, 3, 0xf8, 0), 3*2352), joinRaw(rc.raw, 4, 7))
		}
	}
}

func TestRecoverySettingsPersistAcrossMediaChanges(t *testing.T) {
	srv := &Server{}
	loaded := true
	srv.Slots = func() []Slot {
		return []Slot{
			{Name: "disc1", Loaded: loaded, Generation: 1},
			{Name: "disc2", Loaded: loaded, Generation: 1},
		}
	}
	page := defaultRecoveryPage()
	page[2] = recoveryTB
	srv.recovery.pages = map[string]recoveryPage{"disc1": page}
	first := &conn{s: srv, slot: "disc1"}
	loaded = false
	if got := first.recovery(); got != page {
		t.Fatalf("empty drive recovery %x", got)
	}
	loaded = true
	if got := (&conn{s: srv, slot: "disc1"}).recovery(); got != page {
		t.Fatalf("reconnected drive recovery %x", got)
	}
	if got := (&conn{s: srv, slot: "disc2"}).recovery(); got != defaultRecoveryPage() {
		t.Fatalf("another drive inherited recovery %x", got)
	}
}
