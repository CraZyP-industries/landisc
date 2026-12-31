package rawdisc

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf16"
)

type synthB6TBlock struct {
	blockType     uint32
	lengthBytes   uint32
	fileOffset    uint32
	startSector   int32
	lengthSectors int32
	filename      string
}

type synthB6TTrack struct {
	tType       byte
	subch       byte
	ctl         byte
	point       byte
	pmin        byte
	psec        byte
	pframe      byte
	pregap      uint32
	startSector int32
	length      int32
}

type synthB6TOpts struct {
	discType uint16
	mcn      string
	leadOut  int64
	blocks   []synthB6TBlock
	tracks   []synthB6TTrack
}

func encodeUTF16LE(s string) []byte {
	u := utf16.Encode([]rune(s))
	out := make([]byte, len(u)*2)
	for i, c := range u {
		binary.LittleEndian.PutUint16(out[i*2:], c)
	}
	return out
}

func buildSynthB6T(opts synthB6TOpts) []byte {
	if opts.discType == 0 {
		opts.discType = 0x08 // CD-ROM
	}
	var dbBuf bytes.Buffer
	writeU32 := func(buf *bytes.Buffer, v uint32) {
		var tmp [4]byte
		binary.LittleEndian.PutUint32(tmp[:], v)
		buf.Write(tmp[:])
	}
	writeU16 := func(buf *bytes.Buffer, v uint16) {
		var tmp [2]byte
		binary.LittleEndian.PutUint16(tmp[:], v)
		buf.Write(tmp[:])
	}

	// Data blocks section
	writeU32(&dbBuf, uint32(len(opts.blocks)))
	drivePath := encodeUTF16LE("C:\\TEST\\")
	writeU32(&dbBuf, uint32(len(drivePath)))
	dbBuf.Write(drivePath)
	for _, bl := range opts.blocks {
		var hdr [52]byte
		binary.LittleEndian.PutUint32(hdr[0:], bl.blockType)
		binary.LittleEndian.PutUint32(hdr[4:], bl.lengthBytes)
		binary.LittleEndian.PutUint32(hdr[24:], bl.fileOffset)
		binary.LittleEndian.PutUint32(hdr[40:], uint32(bl.startSector))
		binary.LittleEndian.PutUint32(hdr[44:], uint32(bl.lengthSectors))
		fn := encodeUTF16LE(bl.filename)
		binary.LittleEndian.PutUint32(hdr[48:], uint32(len(fn)))
		dbBuf.Write(hdr[:])
		dbBuf.Write(fn)
		writeU32(&dbBuf, 0)
	}

	// Sessions section (1 session: A0, A1, A2 + real tracks)
	var sessBuf bytes.Buffer
	numEntries := 3 + len(opts.tracks)
	writeU16(&sessBuf, 1) // session number
	sessBuf.WriteByte(byte(numEntries))
	sessBuf.WriteByte(3)
	var sStart int32
	if len(opts.blocks) > 0 {
		sStart = opts.blocks[0].startSector
	}
	writeU32(&sessBuf, uint32(sStart))
	writeU32(&sessBuf, uint32(int32(opts.leadOut)))
	writeU16(&sessBuf, 1)
	writeU16(&sessBuf, uint16(len(opts.tracks)))

	writeTOCEntry := func(point, ctl, pmin, psec, pframe byte) {
		var e [64]byte
		e[0] = 0
		e[10] = ctl
		e[11] = 1
		e[12] = point
		e[18], e[19], e[20] = pmin, psec, pframe
		sessBuf.Write(e[:])
	}
	lo := opts.leadOut + 150
	writeTOCEntry(0xa0, 0x04, 1, 0, 0)
	writeTOCEntry(0xa1, 0x04, byte(len(opts.tracks)), 0, 0)
	writeTOCEntry(0xa2, 0x04, byte(lo/(75*60)), byte((lo/75)%60), byte(lo%75))

	for _, tr := range opts.tracks {
		var e [64]byte
		e[0] = tr.tType
		e[8] = tr.subch
		e[10] = tr.ctl
		e[11] = 1
		e[12] = tr.point
		e[18], e[19], e[20] = tr.pmin, tr.psec, tr.pframe
		binary.LittleEndian.PutUint32(e[22:], tr.pregap)
		binary.LittleEndian.PutUint32(e[42:], uint32(tr.startSector))
		binary.LittleEndian.PutUint32(e[46:], uint32(tr.length))
		binary.LittleEndian.PutUint32(e[58:], 1)
		sessBuf.Write(e[:])
		if tr.tType != 0 && tr.tType != 6 {
			sessBuf.Write(make([]byte, 8))
		}
	}

	var out bytes.Buffer
	out.WriteString(b6tHeaderSig)

	// DiscBlock 1 (112 bytes)
	var db1 [112]byte
	binary.LittleEndian.PutUint16(db1[32:], opts.discType)
	binary.LittleEndian.PutUint16(db1[34:], 1) // num_sessions
	if opts.mcn != "" {
		db1[48] = 1
		copy(db1[49:62], opts.mcn)
	}
	out.Write(db1[:])

	// 32 unknown + 48 inquiry + 32 volume ID
	out.Write(make([]byte, 112))

	// DiscBlock 2 (20 bytes)
	var db2 [20]byte
	binary.LittleEndian.PutUint32(db2[8:], uint32(dbBuf.Len()))
	binary.LittleEndian.PutUint32(db2[12:], uint32(sessBuf.Len()))
	out.Write(db2[:])

	out.Write(dbBuf.Bytes())
	out.Write(sessBuf.Bytes())

	// Declared length + 16-byte footer
	declLen := uint32(out.Len() + 4 + 16)
	writeU32(&out, declLen)
	out.WriteString(b6tFooterSig)
	return out.Bytes()
}

