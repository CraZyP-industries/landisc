package iscsi

import (
	"bufio"
	"encoding/binary"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newCustomMMCClient(t *testing.T, size int64, srv *Server, imageName, srcPath string) *mmcClient {
	t.Helper()
	dir := t.TempDir()
	iso := filepath.Join(dir, "disc.iso")
	f, err := os.Create(iso)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(size); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	if srcPath == "" {
		srcPath = iso
	}
	if imageName == "" {
		imageName = "test.iso"
	}
	m := &mmcClient{t: t, gen: 1, loaded: true, iso: iso}
	srv.Slots = func() []Slot {
		return []Slot{{Name: "disc1", ISOPath: iso, Generation: m.gen, Loaded: m.loaded, SourcePath: srcPath, Image: imageName}}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go srv.serveConn(c)
		}
	}()
	nc, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { nc.Close() })
	m.c = nc
	m.r = bufio.NewReader(nc)
	login(t, nc, m.r, "InitiatorName=iqn.mmctest\x00SessionType=Normal\x00TargetName=iqn.2026-12.productions.crazyp.landisc:disc1\x00MaxRecvDataSegmentLength=65536\x00")
	scsi(t, nc, m.r, []byte{0x03, 0, 0, 0, 18, 0}) // acknowledge initial media notification
	return m
}

func TestConfigurableInquiry(t *testing.T) {
	srv := &Server{Vendor: "PLEXTOR", Product: "BD-ROM PX-B950SA", Revision: "1.05"}
	m := newCustomMMCClient(t, 2048*100, srv, "cd.iso", "")
	h, d := m.cmd([]byte{0x12, 0, 0, 0, 36, 0}, 36)
	if h[3] != statusGood || len(d) != 36 {
		t.Fatalf("inquiry status=%x len=%d", h[3], len(d))
	}
	if got := string(d[8:16]); got != "PLEXTOR " {
		t.Fatalf("vendor=%q, want %q", got, "PLEXTOR ")
	}
	if got := string(d[16:32]); got != "BD-ROM PX-B950SA" {
		t.Fatalf("product=%q", got)
	}
	if got := string(d[32:36]); got != "1.05" {
		t.Fatalf("rev=%q", got)
	}
}

