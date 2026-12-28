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
