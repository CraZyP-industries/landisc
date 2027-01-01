package iscsi

import (
	"bufio"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func readPDU(r *bufio.Reader) (h []byte, data []byte, err error) {
	h = make([]byte, 48)
	if _, err = io.ReadFull(r, h); err != nil {
		return nil, nil, err
	}
	dlen := int(h[5])<<16 | int(h[6])<<8 | int(h[7])
	pad := (4 - dlen%4) % 4
	buf := make([]byte, dlen+pad)
	if len(buf) > 0 {
		if _, err = io.ReadFull(r, buf); err != nil {
			return nil, nil, err
		}
	}
	return h, buf[:dlen], nil
}

func writePDU(c net.Conn, h, data []byte) error {
	dlen := len(data)
	h[5] = byte(dlen >> 16)
	h[6] = byte(dlen >> 8)
	h[7] = byte(dlen)
	pad := (4 - dlen%4) % 4
	_, err := c.Write(append(append(h, data...), make([]byte, pad)...))
	return err
}

func login(t *testing.T, c net.Conn, r *bufio.Reader, keys string) {
	t.Helper()
	h := make([]byte, 48)
	h[0] = 0x43
	h[1] = 0x87
	if err := writePDU(c, h, []byte(keys)); err != nil {
		t.Fatal(err)
	}
	rh, _, err := readPDU(r)
	if err != nil {
		t.Fatal(err)
	}
	if rh[0]&0x3f != opLoginResp {
		t.Fatalf("login opcode %x", rh[0])
	}
}

func scsi(t *testing.T, c net.Conn, r *bufio.Reader, cdb []byte) (h, data []byte) {
	t.Helper()
	h = make([]byte, 48)
	h[0] = opSCSICmd
	h[1] = 0x80
	copy(h[32:], cdb)
	if err := writePDU(c, h, nil); err != nil {
		t.Fatal(err)
	}
	rh, data, err := readPDU(r)
	if err != nil {
		t.Fatal(err)
	}
	return rh, data
}

func TestCDROMInquiryReadAndMediaChange(t *testing.T) {
	dir := t.TempDir()
	iso := filepath.Join(dir, "disc.iso")
	payload := make([]byte, 2048*4)
	copy(payload, "LAN DISC ISO BLOCK")
	if err := os.WriteFile(iso, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	gen := uint64(1)
	loaded := true
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	srv := &Server{Slots: func() []Slot {
		return []Slot{{Name: "disc1", ISOPath: iso, Generation: gen, Loaded: loaded}}
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.ListenAndServe(ctx, addr)
	var c net.Conn
	for i := 0; i < 50; i++ {
		c, err = net.Dial("tcp", addr)
		if err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	r := bufio.NewReader(c)
	login(t, c, r, "InitiatorName=iqn.test\x00SessionType=Normal\x00TargetName=iqn.2026-12.productions.crazyp.landisc:disc1\x00")
	scsi(t, c, r, []byte{0x03, 0, 0, 0, 18, 0}) // acknowledge initial media notification

	h, data := scsi(t, c, r, []byte{0x12, 0, 0, 0, 36, 0})
	if h[0]&0x3f != opDataIn || len(data) < 1 || data[0]&0x1f != 0x05 {
		t.Fatalf("inquiry opcode %x data %x", h[0], data)
	}
	if !strings.Contains(string(data), "LanDisc") {
		t.Fatalf("inquiry vendor %q", data)
	}

	h, data = scsi(t, c, r, []byte{0x28, 0, 0, 0, 0, 0, 0, 0, 1, 0})
	if !strings.HasPrefix(string(data), "LAN DISC ISO BLOCK") {
		t.Fatalf("read %q", data[:min(32, len(data))])
	}

	gen = 2
	h, _ = scsi(t, c, r, []byte{0x00})
	if h[0]&0x3f != opSCSIResp || h[3] != statusCheckCond {
		t.Fatalf("expected unit attention, opcode %x status %x", h[0], h[3])
	}
	h, data = scsi(t, c, r, []byte{0x03, 0, 0, 0, 18, 0})
	if len(data) < 16 || data[2]&0x0f != 0x06 || data[12] != 0x28 {
		t.Fatalf("sense %x", data)
	}

	loaded = false
	gen = 3
	_, _ = scsi(t, c, r, []byte{0x00}) // consume media change
	h, _ = scsi(t, c, r, []byte{0x00})
	if h[3] != statusCheckCond {
		t.Fatalf("expected no medium, status %x", h[3])
	}
}

func TestEjectDelayGapThenUnitAttention(t *testing.T) {
	dir := t.TempDir()
	iso := filepath.Join(dir, "disc.iso")
	if err := os.WriteFile(iso, make([]byte, 2048*2), 0o644); err != nil {
		t.Fatal(err)
	}
	gen := uint64(1)
	loaded := true
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	srv := &Server{EjectDelay: 80 * time.Millisecond, Slots: func() []Slot {
		return []Slot{{Name: "disc1", ISOPath: iso, Generation: gen, Loaded: loaded}}
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.ListenAndServe(ctx, addr)
	var c net.Conn
	for i := 0; i < 50; i++ {
		c, err = net.Dial("tcp", addr)
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	r := bufio.NewReader(c)
	login(t, c, r, "InitiatorName=iqn.test\x00SessionType=Normal\x00TargetName=iqn.2026-12.productions.crazyp.landisc:disc1\x00")
	scsi(t, c, r, []byte{0x03, 0, 0, 0, 18, 0}) // acknowledge initial media notification
	h, _ := scsi(t, c, r, []byte{0x00})
	if h[3] != statusGood {
		t.Fatalf("initial tur status %x", h[3])
	}
	gen = 2
	h, _ = scsi(t, c, r, []byte{0x00})
	if h[3] != statusCheckCond {
		t.Fatalf("during gap tur status %x", h[3])
	}
	h, data := scsi(t, c, r, []byte{0x03, 0, 0, 0, 18, 0})
	if len(data) < 13 || data[2] != 0x02 || data[12] != 0x3a {
		t.Fatalf("during gap sense %x", data)
	}
	h, _ = scsi(t, c, r, []byte{0x25})
	if h[0]&0x3f != opSCSIResp || h[3] != statusCheckCond {
		t.Fatalf("during gap capacity opcode %x status %x", h[0], h[3])
	}
	time.Sleep(120 * time.Millisecond)
	h, _ = scsi(t, c, r, []byte{0x00})
	if h[3] != statusCheckCond {
		t.Fatalf("after gap tur status %x", h[3])
	}
	_, data = scsi(t, c, r, []byte{0x03, 0, 0, 0, 18, 0})
	if len(data) < 13 || data[2] != 0x06 || data[12] != 0x28 {
		t.Fatalf("after gap sense %x", data)
	}
	h, _ = scsi(t, c, r, []byte{0x00})
	if h[3] != statusGood {
		t.Fatalf("ready tur status %x", h[3])
	}
}

func TestEjectDelayCancelledByLaterSwap(t *testing.T) {
	dir := t.TempDir()
	iso := filepath.Join(dir, "disc.iso")
	if err := os.WriteFile(iso, make([]byte, 2048), 0o644); err != nil {
		t.Fatal(err)
	}
	gen := uint64(1)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	srv := &Server{EjectDelay: 150 * time.Millisecond, Slots: func() []Slot {
		return []Slot{{Name: "disc1", ISOPath: iso, Generation: gen, Loaded: true}}
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.ListenAndServe(ctx, addr)
	var c net.Conn
	for i := 0; i < 50; i++ {
		c, err = net.Dial("tcp", addr)
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	defer c.Close()
	r := bufio.NewReader(c)
	login(t, c, r, "InitiatorName=iqn.test\x00SessionType=Normal\x00TargetName=iqn.2026-12.productions.crazyp.landisc:disc1\x00")
	scsi(t, c, r, []byte{0x03, 0, 0, 0, 18, 0}) // acknowledge initial media notification
	scsi(t, c, r, []byte{0x00})
	gen = 2
	h, _ := scsi(t, c, r, []byte{0x00})
	if h[3] != statusCheckCond {
		t.Fatalf("gap status %x", h[3])
	}
	time.Sleep(40 * time.Millisecond)
	gen = 3 // swap during delay restarts the gap
	h, _ = scsi(t, c, r, []byte{0x00})
	if h[3] != statusCheckCond {
		t.Fatalf("restarted gap status %x", h[3])
	}
	_, data := scsi(t, c, r, []byte{0x03, 0, 0, 0, 18, 0})
	if len(data) < 13 || data[2] != 0x02 || data[12] != 0x3a {
		t.Fatalf("restarted gap sense %x", data)
	}
	// Original delay would have expired around 150ms after gen 2, but restart keeps gap.
	time.Sleep(120 * time.Millisecond)
	h, _ = scsi(t, c, r, []byte{0x00})
	if h[3] != statusCheckCond {
		t.Fatalf("still in restarted gap, status %x", h[3])
	}
	_, data = scsi(t, c, r, []byte{0x03, 0, 0, 0, 18, 0})
	if len(data) < 13 || data[2] != 0x02 {
		t.Fatalf("expected still not ready, sense %x", data)
	}
	time.Sleep(80 * time.Millisecond)
	h, _ = scsi(t, c, r, []byte{0x00})
	if h[3] != statusCheckCond {
		t.Fatalf("after restarted gap status %x", h[3])
	}
	_, data = scsi(t, c, r, []byte{0x03, 0, 0, 0, 18, 0})
	if len(data) < 13 || data[2] != 0x06 || data[12] != 0x28 {
		t.Fatalf("after restarted gap sense %x", data)
	}
}

func scsiExp(t *testing.T, c net.Conn, r *bufio.Reader, cdb []byte, expLen uint32) (h, data []byte) {
	t.Helper()
	h = make([]byte, 48)
	h[0] = opSCSICmd
	h[1] = 0x80
	h[20] = byte(expLen >> 24)
	h[21] = byte(expLen >> 16)
	h[22] = byte(expLen >> 8)
	h[23] = byte(expLen)
	copy(h[32:], cdb)
	if err := writePDU(c, h, nil); err != nil {
		t.Fatal(err)
	}
	var all []byte
	for {
		rh, chunk, err := readPDU(r)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, chunk...)
		if rh[0]&0x3f != opDataIn || (rh[1]&0x80) != 0 {
			return rh, all
		}
	}
}

func TestTwoStageLoginAndDiscovery(t *testing.T) {
	dir := t.TempDir()
	iso := filepath.Join(dir, "disc.iso")
	if err := os.WriteFile(iso, make([]byte, 2048*10), 0o644); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	srv := &Server{Slots: func() []Slot {
		return []Slot{{Name: "disc1", ISOPath: iso, Generation: 1, Loaded: true}}
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.ListenAndServe(ctx, addr)
	var c net.Conn
	for i := 0; i < 50; i++ {
		c, err = net.Dial("tcp", addr)
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	r := bufio.NewReader(c)

	// Stage 1: Security -> Operational (T=1, CSG=0, NSG=1 -> 0x81)
	h := make([]byte, 48)
	h[0] = 0x43
	h[1] = 0x81
	if err := writePDU(c, h, []byte("InitiatorName=iqn.winxp\x00SessionType=Discovery\x00AuthMethod=None\x00")); err != nil {
		t.Fatal(err)
	}
	rh, body, err := readPDU(r)
	if err != nil {
		t.Fatal(err)
	}
	if rh[0]&0x3f != opLoginResp || rh[1] != 0x81 {
		t.Fatalf("stage1 resp op=%x flags=%x", rh[0], rh[1])
	}
	if !strings.Contains(string(body), "AuthMethod=None") {
		t.Fatalf("stage1 body %q", body)
	}

	// Stage 2: Operational -> FullFeature (T=1, CSG=1, NSG=3 -> 0x87)
	h = make([]byte, 48)
	h[0] = 0x43
	h[1] = 0x87
	if err := writePDU(c, h, []byte("HeaderDigest=None\x00DataDigest=None\x00MaxRecvDataSegmentLength=65536\x00")); err != nil {
		t.Fatal(err)
	}
	rh, body, err = readPDU(r)
	if err != nil {
		t.Fatal(err)
	}
	if rh[0]&0x3f != opLoginResp || rh[1] != 0x87 {
		t.Fatalf("stage2 resp op=%x flags=%x", rh[0], rh[1])
	}
	// Discovery session must not include Normal-only MaxConnections key.
	if strings.Contains(string(body), "MaxConnections=") {
		t.Fatalf("discovery session included Normal-only key: %q", body)
	}

	// SendTargets=All
	h = make([]byte, 48)
	h[0] = opTextReq
	h[1] = 0x80
	if err := writePDU(c, h, []byte("SendTargets=All\x00")); err != nil {
		t.Fatal(err)
	}
	rh, body, err = readPDU(r)
	if err != nil {
		t.Fatal(err)
	}
	if rh[0]&0x3f != opTextResp || !strings.Contains(string(body), "TargetName=iqn.2026-12.productions.crazyp.landisc:disc1") {
		t.Fatalf("sendtargets op=%x body=%q", rh[0], body)
	}
}

func TestWindowsMMCCommandsAndMultiPDURead(t *testing.T) {
	dir := t.TempDir()
	iso := filepath.Join(dir, "disc.iso")
	const numBlocks = 16 // 32 KiB
	payload := make([]byte, 2048*numBlocks)
	for i := 0; i < numBlocks; i++ {
		payload[i*2048] = byte(0xa0 + i)
		payload[i*2048+2047] = byte(0x50 + i)
	}
	if err := os.WriteFile(iso, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	gen := uint64(1)
	loaded := true
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	srv := &Server{Slots: func() []Slot {
		return []Slot{{Name: "disc1", ISOPath: iso, Generation: gen, Loaded: loaded}}
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.ListenAndServe(ctx, addr)
	var c net.Conn
	for i := 0; i < 50; i++ {
		c, err = net.Dial("tcp", addr)
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	r := bufio.NewReader(c)

	// Negotiate small MaxRecvDataSegmentLength=4096 to exercise multi-PDU Data-In.
	login(t, c, r, "InitiatorName=iqn.win2k\x00SessionType=Normal\x00TargetName=iqn.2026-12.productions.crazyp.landisc:disc1\x00MaxRecvDataSegmentLength=4096\x00")
	scsi(t, c, r, []byte{0x03, 0, 0, 0, 18, 0}) // acknowledge initial media notification

	// REPORT LUNS
	h, data := scsiExp(t, c, r, []byte{0xa0, 0, 0, 0, 0, 0, 0, 0, 0, 16, 0, 0}, 16)
	if h[3] != statusGood || len(data) != 16 || data[3] != 8 {
		t.Fatalf("report luns status=%x data=%x", h[3], data)
	}

	// INQUIRY VPD 0x00, 0x80, 0x83
	h, data = scsiExp(t, c, r, []byte{0x12, 0x01, 0x00, 0, 32, 0}, 32)
	if h[3] != statusGood || len(data) < 7 || data[0] != 0x05 || data[1] != 0x00 {
		t.Fatalf("vpd 0x00 status=%x data=%x", h[3], data)
	}
	if (h[1] & 0x02) == 0 {
		t.Fatalf("expected underflow bit on short VPD response, flags=%x", h[1])
	}
	h, data = scsiExp(t, c, r, []byte{0x12, 0x01, 0x80, 0, 32, 0}, 32)
	if h[3] != statusGood || !strings.Contains(string(data), "LANDISC-DISC1") {
		t.Fatalf("vpd 0x80 status=%x data=%q", h[3], data)
	}
	h, data = scsiExp(t, c, r, []byte{0x12, 0x01, 0x83, 0, 64, 0}, 64)
	if h[3] != statusGood || len(data) < 8 || data[1] != 0x83 {
		t.Fatalf("vpd 0x83 status=%x data=%x", h[3], data)
	}

	// READ CAPACITY (10)
	h, data = scsiExp(t, c, r, []byte{0x25, 0, 0, 0, 0, 0, 0, 0, 0, 0}, 8)
	if h[3] != statusGood || len(data) != 8 || data[3] != numBlocks-1 || data[6] != 0x08 || data[7] != 0x00 {
		t.Fatalf("read capacity status=%x data=%x", h[3], data)
	}

	// READ TOC format 0 (LBA)
	h, data = scsiExp(t, c, r, []byte{0x43, 0x00, 0x00, 0, 0, 0, 0, 0, 20, 0}, 20)
	if h[3] != statusGood || len(data) != 20 || data[2] != 1 || data[3] != 1 || data[6] != 1 || data[14] != 0xaa || data[19] != numBlocks {
		t.Fatalf("read toc lba status=%x data=%x", h[3], data)
	}

	// READ TOC format 0 (MSF)
	h, data = scsiExp(t, c, r, []byte{0x43, 0x02, 0x00, 0, 0, 0, 0, 0, 20, 0}, 20)
	if h[3] != statusGood || len(data) != 20 || data[9] != 0 || data[10] != 2 || data[11] != 0 {
		t.Fatalf("read toc msf status=%x data=%x", h[3], data)
	}

	// READ TOC format 1 (multi-session)
	h, data = scsiExp(t, c, r, []byte{0x43, 0x00, 0x01, 0, 0, 0, 0, 0, 12, 0}, 12)
	if h[3] != statusGood || len(data) != 12 || data[2] != 1 || data[3] != 1 {
		t.Fatalf("read toc session status=%x data=%x", h[3], data)
	}

	// GET CONFIGURATION (loaded -> profile 0x0008 CD-ROM)
	h, data = scsiExp(t, c, r, []byte{0x46, 0x00, 0x00, 0x00, 0, 0, 0, 0, 128, 0}, 128)
	if h[3] != statusGood || len(data) < 16 || data[6] != 0x00 || data[7] != 0x08 {
		t.Fatalf("get config status=%x data=%x", h[3], data)
	}

	// READ DISC INFORMATION
	h, data = scsiExp(t, c, r, []byte{0x51, 0, 0, 0, 0, 0, 0, 0, 34, 0}, 34)
	if h[3] != statusGood || len(data) != 34 || data[2] != 0x0e || data[3] != 1 || data[4] != 1 {
		t.Fatalf("read disc info status=%x data=%x", h[3], data)
	}

	// MODE SENSE (6) and (10) page 0x2A
	h, data = scsiExp(t, c, r, []byte{0x1a, 0, 0x2a, 0, 64, 0}, 64)
	if h[3] != statusGood || len(data) < 30 || data[2] != 0x80 || data[4] != 0x2a {
		t.Fatalf("mode sense(6) status=%x data=%x", h[3], data)
	}
	h, data = scsiExp(t, c, r, []byte{0x5a, 0, 0x2a, 0, 0, 0, 0, 0, 64, 0}, 64)
	if h[3] != statusGood || len(data) < 34 || data[3] != 0x80 || data[8] != 0x2a {
		t.Fatalf("mode sense(10) status=%x data=%x", h[3], data)
	}

	// Multi-PDU READ(10) of 8 blocks (16 KiB across 4 Data-In PDUs)
	h, data = scsiExp(t, c, r, []byte{0x28, 0, 0, 0, 0, 0, 0, 0, 8, 0}, 8*2048)
	if h[3] != statusGood || len(data) != 8*2048 || data[0] != 0xa0 || data[7*2048+2047] != 0x57 {
		t.Fatalf("multi-pdu read status=%x len=%d", h[3], len(data))
	}

	// GET EVENT STATUS NOTIFICATION (polled, media class 0x10)
	h, data = scsiExp(t, c, r, []byte{0x4a, 0x01, 0, 0, 0x10, 0, 0, 0, 8, 0}, 8)
	if h[3] != statusGood || len(data) != 8 || data[2] != 0x04 || data[4] != 0x02 || data[5] != 0x02 {
		t.Fatalf("gesn initial status=%x data=%x", h[3], data)
	}

	// Swap disc -> GESN sees New Media (0x02) AND TUR still sees Unit Attention (06/28/00)
	gen = 2
	h, data = scsiExp(t, c, r, []byte{0x4a, 0x01, 0, 0, 0x10, 0, 0, 0, 8, 0}, 8)
	if h[3] != statusGood || len(data) != 8 || data[4] != 0x02 || data[5] != 0x02 {
		t.Fatalf("gesn swap status=%x data=%x", h[3], data)
	}
	h, _ = scsi(t, c, r, []byte{0x00})
	if h[3] != statusCheckCond {
		t.Fatalf("expected TUR UA after GESN, status=%x", h[3])
	}
	_, sense := scsi(t, c, r, []byte{0x03, 0, 0, 0, 18, 0})
	if len(sense) < 13 || sense[2] != 0x06 || sense[12] != 0x28 {
		t.Fatalf("expected 06/28/00 after swap, got %x", sense)
	}

	// Eject disc -> GET CONFIGURATION reports profile 0x0000, GESN reports removal (0x03)
	loaded = false
	gen = 3
	h, data = scsiExp(t, c, r, []byte{0x46, 0x00, 0x00, 0x00, 0, 0, 0, 0, 128, 0}, 128)
	if h[3] != statusGood || data[6] != 0x00 || data[7] != 0x00 {
		t.Fatalf("get config empty status=%x profile=%x%x", h[3], data[6], data[7])
	}
	h, data = scsiExp(t, c, r, []byte{0x4a, 0x01, 0, 0, 0x10, 0, 0, 0, 8, 0}, 8)
	if h[3] != statusGood || data[4] != 0x03 || data[5] != 0x00 {
		t.Fatalf("gesn eject status=%x data=%x", h[3], data)
	}
}

// ---- MMC CD-ROM/DVD command coverage ----

type mmcClient struct {
	t      *testing.T
	c      net.Conn
	r      *bufio.Reader
	gen    uint64
	loaded bool
	iso    string
	cmdSN  uint32
}

func newMMCClient(t *testing.T, size int64, fill byte) *mmcClient {
	t.Helper()
	dir := t.TempDir()
	iso := filepath.Join(dir, "disc.iso")
	f, err := os.Create(iso)
	if err != nil {
		t.Fatal(err)
	}
	if size <= 64<<20 {
		buf := make([]byte, size)
		for i := range buf {
			buf[i] = fill
		}
		if _, err := f.Write(buf); err != nil {
			t.Fatal(err)
		}
	} else if err := f.Truncate(size); err != nil { // sparse DVD-sized image
		t.Fatal(err)
	}
	f.Close()
	m := &mmcClient{t: t, gen: 1, loaded: true, iso: iso}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	srv := &Server{Slots: func() []Slot {
		return []Slot{{Name: "disc1", ISOPath: iso, Generation: m.gen, Loaded: m.loaded}}
	}}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go srv.ListenAndServe(ctx, addr)
	var c net.Conn
	for i := 0; i < 100; i++ {
		c, err = net.Dial("tcp", addr)
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	m.c = c
	m.r = bufio.NewReader(c)
	login(t, c, m.r, "InitiatorName=iqn.mmctest\x00SessionType=Normal\x00TargetName=iqn.2026-12.productions.crazyp.landisc:disc1\x00MaxRecvDataSegmentLength=65536\x00")
	scsi(t, c, m.r, []byte{0x03, 0, 0, 0, 18, 0}) // acknowledge initial media notification
	return m
}

// cmd sends a CDB with the given expected transfer length and returns the
// final response header and the reassembled data-in payload.
func (m *mmcClient) cmd(cdb []byte, expLen uint32) (h, data []byte) {
	m.t.Helper()
	hdr := make([]byte, 48)
	hdr[0] = opSCSICmd
	hdr[1] = 0x80
	hdr[20] = byte(expLen >> 24)
	hdr[21] = byte(expLen >> 16)
	hdr[22] = byte(expLen >> 8)
	hdr[23] = byte(expLen)
	m.cmdSN++
	hdr[24] = byte(m.cmdSN >> 24)
	hdr[25] = byte(m.cmdSN >> 16)
	hdr[26] = byte(m.cmdSN >> 8)
	hdr[27] = byte(m.cmdSN)
	copy(hdr[32:], cdb)
	if err := writePDU(m.c, hdr, nil); err != nil {
		m.t.Fatal(err)
	}
	var all []byte
	for {
		rh, chunk, err := readPDU(m.r)
		if err != nil {
			m.t.Fatal(err)
		}
		all = append(all, chunk...)
		if rh[0]&0x3f != opDataIn || (rh[1]&0x80) != 0 {
			return rh, all
		}
	}
}

func (m *mmcClient) swap(loaded bool) { m.gen++; m.loaded = loaded }

func be16(b []byte) int { return int(b[0])<<8 | int(b[1]) }
func be32(b []byte) uint32 {
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

// checkSense asserts CHECK CONDITION and returns the (key, asc, ascq) from the sense data.
func checkSense(t *testing.T, h, data []byte) (byte, byte, byte) {
	t.Helper()
	if h[0]&0x3f != opSCSIResp || h[3] != statusCheckCond {
		t.Fatalf("expected CHECK CONDITION, opcode=%x status=%x", h[0], h[3])
	}
	if len(data) < 2+14 {
		t.Fatalf("short sense %x", data)
	}
	s := data[2:]
	return s[2] & 0x0f, s[12], s[13]
}

func TestMMCInquiryStandardAndVPD(t *testing.T) {
	m := newMMCClient(t, 2048*100, 0x11)
	h, d := m.cmd([]byte{0x12, 0, 0, 0, 36, 0}, 36)
	if h[3] != statusGood || len(d) != 36 {
		t.Fatalf("inquiry status=%x len=%d", h[3], len(d))
	}
	if d[0]&0x1f != 0x05 || d[0]>>5 != 0 {
		t.Fatalf("peripheral type %x", d[0])
	}
	if d[1]&0x80 == 0 {
		t.Fatalf("RMB not set: %x", d[1])
	}
	if string(d[8:16]) != "LanDisc " || !strings.Contains(string(d[16:32]), "CD-ROM") {
		t.Fatalf("inquiry strings %q %q", d[8:16], d[16:32])
	}
	// Short allocation length truncates.
	_, d = m.cmd([]byte{0x12, 0, 0, 0, 8, 0}, 8)
	if len(d) != 8 {
		t.Fatalf("short inquiry len=%d", len(d))
	}

	h, d = m.cmd([]byte{0x12, 1, 0x00, 0, 64, 0}, 64)
	if h[3] != statusGood || d[1] != 0x00 || !strings.Contains(string(d[4:]), "\x80") || d[3] != 3 ||
		d[4] != 0x00 || d[5] != 0x80 || d[6] != 0x83 {
		t.Fatalf("vpd 00 status=%x data=%x", h[3], d)
	}
	h, d = m.cmd([]byte{0x12, 1, 0x80, 0, 64, 0}, 64)
	if h[3] != statusGood || d[1] != 0x80 || int(d[3]) != len(d)-4 || string(d[4:]) != "LANDISC-DISC1" {
		t.Fatalf("vpd 80 status=%x data=%x", h[3], d)
	}
	h, d = m.cmd([]byte{0x12, 1, 0x83, 0, 64, 0}, 64)
	if h[3] != statusGood || d[1] != 0x83 || be16(d[2:4]) != len(d)-4 {
		t.Fatalf("vpd 83 status=%x data=%x", h[3], d)
	}
	desc := d[4:]
	if desc[0]&0x0f != 0x02 || desc[1]&0x0f != 0x01 || int(desc[3]) != len(desc)-4 || !strings.Contains(string(desc[4:]), "disc1") {
		t.Fatalf("vpd 83 designator %x", desc)
	}
	// Unsupported VPD page -> ILLEGAL REQUEST / INVALID FIELD IN CDB
	h, d = m.cmd([]byte{0x12, 1, 0x86, 0, 64, 0}, 64)
	if k, asc, _ := checkSense(t, h, d); k != 0x05 || asc != 0x24 {
		t.Fatalf("vpd 86 sense %x/%x", k, asc)
	}
}

func TestMMCUnitAttentionNoMediaAndSense(t *testing.T) {
	m := newMMCClient(t, 2048*100, 0x22)
	h, _ := m.cmd([]byte{0x00, 0, 0, 0, 0, 0}, 0)
	if h[3] != statusGood {
		t.Fatalf("initial TUR status %x", h[3])
	}
	// Hot-swap: TUR reports UNIT ATTENTION 06/28/00 once.
	m.swap(true)
	h, d := m.cmd([]byte{0x00, 0, 0, 0, 0, 0}, 0)
	if k, asc, ascq := checkSense(t, h, d); k != 0x06 || asc != 0x28 || ascq != 0x00 {
		t.Fatalf("swap TUR sense %x/%x/%x", k, asc, ascq)
	}
	h, _ = m.cmd([]byte{0x00, 0, 0, 0, 0, 0}, 0)
	if h[3] != statusGood {
		t.Fatalf("TUR after UA status %x", h[3])
	}

	// INQUIRY does not clear a pending UNIT ATTENTION.
	m.swap(true)
	h, _ = m.cmd([]byte{0x12, 0, 0, 0, 36, 0}, 36)
	if h[3] != statusGood {
		t.Fatalf("inquiry during UA status %x", h[3])
	}
	h, d = m.cmd([]byte{0x03, 0, 0, 0, 18, 0}, 18)
	if h[3] != statusGood || len(d) < 14 || d[0] != 0x70 || d[2]&0x0f != 0x06 || d[12] != 0x28 {
		t.Fatalf("request sense UA status=%x data=%x", h[3], d)
	}
	_, d = m.cmd([]byte{0x03, 0, 0, 0, 18, 0}, 18)
	if d[2]&0x0f != 0x00 {
		t.Fatalf("sense not cleared: %x", d)
	}

	// Eject: NOT READY / MEDIUM NOT PRESENT 02/3A/00.
	m.swap(false)
	m.cmd([]byte{0x00}, 0)                  // consume UA (CHECK CONDITION carries it)
	m.cmd([]byte{0x03, 0, 0, 0, 18, 0}, 18) // and clear the copy kept for REQUEST SENSE
	for _, cdb := range [][]byte{
		{0x00, 0, 0, 0, 0, 0},
		{0x25, 0, 0, 0, 0, 0, 0, 0, 0, 0},
		{0x28, 0, 0, 0, 0, 0, 0, 0, 1, 0},
		{0x43, 0, 0, 0, 0, 0, 0, 0, 20, 0},
		{0x51, 0, 0, 0, 0, 0, 0, 0, 34, 0},
	} {
		h, d = m.cmd(cdb, 64)
		if k, asc, _ := checkSense(t, h, d); k != 0x02 || asc != 0x3a {
			t.Fatalf("no-media opcode %x sense %x/%x", cdb[0], k, asc)
		}
	}
	_, d = m.cmd([]byte{0x03, 0, 0, 0, 18, 0}, 18)
	if d[2]&0x0f != 0x02 || d[12] != 0x3a {
		t.Fatalf("request sense no media %x", d)
	}
	// INQUIRY still works with no media.
	h, d = m.cmd([]byte{0x12, 0, 0, 0, 36, 0}, 36)
	if h[3] != statusGood || d[0] != 0x05 {
		t.Fatalf("inquiry no media status=%x", h[3])
	}
}

func TestMMCReadCapacityAndReads(t *testing.T) {
	const n = 64
	m := newMMCClient(t, 2048*n, 0x5a)
	_, d := m.cmd([]byte{0x25, 0, 0, 0, 0, 0, 0, 0, 0, 0}, 8)
	if len(d) != 8 || be32(d[0:4]) != n-1 || be32(d[4:8]) != 2048 {
		t.Fatalf("capacity %x", d)
	}
	// READ(10) last block
	h, d := m.cmd([]byte{0x28, 0, 0, 0, 0, n - 1, 0, 0, 1, 0}, 2048)
	if h[3] != statusGood || len(d) != 2048 || d[0] != 0x5a || d[2047] != 0x5a {
		t.Fatalf("read10 last status=%x len=%d", h[3], len(d))
	}
	// READ(12)
	h, d = m.cmd([]byte{0xa8, 0, 0, 0, 0, 2, 0, 0, 0, 3, 0, 0}, 3*2048)
	if h[3] != statusGood || len(d) != 3*2048 {
		t.Fatalf("read12 status=%x len=%d", h[3], len(d))
	}
	// Zero-length reads succeed with no data.
	h, d = m.cmd([]byte{0x28, 0, 0, 0, 0, 0, 0, 0, 0, 0}, 0)
	if h[3] != statusGood || len(d) != 0 {
		t.Fatalf("read10 zero status=%x len=%d", h[3], len(d))
	}
	// Out of range: start past end, and range crossing the end.
	for _, cdb := range [][]byte{
		{0x28, 0, 0, 0, 0, n, 0, 0, 1, 0},
		{0x28, 0, 0, 0, 0, n - 1, 0, 0, 2, 0},
		{0xa8, 0, 0, 0, 0, n - 2, 0, 0, 0, 5, 0, 0},
	} {
		h, d = m.cmd(cdb, 5*2048)
		if k, asc, _ := checkSense(t, h, d); k != 0x05 || asc != 0x21 {
			t.Fatalf("oob opcode %x sense %x/%x", cdb[0], k, asc)
		}
	}
}

func TestMMCReadTOCFormats(t *testing.T) {
	const n = 1000
	m := newMMCClient(t, 2048*n, 0)
	// Lead-out MSF for LBA 1000: frames 1150 = 0 min, 15 sec, 25 frames.
	for _, msf := range []bool{false, true} {
		var b1 byte
		if msf {
			b1 = 0x02
		}
		// Format 0, LBA or MSF
		h, d := m.cmd([]byte{0x43, b1, 0x00, 0, 0, 0, 0, 0, 64, 0}, 64)
		if h[3] != statusGood || len(d) != 20 || be16(d[0:2]) != 18 || d[2] != 1 || d[3] != 1 {
			t.Fatalf("toc0 msf=%v status=%x data=%x", msf, h[3], d)
		}
		if d[5] != 0x14 || d[6] != 1 || d[13] != 0x14 || d[14] != 0xaa {
			t.Fatalf("toc0 descriptors %x", d)
		}
		if msf {
			if d[8] != 0 || d[9] != 0 || d[10] != 2 || d[11] != 0 {
				t.Fatalf("toc0 track1 msf %x", d[8:12])
			}
			if d[17] != 0 || d[18] != 15 || d[19] != 25 {
				t.Fatalf("toc0 leadout msf %x", d[16:20])
			}
		} else {
			if be32(d[8:12]) != 0 || be32(d[16:20]) != n {
				t.Fatalf("toc0 lba %x", d)
			}
		}
		// Format 0 starting at lead-out: only the lead-out descriptor.
		h, d = m.cmd([]byte{0x43, b1, 0x00, 0, 0, 0, 0xaa, 0, 64, 0}, 64)
		if h[3] != statusGood || len(d) != 12 || d[6] != 0xaa {
			t.Fatalf("toc0 aa status=%x data=%x", h[3], d)
		}
		// Format 0 with invalid start track
		h, d = m.cmd([]byte{0x43, b1, 0x00, 0, 0, 0, 5, 0, 64, 0}, 64)
		if k, asc, _ := checkSense(t, h, d); k != 0x05 || asc != 0x24 {
			t.Fatalf("toc0 bad track sense %x/%x", k, asc)
		}

		// Format 1: multi-session info
		h, d = m.cmd([]byte{0x43, b1, 0x01, 0, 0, 0, 0, 0, 64, 0}, 64)
		if h[3] != statusGood || len(d) != 12 || be16(d[0:2]) != 10 || d[2] != 1 || d[3] != 1 || d[5] != 0x14 || d[6] != 1 {
			t.Fatalf("toc1 msf=%v status=%x data=%x", msf, h[3], d)
		}
		if msf && (d[10] != 2 || d[11] != 0) || !msf && be32(d[8:12]) != 0 {
			t.Fatalf("toc1 addr msf=%v %x", msf, d[8:12])
		}

		// Format 2: raw TOC, always MSF
		h, d = m.cmd([]byte{0x43, b1, 0x02, 0, 0, 0, 0, 0, 128, 0}, 128)
		if h[3] != statusGood || len(d) != 48 || be16(d[0:2]) != 46 || d[2] != 1 || d[3] != 1 {
			t.Fatalf("toc2 status=%x len=%d data=%x", h[3], len(d), d)
		}
		want := map[byte][3]byte{0xa0: {1, 0, 0}, 0xa1: {1, 0, 0}, 0xa2: {0, 15, 25}, 0x01: {0, 2, 0}}
		seen := map[byte]bool{}
		for off := 4; off+11 <= len(d); off += 11 {
			e := d[off : off+11]
			if e[0] != 1 || e[1] != 0x14 {
				t.Fatalf("toc2 entry %x", e)
			}
			w, ok := want[e[3]]
			if !ok {
				t.Fatalf("toc2 unexpected point %x", e[3])
			}
			if e[8] != w[0] || e[9] != w[1] || e[10] != w[2] {
				t.Fatalf("toc2 point %x pmin/psec/pframe %x want %x", e[3], e[8:11], w)
			}
			seen[e[3]] = true
		}
		if len(seen) != 4 {
			t.Fatalf("toc2 points %v", seen)
		}
	}
	// Legacy format field in byte 9 (SCSI-2 style) selects format 1.
	h, d := m.cmd([]byte{0x43, 0, 0, 0, 0, 0, 0, 0, 64, 0x40}, 64)
	if h[3] != statusGood || len(d) != 12 {
		t.Fatalf("toc legacy format status=%x len=%d", h[3], len(d))
	}
	// Allocation length truncates.
	_, d = m.cmd([]byte{0x43, 0, 0, 0, 0, 0, 0, 0, 4, 0}, 4)
	if len(d) != 4 {
		t.Fatalf("toc truncated len=%d", len(d))
	}
	// Unsupported format (PMA, 3)
	h, d = m.cmd([]byte{0x43, 0, 0x03, 0, 0, 0, 0, 0, 64, 0}, 64)
	if k, asc, _ := checkSense(t, h, d); k != 0x05 || asc != 0x24 {
		t.Fatalf("toc3 sense %x/%x", k, asc)
	}
}

func featuresOf(d []byte) map[uint16][]byte {
	out := map[uint16][]byte{}
	for off := 8; off+4 <= len(d); {
		code := uint16(be16(d[off : off+2]))
		l := 4 + int(d[off+3])
		if off+l > len(d) {
			break
		}
		out[code] = d[off : off+l]
		off += l
	}
	return out
}

func TestMMCGetConfigurationProfiles(t *testing.T) {
	m := newMMCClient(t, 2048*100, 0)
	h, d := m.cmd([]byte{0x46, 0, 0, 0, 0, 0, 0, 0, 255, 0}, 255)
	if h[3] != statusGood || int(be32(d[0:4])) != len(d)-4 || be16(d[6:8]) != 0x0008 {
		t.Fatalf("getconfig cd status=%x data=%x", h[3], d)
	}
	f := featuresOf(d)
	for _, code := range []uint16{0x0000, 0x0001, 0x0002, 0x0003, 0x0010} {
		fd, ok := f[code]
		if !ok {
			t.Fatalf("missing feature %04x in %x", code, d)
		}
		if fd[2]&1 == 0 {
			t.Fatalf("feature %04x not current: %x", code, fd)
		}
	}
	if be16(f[0x0000][4:6]) != 0x0008 || f[0x0000][6]&1 == 0 {
		t.Fatalf("profile list %x", f[0x0000])
	}
	// RT=2: only the requested feature.
	_, d = m.cmd([]byte{0x46, 2, 0, 1, 0, 0, 0, 0, 255, 0}, 255)
	f = featuresOf(d)
	if len(f) != 1 || f[0x0001] == nil {
		t.Fatalf("rt=2 core %x", d)
	}
	// Starting feature number filters earlier features.
	_, d = m.cmd([]byte{0x46, 0, 0, 3, 0, 0, 0, 0, 255, 0}, 255)
	f = featuresOf(d)
	if f[0x0000] != nil || f[0x0001] != nil || f[0x0002] != nil || f[0x0003] == nil {
		t.Fatalf("start feature 3 %x", d)
	}

	// DVD-sized image -> profile 0x0010.
	dvd := newMMCClient(t, int64(cdMaxBlocks+1000)*2048, 0)
	_, d = dvd.cmd([]byte{0x46, 0, 0, 0, 0, 0, 0, 0, 255, 0}, 255)
	if be16(d[6:8]) != 0x0010 {
		t.Fatalf("dvd profile %x", d[6:8])
	}
	f = featuresOf(d)
	// Profile list includes CD, DVD, BD, HD DVD with only DVD (0x0010) marked current.
	if len(f[0x0000]) < 20 || be16(f[0x0000][8:10]) != 0x0010 || f[0x0000][10]&1 == 0 || f[0x0000][6]&1 != 0 {
		t.Fatalf("dvd profile list %x", f[0x0000])
	}
	_, d = dvd.cmd([]byte{0x25, 0, 0, 0, 0, 0, 0, 0, 0, 0}, 8)
	if be32(d[0:4]) != cdMaxBlocks+999 {
		t.Fatalf("dvd capacity %x", d)
	}
	_, d = dvd.cmd([]byte{0x5a, 0, 0x2a, 0, 0, 0, 0, 0, 64, 0}, 64)
	if d[2] != 0x41 {
		t.Fatalf("dvd medium type %x", d[2])
	}

	// No media -> current profile 0.
	m.swap(false)
	_, d = m.cmd([]byte{0x46, 0, 0, 0, 0, 0, 0, 0, 255, 0}, 255)
	if be16(d[6:8]) != 0 {
		t.Fatalf("empty profile %x", d[6:8])
	}
	f = featuresOf(d)
	if f[0x0010][2]&1 != 0 {
		t.Fatalf("random readable current with no media: %x", f[0x0010])
	}
}

func TestMMCModeSense(t *testing.T) {
	m := newMMCClient(t, 2048*100, 0)
	for _, is10 := range []bool{false, true} {
		var hdr int
		mk := func(page byte, alloc int) []byte {
			if is10 {
				return []byte{0x5a, 0, page, 0, 0, 0, 0, byte(alloc >> 8), byte(alloc), 0}
			}
			return []byte{0x1a, 0, page, 0, byte(alloc), 0}
		}
		hdr = 4
		if is10 {
			hdr = 8
		}
		h, d := m.cmd(mk(0x2a, 128), 128)
		if h[3] != statusGood || len(d) != hdr+26 || d[hdr] != 0x2a || d[hdr+1] != 0x18 {
			t.Fatalf("mode 2a is10=%v status=%x data=%x", is10, h[3], d)
		}
		wp := d[2]
		mt := d[1]
		if is10 {
			wp, mt = d[3], d[2]
		}
		if wp&0x80 == 0 || mt != 0x01 {
			t.Fatalf("mode header wp=%x mt=%x", wp, mt)
		}
		if d[hdr+2]&0x01 == 0 {
			t.Fatalf("page 2a should report CD-R/CD-ROM read: %x", d)
		}
		_, d = m.cmd(mk(0x3f, 255), 255)
		if len(d) <= hdr+26 || d[hdr] != 0x01 {
			t.Fatalf("mode 3f is10=%v %x", is10, d)
		}
		found := false
		for off := hdr; off+2 <= len(d); {
			if d[off] == 0x2a {
				found = true
			}
			off += 2 + int(d[off+1])
		}
		if !found {
			t.Fatalf("mode 3f missing 2a: %x", d)
		}
		modeLen := int(d[0])
		if is10 {
			modeLen = be16(d[0:2])
		}
		if modeLen != len(d)-hdr+hdr-1 && !(is10 && modeLen == len(d)-2) {
			t.Fatalf("mode length %d len %d is10=%v", modeLen, len(d), is10)
		}
		// Allocation length truncates.
		_, d = m.cmd(mk(0x3f, 6), 6)
		if len(d) != 6 {
			t.Fatalf("mode truncated len=%d", len(d))
		}
		// Unsupported page
		h, d = m.cmd(mk(0x05, 64), 64)
		if k, asc, _ := checkSense(t, h, d); k != 0x05 || asc != 0x24 {
			t.Fatalf("mode page 5 sense %x/%x", k, asc)
		}
	}
	// No media: medium type 0x70.
	m.swap(false)
	_, d := m.cmd([]byte{0x1a, 0, 0x2a, 0, 64, 0}, 64)
	if d[1] != 0x70 {
		t.Fatalf("no-media medium type %x", d[1])
	}
}

func TestMMCDiscInfoEventsAndMisc(t *testing.T) {
	m := newMMCClient(t, 2048*300, 0)
	// READ DISC INFORMATION
	h, d := m.cmd([]byte{0x51, 0, 0, 0, 0, 0, 0, 0, 34, 0}, 34)
	if h[3] != statusGood || len(d) != 34 || be16(d[0:2]) != 32 || d[2]&0x03 != 0x02 || (d[2]>>2)&0x03 != 0x03 || d[3] != 1 {
		t.Fatalf("disc info status=%x data=%x", h[3], d)
	}
	// READ TRACK INFORMATION
	h, d = m.cmd([]byte{0x52, 0, 0, 0, 0, 0, 0, 1, 36, 0}, 36)
	if h[3] != statusGood || len(d) != 36 || d[2] != 1 || be32(d[24:28]) != 300 {
		t.Fatalf("track info status=%x data=%x", h[3], d)
	}

	gesn := []byte{0x4a, 1, 0, 0, 0x10, 0, 0, 0, 8, 0}
	h, d = m.cmd(gesn, 8)
	if h[3] != statusGood || len(d) != 8 || be16(d[0:2]) != 6 || d[2]&0x07 != 4 || d[3]&0x10 == 0 || d[4] != 2 || d[5] != 2 {
		t.Fatalf("gesn initial status=%x data=%x", h[3], d)
	}
	// Not polled -> error
	h, d = m.cmd([]byte{0x4a, 0, 0, 0, 0x10, 0, 0, 0, 8, 0}, 8)
	if k, _, _ := checkSense(t, h, d); k != 0x05 {
		t.Fatalf("gesn async sense %x", k)
	}
	// Requesting an unsupported class -> NEA
	h, d = m.cmd([]byte{0x4a, 1, 0, 0, 0x02, 0, 0, 0, 8, 0}, 8)
	if h[3] != statusGood || d[2]&0x80 == 0 {
		t.Fatalf("gesn other class status=%x data=%x", h[3], d)
	}
	// Hot-swap -> NewMedia event, reported once.
	m.swap(true)
	_, d = m.cmd(gesn, 8)
	if d[4] != 0x02 || d[5] != 0x02 {
		t.Fatalf("gesn new media %x", d)
	}
	_, d = m.cmd(gesn, 8)
	if d[4] != 0x00 {
		t.Fatalf("gesn event repeated %x", d)
	}
	// Eject -> MediaRemoval
	m.swap(false)
	_, d = m.cmd(gesn, 8)
	if d[4] != 0x03 || d[5] != 0x00 {
		t.Fatalf("gesn removal %x", d)
	}
	// Reload -> NewMedia
	m.swap(true)
	_, d = m.cmd(gesn, 8)
	if d[4] != 0x02 || d[5] != 0x02 {
		t.Fatalf("gesn reload %x", d)
	}

	// PREVENT/ALLOW MEDIUM REMOVAL, START STOP UNIT
	for _, cdb := range [][]byte{{0x1e, 0, 0, 0, 1, 0}, {0x1e, 0, 0, 0, 0, 0}, {0x1b, 0, 0, 0, 0, 0}, {0x1b, 1, 0, 0, 2, 0}, {0x1b, 0, 0, 0, 3, 0}} {
		h, _ = m.cmd(cdb, 0)
		if h[3] != statusGood {
			t.Fatalf("opcode %x status %x", cdb[0], h[3])
		}
	}
	// MECHANISM STATUS
	h, d = m.cmd([]byte{0xbd, 0, 0, 0, 0, 0, 0, 0, 0, 8, 0, 0}, 8)
	if h[3] != statusGood || len(d) != 8 {
		t.Fatalf("mechanism status=%x len=%d", h[3], len(d))
	}
	// REPORT LUNS
	h, d = m.cmd([]byte{0xa0, 0, 0, 0, 0, 0, 0, 0, 0, 16, 0, 0}, 16)
	if h[3] != statusGood || len(d) != 16 || be32(d[0:4]) != 8 {
		t.Fatalf("report luns status=%x data=%x", h[3], d)
	}
	// Unknown opcodes -> ILLEGAL REQUEST / INVALID COMMAND OPERATION CODE 05/20/00
	for _, op := range []byte{0x08, 0x0a, 0x2a, 0xa3, 0xff} { // 0xbe READ CD is supported for raw and cooked images
		h, d = m.cmd([]byte{op, 0, 0, 0, 0, 0, 0, 0, 0, 0}, 0)
		if k, asc, ascq := checkSense(t, h, d); k != 0x05 || asc != 0x20 || ascq != 0x00 {
			t.Fatalf("unknown opcode %x sense %x/%x/%x", op, k, asc, ascq)
		}
	}
}

func TestMMCNonZeroLUN(t *testing.T) {
	m := newMMCClient(t, 2048*10, 0)
	hdr := make([]byte, 48)
	hdr[0] = opSCSICmd
	hdr[1] = 0x80
	hdr[8] = 1 // LUN 1
	hdr[23] = 36
	hdr[32] = 0x12
	hdr[36] = 36
	if err := writePDU(m.c, hdr, nil); err != nil {
		t.Fatal(err)
	}
	h, d, err := readPDU(m.r)
	if err != nil {
		t.Fatal(err)
	}
	if h[3] != statusGood || len(d) < 1 || d[0] != 0x7f {
		t.Fatalf("lun1 inquiry status=%x data=%x", h[3], d)
	}
}

func TestSendTargetsAdvertiseAddress(t *testing.T) {
	dir := t.TempDir()
	iso := filepath.Join(dir, "disc.iso")
	if err := os.WriteFile(iso, make([]byte, 2048*4), 0o644); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	srv := &Server{Advertise: "10.0.2.2:13260", Slots: func() []Slot {
		return []Slot{{Name: "disc1", ISOPath: iso, Generation: 1, Loaded: true}}
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.ListenAndServe(ctx, addr)
	var c net.Conn
	for i := 0; i < 50; i++ {
		c, err = net.Dial("tcp", addr)
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	rd := bufio.NewReader(c)
	h := make([]byte, 48)
	h[0] = 0x43
	h[1] = 0x81
	if err := writePDU(c, h, []byte("InitiatorName=iqn.winxp\x00SessionType=Discovery\x00AuthMethod=None\x00")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readPDU(rd); err != nil {
		t.Fatal(err)
	}
	h = make([]byte, 48)
	h[0] = 0x43
	h[1] = 0x87
	if err := writePDU(c, h, []byte("HeaderDigest=None\x00DataDigest=None\x00")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readPDU(rd); err != nil {
		t.Fatal(err)
	}
	h = make([]byte, 48)
	h[0] = opTextReq
	h[1] = 0x80
	if err := writePDU(c, h, []byte("SendTargets=All\x00")); err != nil {
		t.Fatal(err)
	}
	_, body, err := readPDU(rd)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "TargetAddress=10.0.2.2:13260,1") {
		t.Fatalf("advertise not used: %q", body)
	}
	if strings.Contains(string(body), "127.0.0.1") {
		t.Fatalf("connection address leaked: %q", body)
	}
}
