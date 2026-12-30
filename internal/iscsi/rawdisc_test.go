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

func bcdT(x int) byte { return byte((x/10)<<4 + x%10) }

// rawMode1 builds a Mode 1 sector with valid EDC.
func rawMode1(lba int, fill byte) []byte {
	s := make([]byte, 2352)
	s[0] = 0
	for i := 1; i < 11; i++ {
		s[i] = 0xff
	}
	f := lba + 150
	s[12], s[13], s[14], s[15] = bcdT(f/(75*60)), bcdT((f/75)%60), bcdT(f%75), 1
	for i := 16; i < 2064; i++ {
		s[i] = fill ^ byte(i)
	}
	binary.LittleEndian.PutUint32(s[2064:2068], rawdisc.EDC(s[:2064]))
	return s
}

type rawClient struct {
	*mmcClient
	dir    string
	source string
	cooked []byte
	raw    [][]byte
}

// newRawClient serves a synthetic MODE1/2352 BIN/CUE of n sectors with the
// given bad LBAs as disc1, plus the cooked disc.iso the slot engine writes.
func newRawClient(t *testing.T, n int, bad []int, tweak func(*Server)) *rawClient {
	t.Helper()
	dir := t.TempDir()
	var img, cooked []byte
	var raws [][]byte
	badSet := map[int]bool{}
	for _, b := range bad {
		badSet[b] = true
	}
	for i := 0; i < n; i++ {
		s := rawMode1(i, byte(i*7))
		if badSet[i] {
			s[300] ^= 0xa5
		}
		img = append(img, s...)
		cooked = append(cooked, s[16:2064]...)
		raws = append(raws, s)
	}
	os.WriteFile(filepath.Join(dir, "g.bin"), img, 0o644)
	src := filepath.Join(dir, "g.cue")
	os.WriteFile(src, []byte(`FILE "g.bin" BINARY`+"\n  TRACK 01 MODE1/2352\n    INDEX 01 00:00:00\n"), 0o644)
	iso := filepath.Join(dir, "disc.iso")
	os.WriteFile(iso, cooked, 0o644)
	rc := &rawClient{dir: dir, source: src, cooked: cooked, raw: raws}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	srv := &Server{Slots: func() []Slot {
		return []Slot{{Name: "disc1", ISOPath: iso, Generation: 1, Loaded: true, SourcePath: src, Image: "g.cue"}}
	}}
	if tweak != nil {
		tweak(srv)
	}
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
	rc.mmcClient = &mmcClient{t: t, gen: 1, loaded: true, iso: iso, c: c, r: bufio.NewReader(c)}
	login(t, c, rc.r, "InitiatorName=iqn.rawtest\x00SessionType=Normal\x00TargetName=iqn.2026-12.productions.crazyp.landisc:disc1\x00")
	// Clear the initial unit attention.
	rc.cmd([]byte{0x00, 0, 0, 0, 0, 0}, 0)
	return rc
}

func read10(lba uint32, n uint16) []byte {
	c := make([]byte, 10)
	c[0] = 0x28
	binary.BigEndian.PutUint32(c[2:6], lba)
	binary.BigEndian.PutUint16(c[7:9], n)
	return c
}

func TestRawReadErrorsAtBadLBAs(t *testing.T) {
	rc := newRawClient(t, 64, []int{5, 6, 40}, nil)
	for lba := uint32(0); lba < 64; lba++ {
		h, d := rc.cmd(read10(lba, 1), 2048)
		bad := lba == 5 || lba == 6 || lba == 40
		if bad {
			k, asc, ascq := checkSense(t, h, d)
			if k != 3 || asc != 0x11 || ascq != 0x05 {
				t.Fatalf("LBA %d sense %x/%x/%x", lba, k, asc, ascq)
			}
			s := d[2:]
			if s[0]&0x80 == 0 || be32(s[3:7]) != lba {
				t.Fatalf("LBA %d sense information %x", lba, s[:7])
			}
			continue
		}
		if h[3] != statusGood || !bytes.Equal(d, rc.cooked[lba*2048:(lba+1)*2048]) {
			t.Fatalf("LBA %d status %x or data mismatch", lba, h[3])
		}
	}
	// A multi-block read that covers a bad sector fails at the first bad LBA.
	multi := cdCmd(rc.mmcClient, read10(3, 4), 4*2048)
	wantMediaError(t, multi, 5, rc.cooked[3*2048:5*2048])
	var h, d []byte
	// READ(12) behaves the same.
	c12 := make([]byte, 12)
	c12[0] = 0xa8
	binary.BigEndian.PutUint32(c12[2:6], 40)
	binary.BigEndian.PutUint32(c12[6:10], 1)
	h, d = rc.cmd(c12, 2048)
	if k, asc, ascq := checkSense(t, h, d); k != 3 || asc != 0x11 || ascq != 5 {
		t.Fatalf("READ(12) sense %x/%x/%x", k, asc, ascq)
	}
}