func TestMMCProfilesDVD_BD_HDDVD_AndLargeSparse100GB(t *testing.T) {
	cases := []struct {
		name            string
		blocks          uint64
		profileOverride string
		wantProfile     uint16
		wantMediaType   byte
		wantLayers      int
	}{
		{"dvd-sl-4.7gb", 2_200_000, "", ProfileDVD, 0x00, 1},
		{"dvd-dl-8.5gb", 4_100_000, "", ProfileDVD, 0x00, 2},
		{"bd-sl-25gb", 12_000_000, "", ProfileBD, 0x01, 1},
		{"bd-dl-50gb", 24_000_000, "", ProfileBD, 0x01, 2},
		{"bd-xl-100gb", 48_800_000, "", ProfileBD, 0x01, 3},
		{"hddvd-sl-15gb", 7_000_000, "hddvd", ProfileHDDVD, 0x00, 1},
		{"hddvd-dl-30gb", 14_500_000, "hddvd", ProfileHDDVD, 0x00, 2},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := &Server{Profile: tc.profileOverride}
			m := newCustomMMCClient(t, int64(tc.blocks)*2048, srv, tc.name+".iso", "")

			// GET CONFIGURATION
			h, d := m.cmd([]byte{0x46, 0, 0, 0, 0, 0, 0, 0, 255, 0}, 255)
			if h[3] != statusGood {
				t.Fatalf("getconfig status=%x", h[3])
			}
			if got := uint16(be16(d[6:8])); got != tc.wantProfile {
				t.Fatalf("current profile=%#04x, want %#04x", got, tc.wantProfile)
			}

			// READ CAPACITY (10)
			h, d = m.cmd([]byte{0x25, 0, 0, 0, 0, 0, 0, 0, 0, 0}, 8)
			if h[3] != statusGood || uint64(be32(d[0:4])) != tc.blocks-1 || be32(d[4:8]) != 2048 {
				t.Fatalf("readcap10 status=%x last=%d blk=%d", h[3], be32(d[0:4]), be32(d[4:8]))
			}

			// READ CAPACITY (16)
			h, d = m.cmd([]byte{0x9e, 0x10, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 32, 0, 0}, 32)
			if h[3] != statusGood || binary.BigEndian.Uint64(d[0:8]) != tc.blocks-1 || be32(d[8:12]) != 2048 {
				t.Fatalf("readcap16 status=%x last=%d", h[3], binary.BigEndian.Uint64(d[0:8]))
			}

			// READ DISC STRUCTURE format 0x00
			h, d = m.cmd([]byte{0xad, tc.wantMediaType, 0, 0, 0, 0, 0, 0x00, 0x08, 0x04, 0, 0}, 2052)
			if h[3] != statusGood || len(d) < 32 {
				t.Fatalf("rds 0x00 status=%x len=%d", h[3], len(d))
			}
			if tc.wantProfile == ProfileBD {
				if string(d[4:6]) != "DI" || string(d[12:15]) != "BDO" {
					t.Fatalf("bd DI header=%q/%q", d[4:6], d[12:15])
				}
				gotLayers := int(d[4+12] >> 4)
				if gotLayers != tc.wantLayers {
					t.Fatalf("bd layers=%d, want %d", gotLayers, tc.wantLayers)
				}
			} else {
				gotLayers := int((d[4+2]>>5)&0x03) + 1
				if gotLayers != tc.wantLayers {
					t.Fatalf("dvd/hddvd layers=%d, want %d", gotLayers, tc.wantLayers)
				}
			}

			// READ DISC STRUCTURE format 0x01 (Copyright) & 0xFF (Capabilities)
			h, d = m.cmd([]byte{0xad, tc.wantMediaType, 0, 0, 0, 0, 0, 0x01, 0, 8, 0, 0}, 8)
			if h[3] != statusGood || len(d) != 8 || d[4] != 0 || d[5] != 0 {
				t.Fatalf("rds 0x01 status=%x data=%x", h[3], d)
			}
			h, d = m.cmd([]byte{0xad, tc.wantMediaType, 0, 0, 0, 0, 0, 0xff, 0, 64, 0, 0}, 64)
			if h[3] != statusGood || len(d) < 8 {
				t.Fatalf("rds 0xff status=%x len=%d", h[3], len(d))
			}

			// CSS Disc Key (0x02), absent BCA (0x03), and AACS (0x80) must fail with 05/24/00
			for _, badFmt := range []byte{0x02, 0x03, 0x80} {
				h, d = m.cmd([]byte{0xad, tc.wantMediaType, 0, 0, 0, 0, 0, badFmt, 0, 32, 0, 0}, 32)
				if k, asc, _ := checkSense(t, h, d); k != 0x05 || asc != 0x24 {
					t.Fatalf("rds badFmt=%#x sense=%x/%x, want 5/24", badFmt, k, asc)
				}
			}
		})
	}

	// Verify actual 64-bit READ(10) past 50 GiB on a 100 GB sparse file!
	srv := &Server{}
	const lbaHigh = uint32(30_000_000) // ~61.4 GB byte offset
	m := newCustomMMCClient(t, int64(lbaHigh+10)*2048, srv, "bdxl.iso", "")
	f, err := os.OpenFile(m.iso, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := []byte("HIGH-LBA-64BIT-OK")
	if _, err := f.WriteAt(want, int64(lbaHigh)*2048); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	cdb := make([]byte, 10)
	cdb[0] = 0x28
	binary.BigEndian.PutUint32(cdb[2:6], lbaHigh)
	cdb[8] = 1
	h, d := m.cmd(cdb, 2048)
	if h[3] != statusGood || !strings.HasPrefix(string(d), string(want)) {
		t.Fatalf("high-LBA read status=%x got=%q", h[3], d[:len(want)])
	}
}

