package rawdisc

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func makeCHDRawSector(lba int64, tag string) []byte {
	sec := make([]byte, rawSector)
	putBCDHeader(sec, lba, 1)
	copy(sec[16:2064], tag)
	putLE32(sec[2064:2068], EDC(sec[:2064]))
	return sec
}

func TestCHDv5UncompressedCDAndDVD(t *testing.T) {
	dir := t.TempDir()

	// 1. CHD v5 uncompressed CD: 1 hunk = 4 CD frames (4 * 2448 = 9792 bytes).
	// Track 1: 3 frames Mode 1 (padded to 4 frames in CHD stream -> 1 hunk).
	// Track 2: 2 frames Audio (padded to 4 frames -> 1 hunk).
	const hunkBytes = 4 * chdCDFrame // 9792
	hunk0 := make([]byte, hunkBytes)
	for i := 0; i < 3; i++ {
		copy(hunk0[i*chdCDFrame:], makeCHDRawSector(int64(i), "CHDV5-CD-T1"))
		hunk0[i*chdCDFrame+rawSector] = byte(0x80 + i) // subchannel marker
	}
	hunk1 := make([]byte, hunkBytes)
	for i := 0; i < 2; i++ {
		hunk1[i*chdCDFrame] = byte(0xc0 + i) // audio sample marker
	}

	// Layout:
	//   0..124: v5 header
	//   124..132: uncompressed map (2 * uint32 BE: blk 1, blk 2)
	//   132..: metadata CHT2 entries
	//   hunkBytes*1: hunk0
	//   hunkBytes*2: hunk1
	meta1 := "TRACK:1 TYPE:MODE1_RAW SUBTYPE:RW FRAMES:3 PREGAP:0 PGTYPE:MODE1 PGSUB:NONE POSTGAP:0\x00"
	meta2 := "TRACK:2 TYPE:AUDIO SUBTYPE:RW FRAMES:2 PREGAP:0 PGTYPE:MODE1 PGSUB:NONE POSTGAP:0\x00"
	meta1Off := uint64(132)
	meta2Off := meta1Off + 16 + uint64(len(meta1))

	buf := make([]byte, 3*hunkBytes)
	copy(buf[0:8], chdMagic)
	binary.BigEndian.PutUint32(buf[8:12], 124)
	binary.BigEndian.PutUint32(buf[12:16], 5) // version 5
	// compressors[0..3] = 0 (uncompressed)
	binary.BigEndian.PutUint64(buf[32:40], 2*hunkBytes) // logicalBytes
	binary.BigEndian.PutUint64(buf[40:48], 124)         // mapOffset
	binary.BigEndian.PutUint64(buf[48:56], meta1Off)    // metaOffset
	binary.BigEndian.PutUint32(buf[56:60], hunkBytes)   // hunkBytes
	binary.BigEndian.PutUint32(buf[60:64], chdCDFrame)  // unitBytes

	// Map: hunk 0 -> block 1, hunk 1 -> block 2
	binary.BigEndian.PutUint32(buf[124:128], 1)
	binary.BigEndian.PutUint32(buf[128:132], 2)

	// Metadata 1
	copy(buf[meta1Off:], "CHT2")
	buf[meta1Off+5] = byte(len(meta1) >> 16)
	buf[meta1Off+6] = byte(len(meta1) >> 8)
	buf[meta1Off+7] = byte(len(meta1))
	binary.BigEndian.PutUint64(buf[meta1Off+8:], meta2Off)
	copy(buf[meta1Off+16:], meta1)

	// Metadata 2
	copy(buf[meta2Off:], "CHT2")
	buf[meta2Off+5] = byte(len(meta2) >> 16)
	buf[meta2Off+6] = byte(len(meta2) >> 8)
	buf[meta2Off+7] = byte(len(meta2))
	binary.BigEndian.PutUint64(buf[meta2Off+8:], 0)
	copy(buf[meta2Off+16:], meta2)

	copy(buf[hunkBytes:], hunk0)
	copy(buf[2*hunkBytes:], hunk1)

	pCD := filepath.Join(dir, "game.chd")
	if err := os.WriteFile(pCD, buf, 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := Open(pCD, 0)
	if err != nil {
		t.Fatalf("Open CHD v5 CD: %v", err)
	}
	defer d.Close()
	if d.Format != "chd-v5-cd" || len(d.Tracks) != 2 || d.Sectors() != 5 {
		t.Fatalf("chd cd format=%q tracks=%d sectors=%d", d.Format, len(d.Tracks), d.Sectors())
	}
	if !d.HasSubchannel() {
		t.Fatalf("expected HasSubchannel=true for CD CHD")
	}
	sec, audio, ok := d.RawSector(1)
	if !ok || audio || !bytes.HasPrefix(sec[16:], []byte("CHDV5-CD-T1")) {
		t.Fatalf("chd cd track 1 mismatch")
	}
	// Track 2 starts at logical LBA 3, which maps to CHD frame 4 (because of 4-frame padding!).
	sec, audio, ok = d.RawSector(3)
	if !ok || !audio || sec[0] != 0 || sec[1] != 0xc0 {
		t.Fatalf("chd cd track 2 mismatch ok=%v audio=%v b0=%x", ok, audio, sec[0])
	}
	if sub := d.Subchannel(0); len(sub) != subSize {
		t.Fatalf("chd cd subchannel len=%d", len(sub))
	}

	// 2. CHD v5 uncompressed DVD: unitBytes=2048, hunkBytes=4096 (2 sectors/hunk), 1 hunk.
	const dvdHunk = 4096
	dvdBuf := make([]byte, 2*dvdHunk)
	copy(dvdBuf[0:8], chdMagic)
	binary.BigEndian.PutUint32(dvdBuf[8:12], 124)
	binary.BigEndian.PutUint32(dvdBuf[12:16], 5)
	binary.BigEndian.PutUint64(dvdBuf[32:40], dvdHunk)
	binary.BigEndian.PutUint64(dvdBuf[40:48], 124)
	binary.BigEndian.PutUint64(dvdBuf[48:56], 128) // DVD metadata at 128
	binary.BigEndian.PutUint32(dvdBuf[56:60], dvdHunk)
	binary.BigEndian.PutUint32(dvdBuf[60:64], 2048)
	binary.BigEndian.PutUint32(dvdBuf[124:128], 1) // hunk 0 at block 1
	copy(dvdBuf[128:132], "DVD ")
	copy(dvdBuf[dvdHunk:], "CHDV5-DVD-SEC0")
	copy(dvdBuf[dvdHunk+2048:], "CHDV5-DVD-SEC1")

	pDVD := filepath.Join(dir, "movie.chd")
	if err := os.WriteFile(pDVD, dvdBuf, 0o644); err != nil {
		t.Fatal(err)
	}
	dd, err := Open(pDVD, 0)
	if err != nil {
		t.Fatalf("Open CHD v5 DVD: %v", err)
	}
	defer dd.Close()
	if dd.Format != "chd-v5-dvd" || dd.Sectors() != 2 {
		t.Fatalf("chd dvd format=%q sectors=%d", dd.Format, dd.Sectors())
	}
	sec, _, ok = dd.RawSector(1)
	if !ok || !bytes.HasPrefix(sec[16:], []byte("CHDV5-DVD-SEC1")) {
		t.Fatalf("chd dvd sector 1 mismatch")
	}
}

func TestCHDv4ZlibDVD(t *testing.T) {
	dir := t.TempDir()
	const hunkBytes = 4096 // 2 sectors of 2048
	rawHunk := make([]byte, hunkBytes)
	copy(rawHunk[0:], "CHDV4-ZLIB-SEC0")
	copy(rawHunk[2048:], "CHDV4-ZLIB-SEC1")

	var comp bytes.Buffer
	zw := zlib.NewWriter(&comp)
	_, _ = zw.Write(rawHunk)
	_ = zw.Close()

	var out bytes.Buffer
	hdr := make([]byte, 108)
	copy(hdr[0:8], chdMagic)
	binary.BigEndian.PutUint32(hdr[8:12], 108)
	binary.BigEndian.PutUint32(hdr[12:16], 4) // version 4
	binary.BigEndian.PutUint32(hdr[20:24], 1) // zlib
	binary.BigEndian.PutUint32(hdr[24:28], 1) // 1 hunk
	binary.BigEndian.PutUint64(hdr[28:36], hunkBytes)
	binary.BigEndian.PutUint64(hdr[36:44], 0) // no metadata
	binary.BigEndian.PutUint32(hdr[44:48], hunkBytes)
	out.Write(hdr)

	// 16-byte v4 map entry
	mapEntry := make([]byte, 16)
	binary.BigEndian.PutUint64(mapEntry[0:8], 108+16) // data offset
	binary.BigEndian.PutUint16(mapEntry[12:14], uint16(comp.Len()))
	mapEntry[14] = 0x01 // compressed
	out.Write(mapEntry)
	out.Write(comp.Bytes())

	p := filepath.Join(dir, "v4.chd")
	if err := os.WriteFile(p, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := Open(p, 0)
	if err != nil {
		t.Fatalf("Open CHD v4: %v", err)
	}
	defer d.Close()
	if d.Format != "chd-v4-dvd" || d.Sectors() != 2 {
		t.Fatalf("chd v4 format=%q sectors=%d", d.Format, d.Sectors())
	}
	sec, _, ok := d.RawSector(1)
	if !ok || !bytes.HasPrefix(sec[16:], []byte("CHDV4-ZLIB-SEC1")) {
		t.Fatalf("chd v4 sector 1 mismatch")
	}
}