func synthMode1Sector(dlba int64, fill byte, corruptEDC bool) []byte {
	s := make([]byte, rawSector)
	putBCDHeader(s, dlba, 1)
	for i := 16; i < 2064; i++ {
		s[i] = fill ^ byte(i)
	}
	edc := EDC(s[:2064])
	if corruptEDC {
		edc ^= 0xffffffff
	}
	putLE32(s[2064:2068], edc)
	return s
}

func TestB6TRawWithPregapAndBadEDC(t *testing.T) {
	dir := t.TempDir()
	const pregap = 150
	const dataSectors = 24
	const totalSectors = pregap + dataSectors

	b6i := make([]byte, 0, totalSectors*rawSector)
	for i := 0; i < totalSectors; i++ {
		dlba := int64(i - pregap)
		corrupt := dlba == 7 || dlba == 12
		b6i = append(b6i, synthMode1Sector(dlba, byte(i), corrupt)...)
	}
	b6t := buildSynthB6T(synthB6TOpts{
		mcn:     "1234567890123",
		leadOut: dataSectors,
		blocks: []synthB6TBlock{{
			blockType:     0xff000500,
			lengthBytes:   uint32(len(b6i)),
			fileOffset:    0,
			startSector:   -pregap,
			lengthSectors: totalSectors,
			filename:      "game.B6I",
		}},
		tracks: []synthB6TTrack{{
			tType:       2, // Mode 1
			ctl:         4,
			point:       1,
			psec:        2,
			pregap:      pregap,
			startSector: -pregap,
			length:      totalSectors,
		}},
	})
	p := filepath.Join(dir, "game.b6t")
	if err := os.WriteFile(p, b6t, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "game.B6I"), b6i, 0o644); err != nil {
		t.Fatal(err)
	}

	d, err := Open(p, dataSectors)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	if d.Format != "b6t/b6i" {
		t.Fatalf("format = %q, want b6t/b6i", d.Format)
	}
	if d.Base() != 0 || d.Sectors() != dataSectors || d.LeadOut != dataSectors {
		t.Fatalf("base=%d sectors=%d leadout=%d", d.Base(), d.Sectors(), d.LeadOut)
	}
	if len(d.Tracks) != 1 || d.Tracks[0].Start != 0 || d.Tracks[0].Index0 != -pregap || d.Tracks[0].Mode != 1 {
		t.Fatalf("tracks = %+v", d.Tracks)
	}
	if d.BadCount() != 2 || !d.Bad(7) || !d.Bad(12) || d.Bad(6) || d.FirstBad(0, dataSectors) != 7 {
		t.Fatalf("bad sectors: count=%d bad7=%v bad12=%v first=%d", d.BadCount(), d.Bad(7), d.Bad(12), d.FirstBad(0, dataSectors))
	}
	sec, audio, ok := d.RawSector(0)
	if !ok || audio || sec[15] != 1 || sec[16] != byte(pregap)^16 {
		t.Fatalf("sector 0 mismatch: ok=%v audio=%v mode=%d byte16=%x", ok, audio, sec[15], sec[16])
	}
	if cat := d.Catalog(); cat.Value != "1234567890123" {
		t.Fatalf("catalog = %+v", cat)
	}
}