func TestReportKeyRPCOnlyAndSetCDSpeedAndModePage0D(t *testing.T) {
	srv := &Server{}
	m := newCustomMMCClient(t, 2048*100, srv, "cd.iso", "")

	// REPORT KEY format 0x08 (RPC State) -> OK
	h, d := m.cmd([]byte{0xa4, 0, 0, 0, 0, 0, 0, 0x00, 0, 8, 0x08, 0}, 8)
	if h[3] != statusGood || len(d) != 8 || d[5] != 0x00 || d[6] != 0x01 {
		t.Fatalf("report key rpc status=%x data=%x", h[3], d)
	}
	// REPORT KEY AGID (0x00), Challenge (0x01), Title Key (0x04), AACS (keyClass=0x02) -> 05/24/00
	for _, tc := range [][2]byte{{0x00, 0x00}, {0x00, 0x01}, {0x00, 0x04}, {0x02, 0x00}} {
		h, d = m.cmd([]byte{0xa4, 0, 0, 0, 0, 0, 0, tc[0], 0, 12, tc[1], 0}, 12)
		if k, asc, _ := checkSense(t, h, d); k != 0x05 || asc != 0x24 {
			t.Fatalf("report key class=%x fmt=%x sense=%x/%x", tc[0], tc[1], k, asc)
		}
	}
	// SEND KEY (0xA3) -> 05/20/00
	h, d = m.cmd([]byte{0xa3, 0, 0, 0, 0, 0, 0, 0, 0, 12, 0, 0}, 0)
	if k, asc, _ := checkSense(t, h, d); k != 0x05 || asc != 0x20 {
		t.Fatalf("send key sense=%x/%x", k, asc)
	}

	// SET CD SPEED (0xBB) -> sets current speed in Mode Page 0x2A
	h, _ = m.cmd([]byte{0xbb, 0, 0x07, 0x08, 0xff, 0xff, 0, 0, 0, 0, 0, 0}, 0) // 1800 KB/s
	if h[3] != statusGood {
		t.Fatalf("set cd speed status=%x", h[3])
	}
	h, d = m.cmd([]byte{0x5a, 0, 0x2a, 0, 0, 0, 0, 0, 64, 0}, 64)
	if h[3] != statusGood || be16(d[8+14:8+16]) != 0x0708 {
		t.Fatalf("mode 2a current speed=%#x, want 0x0708", be16(d[8+14:8+16]))
	}

	// MODE SENSE Page 0x0D (CD Device Parameters)
	h, d = m.cmd([]byte{0x5a, 0, 0x0d, 0, 0, 0, 0, 0, 32, 0}, 32)
	if h[3] != statusGood || len(d) != 16 || d[8] != 0x0d || d[9] != 0x06 {
		t.Fatalf("mode 0d status=%x data=%x", h[3], d)
	}
}

func TestProfileOverridesConfigAndSidecar(t *testing.T) {
	// 1. ProfileOverrides by basename
	srv := &Server{ProfileOverrides: map[string]string{"movie.iso": "hddvd"}}
	m := newCustomMMCClient(t, 2048*100, srv, "hd/movie.iso", "")
	_, d := m.cmd([]byte{0x46, 0, 0, 0, 0, 0, 0, 0, 255, 0}, 255)
	if got := uint16(be16(d[6:8])); got != ProfileHDDVD {
		t.Fatalf("override profile=%#x, want %#x", got, ProfileHDDVD)
	}

	// 2. Sidecar "<image>.landisc" with "profile: bd"
	dir := t.TempDir()
	src := filepath.Join(dir, "disc.iso")
	_ = os.WriteFile(src, make([]byte, 2048*10), 0o644)
	_ = os.WriteFile(src+".landisc", []byte("profile: bd\n"), 0o644)
	srv2 := &Server{}
	m2 := newCustomMMCClient(t, 2048*10, srv2, "disc.iso", src)
	_, d = m2.cmd([]byte{0x46, 0, 0, 0, 0, 0, 0, 0, 255, 0}, 255)
	if got := uint16(be16(d[6:8])); got != ProfileBD {
		t.Fatalf("sidecar profile=%#x, want %#x", got, ProfileBD)
	}
}
