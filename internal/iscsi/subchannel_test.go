package iscsi

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/CraZyP-industries/landisc/internal/rawdisc"
)

func testWrite(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func testPositionQ(lba int, track byte) []byte {
	q := make([]byte, 12)
	q[0], q[1], q[2] = 0x41, track, 1
	q[5] = bcdT(lba % 75)
	q[4] = bcdT(lba / 75)
	f := lba + 150
	q[7], q[8], q[9] = bcdT(f/4500), bcdT(f/75%75), bcdT(f%75)
	binary.BigEndian.PutUint16(q[10:], crc16(q[:10]))
	return q
}

func testSub(q []byte) []byte {
	s := make([]byte, 96)
	copy(s[12:24], q)
	return s
}

// Independent expected encoding for one channel: Q is bit 6.
func testDecode(t *testing.T, raw []byte) []byte {
	t.Helper()
	if len(raw) != 96 {
		t.Fatalf("raw subchannel length %d", len(raw))
	}
	out := make([]byte, 96)
	for ch := 0; ch < 8; ch++ {
		for i := 0; i < 96; i++ {
			if raw[i]&(0x80>>ch) != 0 {
				out[ch*12+i/8] |= 0x80 >> (i % 8)
			}
		}
	}
	return out
}

func subQuery(msf bool, format, track byte) []byte {
	c := []byte{0x42, 0, 0x40, format, 0, 0, track, 0, 24, 0}
	if msf {
		c[1] = 2
	}
	return c
}

func TestStoredSubchannelFormats(t *testing.T) {
	for _, format := range []string{"cue", "ccd", "mds"} {
		t.Run(format, func(t *testing.T) {
			var mu sync.Mutex
			var slot Slot
			rc := newRawClient(t, 32, []int{5}, func(s *Server) {
				slot = s.Slots()[0]
				s.Slots = func() []Slot {
					mu.Lock()
					defer mu.Unlock()
					return []Slot{slot}
				}
			})
			dir := rc.dir
			var subs [][]byte
			for i := 0; i < 32; i++ {
				s := testSub(testPositionQ(i, 0x12))
				s[0] = 0x80
				for j := 24; j < 96; j++ {
					s[j] = byte(i + j*3)
				}
				subs = append(subs, s)
			}
			// Deliberately altered position fields and a bad CRC.
			subs[4][12+8] = 0x37
			subs[4][12+10] ^= 0x80
			subs[5][12+11] ^= 0x01

			sub := bytes.Join(subs, nil)
			mu.Lock()
			switch format {
			case "cue":
				testWrite(t, filepath.Join(dir, "g.SUB"), sub)
			case "ccd":
				var img []byte
				for _, s := range rc.raw {
					img = append(img, s...)
				}
				testWrite(t, filepath.Join(dir, "g.img"), img)
				testWrite(t, filepath.Join(dir, "g.sub"), sub)
				ccd := "[CloneCD]\nVersion=3\n[Disc]\nTocEntries=5\nSessions=1\n" +
					"[Entry 0]\nSession=1\nPoint=0xa0\nADR=1\nControl=4\nPMin=1\nPSec=32\n" +
					"[Entry 1]\nSession=1\nPoint=0xa1\nADR=1\nControl=4\nPMin=1\n" +
					"[Entry 2]\nSession=1\nPoint=0xa2\nADR=1\nControl=4\nPMin=0\nPSec=2\nPFrame=32\nPLBA=32\n" +
					"[Entry 3]\nSession=1\nPoint=1\nADR=1\nControl=6\nPMin=0\nPSec=2\nPLBA=0\n" +
					"[Entry 4]\nSession=1\nPoint=0xc0\nADR=5\nControl=4\nPMin=97\nPSec=26\nPFrame=0\n" +
					"[TRACK 1]\nMODE=1\n"
				slot.SourcePath = filepath.Join(dir, "g.ccd")
				testWrite(t, slot.SourcePath, []byte(ccd))
			case "mds":
				var mdf []byte
				for i, s := range rc.raw {
					mdf = append(mdf, s...)
					packed := make([]byte, 96)
					for j := 0; j < 96; j++ {
						for ch := 0; ch < 8; ch++ {
							packed[j] = packed[j]<<1 | (subs[i][ch*12+j/8]>>(7-j%8))&1
						}
					}
					mdf = append(mdf, packed...)
				}
				mds := make([]byte, 0x58+0x18+0x50)
				copy(mds, "MEDIA DESCRIPTOR")
				binary.LittleEndian.PutUint16(mds[0x14:], 1)
				binary.LittleEndian.PutUint32(mds[0x50:], 0x58)
				mds[0x58+0x0a] = 1
				binary.LittleEndian.PutUint32(mds[0x58+0x14:], 0x70)
				o := 0x70
				mds[o], mds[o+2], mds[o+4] = 0xaa, 4, 1
				binary.LittleEndian.PutUint16(mds[o+0x10:], 2448)
				testWrite(t, filepath.Join(dir, "g.mdf"), mdf)
				slot.SourcePath = filepath.Join(dir, "g.mds")
				testWrite(t, slot.SourcePath, mds)
			}
			mu.Unlock()

			for _, op := range []byte{0xbe, 0xb9} {
				for _, lba := range []int{3, 4} {
					want := append(append([]byte{}, subs[lba][12:24]...), 0, 0, 0, 0x80)
					wantCDGood(t, cdCmd(rc.mmcClient, cdRead(op, lba, 1, 0, 2), 16), want)
					for _, sel := range []byte{1, 4} {
						r := cdCmd(rc.mmcClient, cdRead(op, lba, 1, 0, sel), 96)
						if r.status != statusGood {
							t.Fatalf("subchannel %d status %x sense %x", sel, r.status, r.sense)
						}
						if got := testDecode(t, r.data); !bytes.Equal(got, subs[lba]) {
							t.Fatalf("subchannel %d mismatch", sel)
						}
						// Verify wire order independently: first byte has P set.
						if r.data[0]&0x80 == 0 {
							t.Fatal("P bit is not in bit 7")
						}
					}
				}
			}
			wantCDError(t, cdCmd(rc.mmcClient, cdRead(0xbe, 5, 1, 0, 2), 16), 3, 0x11, 5)
			setRecovery(t, rc.mmcClient, 0x20)
			want := append(append([]byte{}, subs[5][12:24]...), 0, 0, 0, 0x80)
			r := cdCmd(rc.mmcClient, cdRead(0xbe, 5, 1, 0, 2), 16)
			wantCDError(t, r, 3, 0x11, 5)
			if !bytes.Equal(r.data, want) {
				t.Fatalf("transferred bad-sector Q %x, want %x", r.data, want)
			}

			// READ SUB-CHANNEL reports the last read sector in its own format.
			wantCDGood(t, cdCmd(rc.mmcClient, cdRead(0xbe, 4, 1, 0x20, 0), 4), rc.raw[4][12:16])
			h, d := rc.cmd(subQuery(false, 1, 0), 16)
			if h[3] != statusGood || len(d) != 16 {
				t.Fatalf("position status %x data %x", h[3], d)
			}
			expectedAbs := uint32(37*75 + 4 - 150)
			if d[5] != 0x14 || d[6] != 12 || d[7] != 1 || binary.BigEndian.Uint32(d[8:12]) != expectedAbs ||
				binary.BigEndian.Uint32(d[12:16]) != 4 {
				t.Fatalf("position %x, want absolute %d", d, expectedAbs)
			}
			h, d = rc.cmd(subQuery(true, 1, 0), 16)
			if h[3] != statusGood || !bytes.Equal(d[12:16], []byte{0, 0, 0, 4}) {
				t.Fatalf("relative MSF status %x data %x", h[3], d)
			}

			if format == "ccd" {
				h, d = rc.cmd([]byte{0x43, 2, 2, 0, 0, 0, 0, 1, 0, 0}, 256)
				wantTOC := []byte{
					0, 57, 1, 1,
					1, 0x14, 0, 0xa0, 0, 0, 0, 0, 1, 32, 0,
					1, 0x14, 0, 0xa1, 0, 0, 0, 0, 1, 0, 0,
					1, 0x14, 0, 0xa2, 0, 0, 0, 0, 0, 2, 32,
					1, 0x16, 0, 1, 0, 0, 0, 0, 0, 2, 0,
					1, 0x54, 0, 0xc0, 0, 0, 0, 0, 97, 26, 0,
				}
				if h[3] != statusGood || !bytes.Equal(d, wantTOC) {
					t.Fatalf("full TOC status %x data %x", h[3], d)
				}
			}

			// Changing discs resets the reported position.
			mu.Lock()
			slot.Generation++
			mu.Unlock()
			rc.cmd([]byte{0, 0, 0, 0, 0, 0}, 0)
			rc.cmd([]byte{0, 0, 0, 0, 0, 0}, 0)
			h, d = rc.cmd(subQuery(false, 1, 0), 16)
			if h[3] != statusGood || len(d) != 16 || binary.BigEndian.Uint32(d[8:12]) != 0 {
				t.Fatalf("position after disc change status %x data %x", h[3], d)
			}
		})
	}
}

func TestGeneratedSubchannelFormats(t *testing.T) {
	rc := newRawClient(t, 24, nil, nil)
	m := newMMCClient(t, 2048*24, 0x33)
	m.cmd([]byte{0, 0, 0, 0, 0, 0}, 0)
	for _, c := range []*mmcClient{rc.mmcClient, m} {
		want := append(testPositionQ(11, 1), 0, 0, 0, 0)
		wantCDGood(t, cdCmd(c, cdRead(0xbe, 11, 1, 0, 2), 16), want)
		r := cdCmd(c, cdRead(0xbe, 11, 1, 0, 1), 96)
		if r.status != statusGood || !bytes.Equal(testDecode(t, r.data), testSub(want[:12])) {
			t.Fatalf("generated raw subchannel %x", r.data)
		}
		h, d := c.cmd([]byte{0x28, 0, 0, 0, 0, 12, 0, 0, 2, 0}, 4096)
		if h[3] != statusGood {
			t.Fatalf("READ status %x", h[3])
		}
		h, d = c.cmd(subQuery(false, 1, 0), 16)
		if h[3] != statusGood || len(d) != 16 || d[5] != 0x14 || binary.BigEndian.Uint32(d[8:12]) != 13 {
			t.Fatalf("position after READ status %x data %x", h[3], d)
		}
		h, d = c.cmd(subQuery(false, 2, 0), 24)
		if h[3] != statusGood || len(d) != 24 || d[8] != 0 {
			t.Fatalf("absent catalog status %x data %x", h[3], d)
		}
	}
	if discNumber(12) != 0x12 || discNumber(99) != 0x99 {
		t.Fatal("generated track number is not BCD")
	}
}

func TestRecordedCatalogAndISRC(t *testing.T) {
	rc := newRawClient(t, 32, nil, nil)
	var sub []byte
	for i := 0; i < 32; i++ {
		q := testPositionQ(i, 1)
		switch i {
		case 0:
			// Synthetic catalog digits 1234567890123.
			q = []byte{0x42, 0x12, 0x34, 0x56, 0x78, 0x90, 0x12, 0x30, 0, 0, 0, 0}
		case 1:
			q = []byte{0x42, 0x99, 0x99, 0x99, 0x99, 0x99, 0x99, 0x90, 0, 0, 0, 0}
		case 8:
			// USABC 12 34567: five six-bit characters, two zero bits,
			// seven BCD digits and four zero bits.
			var v uint64
			for _, c := range []uint64{0x25, 0x23, 0x11, 0x12, 0x13} {
				v = v<<6 | c
			}
			v <<= 2
			for _, c := range []uint64{1, 2, 3, 4, 5, 6, 7} {
				v = v<<4 | c
			}
			v <<= 4
			q = make([]byte, 12)
			q[0] = 0x03
			binary.BigEndian.PutUint64(q[1:9], v)
			q[9] = 0x08
		}
		if i == 0 || i == 1 || i == 8 {
			binary.BigEndian.PutUint16(q[10:], crc16(q[:10]))
		}
		if i == 0 {
			// A damaged identifier must not replace a valid one.
			q[10] ^= 1
		}
		sub = append(sub, testSub(q)...)
	}
	// Put a valid, different catalog number at sector 2.
	q := []byte{0x42, 0x12, 0x34, 0x56, 0x78, 0x90, 0x12, 0x30, 0, 0x02, 0, 0}
	binary.BigEndian.PutUint16(q[10:], crc16(q[:10]))
	copy(sub[96:], testSub(testPositionQ(1, 1)))
	copy(sub[192:], testSub(q))
	testWrite(t, filepath.Join(rc.dir, "g.sub"), sub)

	h, d := rc.cmd(subQuery(false, 2, 0), 24)
	want := make([]byte, 24)
	copy(want, []byte{0, 0x15, 0, 20, 2})
	want[8] = 0x80
	copy(want[9:], "1234567890123")
	want[23] = 2
	if h[3] != statusGood || !bytes.Equal(d, want) {
		t.Fatalf("catalog status %x data %x", h[3], d)
	}
	h, d = rc.cmd(subQuery(false, 3, 1), 24)
	want = make([]byte, 24)
	copy(want, []byte{0, 0x15, 0, 20, 3, 0x30, 1, 0, 0x80})
	copy(want[9:], "USABC1234567")
	want[22] = 8
	if h[3] != statusGood || !bytes.Equal(d, want) {
		t.Fatalf("ISRC status %x data %x", h[3], d)
	}

	// Raw Q still exposes the identification frame exactly as stored.
	wantCDGood(t, cdCmd(rc.mmcClient, cdRead(0xbe, 2, 1, 0, 2), 16), append(append([]byte{}, q...), 0, 0, 0, 0))
	h, d = rc.cmd(subQuery(false, 1, 0), 16)
	if h[3] != statusGood || len(d) != 16 || d[5] != 0x14 || binary.BigEndian.Uint32(d[8:12]) != 2 {
		t.Fatalf("extrapolated position status %x data %x", h[3], d)
	}
	h, d = rc.cmd([]byte{0x42, 0, 0, 2, 0, 0, 0, 0, 24, 0}, 24)
	if h[3] != statusGood || !bytes.Equal(d, []byte{0, 0x15, 0, 0}) {
		t.Fatalf("SubQ disabled status %x data %x", h[3], d)
	}
}

func TestDeclaredCatalogAndISRC(t *testing.T) {
	dir := t.TempDir()
	var img []byte
	for i := 0; i < 32; i++ {
		img = append(img, rawMode1(i, 1)...)
	}
	testWrite(t, filepath.Join(dir, "d.bin"), img)
	testWrite(t, filepath.Join(dir, "d.img"), img)
	testWrite(t, filepath.Join(dir, "d.cue"), []byte(
		"CATALOG 1234567890123\nFILE \"d.bin\" BINARY\n  TRACK 01 MODE1/2352\n    INDEX 01 00:00:00\n  TRACK 02 AUDIO\n    ISRC USABC1234567\n    INDEX 01 00:00:10\n"))
	testWrite(t, filepath.Join(dir, "d.ccd"), []byte(fmt.Sprintf(
		"[CloneCD]\nVersion=3\n[Disc]\nCATALOG=1234567890123\n[Entry 0]\nSession=1\nPoint=1\nADR=1\nControl=4\nPLBA=0\n[Entry 1]\nSession=1\nPoint=2\nADR=1\nControl=0\nPLBA=10\n[Entry 2]\nSession=1\nPoint=0xa2\nADR=1\nControl=0\nPLBA=%d\n[TRACK 2]\nMODE=0\nISRC=USABC1234567\n", 32)))
	for _, name := range []string{"d.cue", "d.ccd"} {
		d, err := rawdisc.Open(filepath.Join(dir, name), 0)
		if err != nil {
			t.Fatal(err)
		}
		if got := d.Catalog().Value; got != "1234567890123" {
			t.Errorf("%s catalog %q", name, got)
		}
		if got := d.ISRC(2).Value; got != "USABC1234567" {
			t.Errorf("%s ISRC %q", name, got)
		}
		if got := d.ISRC(1).Value; got != "" {
			t.Errorf("%s unexpected ISRC %q", name, got)
		}
		d.Close()
	}
}