func TestB6TSubchannelLinear96AndQ16(t *testing.T) {
	t.Run("linear96", func(t *testing.T) {
		dir := t.TempDir()
		const n = 8
		b6i := make([]byte, 0, n*(rawSector+subSize))
		for i := 0; i < n; i++ {
			b6i = append(b6i, synthMode1Sector(int64(i), byte(i+1), false)...)
			sub := make([]byte, subSize)
			sub[0] = 0xaa
			sub[12] = 0x41 // Q channel byte 0
			sub[13] = byte(i + 1)
			b6i = append(b6i, sub...)
		}
		b6t := buildSynthB6T(synthB6TOpts{
			leadOut: n,
			blocks: []synthB6TBlock{{
				blockType:     0x00000500,
				lengthBytes:   uint32(len(b6i)),
				startSector:   0,
				lengthSectors: n,
				filename:      "sub96.b6i",
			}},
			tracks: []synthB6TTrack{{
				tType:       2,
				subch:       4,
				ctl:         4,
				point:       1,
				startSector: 0,
				length:      n,
			}},
		})
		p := filepath.Join(dir, "sub96.b6t")
		os.WriteFile(p, b6t, 0o644)
		os.WriteFile(filepath.Join(dir, "sub96.b6i"), b6i, 0o644)

		d, err := Open(p, n)
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		if !d.HasSubchannel() {
			t.Fatal("expected HasSubchannel")
		}
		got := d.Subchannel(3)
		if len(got) != subSize || got[0] != 0xaa || got[12] != 0x41 || got[13] != 4 {
			t.Fatalf("linear96 subchannel mismatch: %x", got[:16])
		}
	})

	t.Run("q16", func(t *testing.T) {
		dir := t.TempDir()
		const n = 6
		b6i := make([]byte, 0, n*(rawSector+16))
		for i := 0; i < n; i++ {
			b6i = append(b6i, synthMode1Sector(int64(i), byte(i+2), false)...)
			q := make([]byte, 16)
			q[0] = 0x41
			q[1] = byte(i + 10)
			b6i = append(b6i, q...)
		}
		b6t := buildSynthB6T(synthB6TOpts{
			leadOut: n,
			blocks: []synthB6TBlock{{
				blockType:     0x00000500,
				lengthBytes:   uint32(len(b6i)),
				startSector:   0,
				lengthSectors: n,
				filename:      "sub16.b6i",
			}},
			tracks: []synthB6TTrack{{
				tType:       2,
				subch:       4,
				ctl:         4,
				point:       1,
				startSector: 0,
				length:      n,
			}},
		})
		p := filepath.Join(dir, "sub16.b6t")
		os.WriteFile(p, b6t, 0o644)
		os.WriteFile(filepath.Join(dir, "sub16.b6i"), b6i, 0o644)

		d, err := Open(p, n)
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		if !d.HasSubchannel() {
			t.Fatal("expected HasSubchannel")
		}
		got := d.Subchannel(2)
		if len(got) != subSize || got[12] != 0x41 || got[13] != 12 {
			t.Fatalf("q16 subchannel mismatch: %x", got[12:24])
		}
	})
}