func TestRawReadErrorsCanBeTurnedOff(t *testing.T) {
	off := false
	rc := newRawClient(t, 32, []int{5}, func(s *Server) { s.ReproduceReadErrors = &off })
	h, d := rc.cmd(read10(5, 1), 2048)
	if h[3] != statusGood || !bytes.Equal(d, rc.cooked[5*2048:6*2048]) {
		t.Fatalf("global off: status %x", h[3])
	}
	rc = newRawClient(t, 32, []int{5}, func(s *Server) { s.ReadErrorsOff = []string{"g.cue"} })
	h, _ = rc.cmd(read10(5, 1), 2048)
	if h[3] != statusGood {
		t.Fatalf("list off: status %x", h[3])
	}
	rc = newRawClient(t, 32, []int{5}, nil)
	os.WriteFile(rc.source+".landisc", []byte("reproduce_read_errors: false\n"), 0o644)
	h, _ = rc.cmd(read10(5, 1), 2048)
	if h[3] != statusGood {
		t.Fatalf("sidecar off: status %x", h[3])
	}
}

func TestRawReadCD(t *testing.T) {
	rc := newRawClient(t, 32, []int{5}, nil)
	// The default drive behaviour reports the damaged sector.
	h, d := rc.cmd(cdRead(0xbe, 5, 1, 0xf8, 0), 2352)
	if k, asc, ascq := checkSense(t, h, d); k != 3 || asc != 0x11 || ascq != 5 || be32(d[2:][3:7]) != 5 {
		t.Fatalf("default READ CD sense %x", d)
	}
	// Read good sectors to verify the requested raw fields.
	setRecovery(t, rc.mmcClient, 0)

	// Full raw sector: sync + header + user data + EDC/ECC.
	c := make([]byte, 12)
	c[0] = 0xbe
	binary.BigEndian.PutUint32(c[2:6], 4)
	c[8] = 1
	c[9] = 0xf8
	h, d = rc.cmd(c, 2352)
	if h[3] != statusGood || !bytes.Equal(d, rc.raw[4]) {
		t.Fatalf("READ CD raw status %x len %d", h[3], len(d))
	}
	// User data only.
	c[9] = 0x10
	h, d = rc.cmd(c, 2048)
	if h[3] != statusGood || !bytes.Equal(d, rc.cooked[4*2048:5*2048]) {
		t.Fatalf("READ CD user status %x len %d", h[3], len(d))
	}
	// Header + Q subchannel, synthesized.
	c[9] = 0x20
	c[10] = 2
	h, d = rc.cmd(c, 20)
	if h[3] != statusGood || len(d) != 20 || !bytes.Equal(d[:4], rc.raw[4][12:16]) {
		t.Fatalf("READ CD header+Q status %x data %x", h[3], d)
	}
	if d[4] != 0x14 || d[5] != 1 || d[6] != 1 {
		t.Fatalf("Q %x", d[4:])
	}
	// C2 error field: the bad sector fails by default.
	c[9] = 0x02
	c[10] = 0
	binary.BigEndian.PutUint32(c[2:6], 5)
	h, d = rc.cmd(c, 294)
	if k, asc, ascq := checkSense(t, h, d); k != 3 || asc != 0x11 || ascq != 5 {
		t.Fatalf("C2 bad status %x len %d", h[3], len(d))
	}
	binary.BigEndian.PutUint32(c[2:6], 6)
	h, d = rc.cmd(c, 294)
	if h[3] != statusGood || d[0] != 0 {
		t.Fatalf("C2 good status %x", h[3])
	}
	// READ CD MSF of LBA 7 (00:02:07 to 00:02:08).
	m := []byte{0xb9, 0, 0, 0, 2, 7, 0, 2, 8, 0xf8, 0, 0}
	h, d = rc.cmd(m, 2352)
	if h[3] != statusGood || !bytes.Equal(d, rc.raw[7]) {
		t.Fatalf("READ CD MSF status %x len %d", h[3], len(d))
	}
	// READ SUB-CHANNEL current position.
	h, d = rc.cmd([]byte{0x42, 0x02, 0x40, 0x01, 0, 0, 0, 0, 16, 0}, 16)
	if h[3] != statusGood || len(d) != 16 || d[5] != 0x14 {
		t.Fatalf("READ SUB-CHANNEL status %x data %x", h[3], d)
	}
}

func TestPlainISOUnaffectedByRawSupport(t *testing.T) {
	m := newMMCClient(t, 2048*40, 0x33)
	m.cmd([]byte{0x00, 0, 0, 0, 0, 0}, 0)
	h, d := m.cmd(read10(0, 40), 40*2048)
	if h[3] != statusGood || len(d) != 40*2048 || d[100] != 0x33 {
		t.Fatalf("iso read status %x len %d", h[3], len(d))
	}
	c := make([]byte, 12)
	c[0] = 0xbe
	c[8] = 1
	c[9] = 0x10
	h, d = m.cmd(c, 2048)
	if h[3] != statusGood || len(d) != 2048 || d[100] != 0x33 {
		t.Fatalf("iso READ CD status %x len %d", h[3], len(d))
	}
}
