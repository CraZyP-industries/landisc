package rawdisc

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func makeRawMode1Sector(lba int64, payload []byte) []byte {
	sec := make([]byte, rawSector)
	putBCDHeader(sec, lba, 1)
	copy(sec[16:2064], payload)
	putLE32(sec[2064:2068], EDC(sec[:2064]))
	return sec
}

func TestNRGv1Andv2(t *testing.T) {
	dir := t.TempDir()

	// Build NRG v2 ("NER5") with DAOX chunk: 1 raw 2352 data track (4 sectors) + 1 audio track (2 sectors).
	var img bytes.Buffer
	for i := 0; i < 4; i++ {
		img.Write(makeRawMode1Sector(int64(i), []byte("NRG-V2-DATA")))
	}
	audioStart := img.Len()
	for i := 0; i < 2; i++ {
		audio := make([]byte, rawSector)
		audio[0] = byte(0xa0 + i)
		img.Write(audio)
	}
	chunkOff := uint64(img.Len())

	// DAOX chunk: 22-byte header + 2 * 42-byte track entries.
	daox := make([]byte, 22+2*42)
	binary.BigEndian.PutUint32(daox[0:4], uint32(len(daox)))
	daox[20] = 1 // first track
	daox[21] = 2 // last track
	// Track 1: raw Mode 1 (mode 0x05), sectorSize 2352
	t1 := daox[22:]
	binary.BigEndian.PutUint16(t1[12:14], 2352)
	t1[14] = 0x05
	binary.BigEndian.PutUint64(t1[18:26], 0)
	binary.BigEndian.PutUint64(t1[26:34], 0)
	binary.BigEndian.PutUint64(t1[34:42], uint64(audioStart))
	// Track 2: audio (mode 0x07), sectorSize 2352
	t2 := daox[22+42:]
	binary.BigEndian.PutUint16(t2[12:14], 2352)
	t2[14] = 0x07
	binary.BigEndian.PutUint64(t2[18:26], uint64(audioStart))
	binary.BigEndian.PutUint64(t2[26:34], uint64(audioStart))
	binary.BigEndian.PutUint64(t2[34:42], chunkOff)

	writeChunk := func(id string, body []byte) {
		img.WriteString(id)
		var l [4]byte
		binary.BigEndian.PutUint32(l[:], uint32(len(body)))
		img.Write(l[:])
		img.Write(body)
	}
	writeChunk("DAOX", daox)
	writeChunk("END!", nil)
	img.WriteString("NER5")
	var off8 [8]byte
	binary.BigEndian.PutUint64(off8[:], chunkOff)
	img.Write(off8[:])

	p2 := filepath.Join(dir, "test_v2.nrg")
	if err := os.WriteFile(p2, img.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := Open(p2, 0)
	if err != nil {
		t.Fatalf("Open NRG v2: %v", err)
	}
	defer d.Close()
	if d.Format != "nrg-v2" || len(d.Tracks) != 2 || d.Sectors() != 6 {
		t.Fatalf("nrg-v2 format=%q tracks=%d sectors=%d", d.Format, len(d.Tracks), d.Sectors())
	}
	sec, audio, ok := d.RawSector(0)
	if !ok || audio || !bytes.HasPrefix(sec[16:], []byte("NRG-V2-DATA")) {
		t.Fatalf("nrg-v2 sector 0 mismatch ok=%v audio=%v", ok, audio)
	}
	sec, audio, ok = d.RawSector(4)
	if !ok || !audio || sec[0] != 0xa0 {
		t.Fatalf("nrg-v2 audio sector 4 mismatch ok=%v audio=%v b0=%x", ok, audio, sec[0])
	}

	// Build NRG v1 ("NERO") with ETNF chunk: 1 cooked 2048-byte track (3 sectors).
	var img1 bytes.Buffer
	for i := 0; i < 3; i++ {
		blk := make([]byte, 2048)
		copy(blk, "NRG-V1-COOKED")
		img1.Write(blk)
	}
	chunkOff1 := uint32(img1.Len())
	etnf := make([]byte, 20)
	binary.BigEndian.PutUint32(etnf[0:4], 0)
	binary.BigEndian.PutUint32(etnf[4:8], 3*2048)
	binary.BigEndian.PutUint32(etnf[8:12], 0x00) // Mode 1 2048
	binary.BigEndian.PutUint32(etnf[12:16], 0)
	img1.WriteString("ETNF")
	var l4 [4]byte
	binary.BigEndian.PutUint32(l4[:], uint32(len(etnf)))
	img1.Write(l4[:])
	img1.Write(etnf)
	img1.WriteString("END!\x00\x00\x00\x00NERO")
	binary.BigEndian.PutUint32(l4[:], chunkOff1)
	img1.Write(l4[:])

	p1 := filepath.Join(dir, "test_v1.nrg")
	if err := os.WriteFile(p1, img1.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	d1, err := Open(p1, 0)
	if err != nil {
		t.Fatalf("Open NRG v1: %v", err)
	}
	defer d1.Close()
	if d1.Format != "nrg-v1" || d1.Sectors() != 3 {
		t.Fatalf("nrg-v1 format=%q sectors=%d", d1.Format, d1.Sectors())
	}
	sec, _, ok = d1.RawSector(1)
	if !ok || !bytes.HasPrefix(sec[16:], []byte("NRG-V1-COOKED")) {
		t.Fatalf("nrg-v1 sector 1 mismatch")
	}
}

func TestCDI(t *testing.T) {
	dir := t.TempDir()
	var img bytes.Buffer
	for i := 0; i < 4; i++ {
		img.Write(makeRawMode1Sector(int64(i), []byte("CDI-V35-DATA")))
	}
	hdrStart := img.Len()

	var hdr bytes.Buffer
	u16 := func(v uint16) {
		var b [2]byte
		binary.LittleEndian.PutUint16(b[:], v)
		hdr.Write(b[:])
	}
	u32 := func(v uint32) {
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], v)
		hdr.Write(b[:])
	}
	u16(1) // 1 session
	u16(1) // 1 track
	u32(0) // extra = 0
	hdr.Write(make([]byte, 20)) // 2x10-byte start markers
	hdr.Write(make([]byte, 4))  // reserved
	hdr.WriteByte(0)            // filename len = 0
	hdr.Write(make([]byte, 19)) // unknown
	hdr.Write(make([]byte, 2))
	u32(0) // pregapLen
	u32(4) // trackLen
	hdr.Write(make([]byte, 6))
	u32(1) // mode = Mode 1
	hdr.Write(make([]byte, 12))
	u32(0) // startLBA
	u32(4) // totalLen
	hdr.Write(make([]byte, 16))
	u32(2) // secSizeCode = 2 (2352)
	hdr.Write(make([]byte, 29+5))
	hdr.Write(make([]byte, 13)) // v3.5 session footer

	img.Write(hdr.Bytes())
	// v3.5 footer: version 0x80000006, distance back from EOF (including the 8-byte footer)
	var foot [8]byte
	binary.LittleEndian.PutUint32(foot[0:4], cdiV35)
	binary.LittleEndian.PutUint32(foot[4:8], uint32(hdr.Len()+8))
	img.Write(foot[:])
	_ = hdrStart

	p := filepath.Join(dir, "disc.cdi")
	if err := os.WriteFile(p, img.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := Open(p, 0)
	if err != nil {
		t.Fatalf("Open CDI: %v", err)
	}
	defer d.Close()
	if d.Format != "cdi-v3.5" || d.Sectors() != 4 {
		t.Fatalf("cdi format=%q sectors=%d", d.Format, d.Sectors())
	}
	sec, _, ok := d.RawSector(2)
	if !ok || !bytes.HasPrefix(sec[16:], []byte("CDI-V35-DATA")) {
		t.Fatalf("cdi sector 2 mismatch")
	}
}

func TestMDXUncompressedAndEncryptedRejection(t *testing.T) {
	dir := t.TempDir()

	// Uncompressed MDX with 3 cooked 2048-byte sectors + minimal footer.
	var img bytes.Buffer
	hdr := make([]byte, 64)
	copy(hdr[0:16], "MEDIA DESCRIPTOR")
	hdr[16] = 2
	footerOff := uint64(64 + 3*2048)
	binary.LittleEndian.PutUint64(hdr[0x30:0x38], footerOff)
	binary.LittleEndian.PutUint32(hdr[0x38:0x3c], 16)
	binary.LittleEndian.PutUint32(hdr[0x3c:0x40], 0) // uncompressed/unencrypted
	img.Write(hdr)
	for i := 0; i < 3; i++ {
		blk := make([]byte, 2048)
		copy(blk, "MDX-PLAIN-DATA")
		img.Write(blk)
	}
	img.Write(make([]byte, 16))

	p := filepath.Join(dir, "plain.mdx")
	if err := os.WriteFile(p, img.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := Open(p, 0)
	if err != nil {
		t.Fatalf("Open MDX: %v", err)
	}
	defer d.Close()
	if d.Format != "mdx" || d.Sectors() != 3 {
		t.Fatalf("mdx format=%q sectors=%d", d.Format, d.Sectors())
	}
	sec, _, ok := d.RawSector(0)
	if !ok || !bytes.HasPrefix(sec[16:], []byte("MDX-PLAIN-DATA")) {
		t.Fatalf("mdx sector 0 mismatch")
	}

	// Encrypted/compressed flag must return ErrMDXUnsupported.
	enc := append([]byte(nil), img.Bytes()...)
	binary.LittleEndian.PutUint32(enc[0x3c:0x40], 1)
	pe := filepath.Join(dir, "enc.mdx")
	_ = os.WriteFile(pe, enc, 0o644)
	if _, err := Open(pe, 0); err != ErrMDXUnsupported {
		t.Fatalf("encrypted MDX err=%v, want ErrMDXUnsupported", err)
	}
}

func TestCdrdaoTOC(t *testing.T) {
	dir := t.TempDir()
	var bin bytes.Buffer
	for i := 0; i < 4; i++ {
		bin.Write(makeRawMode1Sector(int64(i), []byte("CDRDAO-TOC-DATA")))
	}
	for i := 0; i < 2; i++ {
		a := make([]byte, rawSector)
		a[0] = byte(0x55 + i)
		bin.Write(a)
	}
	if err := os.WriteFile(filepath.Join(dir, "disc.bin"), bin.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	toc := "CD_ROM\nCATALOG \"0123456789012\"\nTRACK MODE1_RAW\nDATAFILE \"disc.bin\" 00:00:04\nTRACK AUDIO\nPRE_EMPHASIS\nFILE \"disc.bin\" 00:00:04 00:00:02\n"
	tp := filepath.Join(dir, "disc.toc")
	if err := os.WriteFile(tp, []byte(toc), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := Open(tp, 0)
	if err != nil {
		t.Fatalf("Open TOC: %v", err)
	}
	defer d.Close()
	if d.Format != "cdrdao-toc" || len(d.Tracks) != 2 || d.Sectors() != 6 {
		t.Fatalf("toc format=%q tracks=%d sectors=%d", d.Format, len(d.Tracks), d.Sectors())
	}
	if d.Tracks[1].Control&0x01 == 0 {
		t.Fatalf("expected PRE_EMPHASIS bit on track 2, got ctl=%#x", d.Tracks[1].Control)
	}
	sec, audio, ok := d.RawSector(0)
	if !ok || audio || !bytes.HasPrefix(sec[16:], []byte("CDRDAO-TOC-DATA")) {
		t.Fatalf("toc data sector mismatch")
	}
	sec, audio, ok = d.RawSector(4)
	if !ok || !audio || sec[0] != 0x55 {
		t.Fatalf("toc audio sector mismatch")
	}
}

func TestECM(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer
	buf.WriteString("ECM\x00")

	// Write 3 Mode 1 sectors as a single ECM Type 1 chunk (count=3 -> num=2 -> header byte = (2<<2)|1 = 0x09).
	buf.WriteByte((2 << 2) | 1)
	for i := 0; i < 3; i++ {
		// 3-byte BCD MSF (00:02:00 + i) + 2048-byte user data
		buf.Write([]byte{0x00, 0x02, byte(i)})
		user := make([]byte, 2048)
		copy(user, "ECM-MODE1-RECONSTRUCTED")
		buf.Write(user)
	}
	// End-of-stream marker: num = 0xFFFFFFFF (type 0)
	// 5 bits in first byte (0x1f -> 0xfc), then 4 bytes of 0x7f with continuation, last byte 0x0f?
	// Let's encode 0xFFFFFFFF cleanly with the exact varint encoding:
	num := uint64(0xffffffff)
	b0 := byte(((num & 0x1f) << 2) | 0)
	num >>= 5
	if num != 0 {
		b0 |= 0x80
	}
	buf.WriteByte(b0)
	for num != 0 {
		bn := byte(num & 0x7f)
		num >>= 7
		if num != 0 {
			bn |= 0x80
		}
		buf.WriteByte(bn)
	}
	buf.Write([]byte{0, 0, 0, 0}) // trailing EDC

	p := filepath.Join(dir, "disc.bin.ecm")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := Open(p, 0)
	if err != nil {
		t.Fatalf("Open ECM: %v", err)
	}
	defer d.Close()
	if d.Format != "ecm" || d.Sectors() != 3 {
		t.Fatalf("ecm format=%q sectors=%d", d.Format, d.Sectors())
	}
	sec, audio, ok := d.RawSector(1)
	if !ok || audio || !syncOK(sec[:12]) || sec[15] != 1 {
		t.Fatalf("ecm sector 1 sync/mode failed")
	}
	if !bytes.HasPrefix(sec[16:], []byte("ECM-MODE1-RECONSTRUCTED")) {
		t.Fatalf("ecm sector 1 user data mismatch")
	}
	if le32(sec[2064:2068]) != EDC(sec[:2064]) {
		t.Fatalf("ecm reconstructed sector failed EDCValid")
	}
}