func TestB6TMixedModeAndB5TAndCooked(t *testing.T) {
	t.Run("mixed_mode_two_blocks", func(t *testing.T) {
		dir := t.TempDir()
		const dataN = 10
		const audioN = 6
		var b6i []byte
		for i := 0; i < dataN; i++ {
			b6i = append(b6i, synthMode1Sector(int64(i), 0x11, false)...)
		}
		audioOff := uint32(len(b6i))
		for i := 0; i < audioN; i++ {
			sec := make([]byte, rawSector)
			sec[0] = 0x5a
			sec[1] = byte(i)
			b6i = append(b6i, sec...)
		}
		b6t := buildSynthB6T(synthB6TOpts{
			leadOut: dataN + audioN,
			blocks: []synthB6TBlock{
				{blockType: 0x00000500, lengthBytes: uint32(dataN * rawSector), fileOffset: 0, startSector: 0, lengthSectors: dataN, filename: "mixed.b5i"},
				{blockType: 0x00008500, lengthBytes: uint32(audioN * rawSector), fileOffset: audioOff, startSector: dataN, lengthSectors: audioN, filename: "mixed.b5i"},
			},
			tracks: []synthB6TTrack{
				{tType: 2, ctl: 4, point: 1, startSector: 0, length: dataN},
				{tType: 1, ctl: 0, point: 2, startSector: dataN, length: audioN},
			},
		})
		p := filepath.Join(dir, "mixed.b5t")
		os.WriteFile(p, b6t, 0o644)
		os.WriteFile(filepath.Join(dir, "mixed.b5i"), b6i, 0o644)

		d, err := Open(p, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		if d.Format != "b5t/b5i" || len(d.Tracks) != 2 || d.Tracks[0].Audio || !d.Tracks[1].Audio {
			t.Fatalf("unexpected format/tracks: %q %+v", d.Format, d.Tracks)
		}
		sec, audio, ok := d.RawSector(dataN + 2)
		if !ok || !audio || sec[0] != 0x5a || sec[1] != 2 {
			t.Fatalf("audio sector mismatch: ok=%v audio=%v b0=%x b1=%x", ok, audio, sec[0], sec[1])
		}
	})

	t.Run("cooked_2048_dvd", func(t *testing.T) {
		dir := t.TempDir()
		const n = 20
		b6i := make([]byte, n*2048)
		for i := 0; i < n; i++ {
			b6i[i*2048] = byte(i + 0x30)
		}
		b6t := buildSynthB6T(synthB6TOpts{
			discType: 0x10, // DVD-ROM
			leadOut:  n,
			blocks: []synthB6TBlock{{
				blockType:     0x00000500,
				lengthBytes:   uint32(len(b6i)),
				startSector:   0,
				lengthSectors: n,
				filename:      "dvd.b6i",
			}},
			tracks: []synthB6TTrack{{
				tType:       6, // DVD
				ctl:         4,
				point:       1,
				startSector: 0,
				length:      n,
			}},
		})
		p := filepath.Join(dir, "dvd.b6t")
		os.WriteFile(p, b6t, 0o644)
		os.WriteFile(filepath.Join(dir, "dvd.b6i"), b6i, 0o644)

		d, err := Open(p, n)
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		if d.Format != "b6t/b6i cooked" {
			t.Fatalf("format = %q, want b6t/b6i cooked", d.Format)
		}
		sec, audio, ok := d.RawSector(5)
		if !ok || audio || sec[15] != 1 || sec[16] != 0x35 || SectorBad(sec, false) {
			t.Fatalf("cooked sector 5 bad: ok=%v audio=%v mode=%d b16=%x", ok, audio, sec[15], sec[16])
		}
	})

	t.Run("invalid_header", func(t *testing.T) {
		dir := t.TempDir()
		p := filepath.Join(dir, "bad.b6t")
		os.WriteFile(p, []byte("NOT A B6T FILE"), 0o644)
		if _, err := Open(p, 0); err != ErrNotRaw {
			t.Fatalf("got err=%v, want ErrNotRaw", err)
		}
	})
}
