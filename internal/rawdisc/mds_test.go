package rawdisc

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// Synthetic Alcohol 120% MDS/MDF fixtures. No real disc images are used.

type mdsSpec struct {
	point, mode, ctl, subch int
	secSize                 int
	pregap, length          int64
	plba, off               int64
	session                 int
}

// buildMDS writes a minimal MDS descriptor for the given sessions.
func buildMDS(sessions [][]mdsSpec, medium int) []byte {
	// header, sessions, then per session its blocks, then extra blocks, then filename.
	nBlocks := 0
	for _, s := range sessions {
		nBlocks += len(s)
	}
	sessOff := 0x58
	dbOff := sessOff + len(sessions)*0x18
	extraOff := dbOff + nBlocks*0x50
	fnOff := extraOff + nBlocks*8
	nameOff := fnOff + 16
	b := make([]byte, nameOff+6)
	copy(b, "MEDIA DESCRIPTOR")
	binary.LittleEndian.PutUint16(b[0x12:], uint16(medium))
	binary.LittleEndian.PutUint16(b[0x14:], uint16(len(sessions)))
	binary.LittleEndian.PutUint32(b[0x50:], uint32(sessOff))
	bi := 0
	for si, s := range sessions {
		so := sessOff + si*0x18
		binary.LittleEndian.PutUint16(b[so+0x08:], uint16(si+1))
		b[so+0x0a] = byte(len(s))
		binary.LittleEndian.PutUint32(b[so+0x14:], uint32(dbOff+bi*0x50))
		for _, e := range s {
			o := dbOff + bi*0x50
			b[o] = byte(e.mode)
			b[o+1] = byte(e.subch)
			b[o+2] = byte(e.ctl)
			b[o+4] = byte(e.point)
			if e.point == 0xa2 {
				lo := e.length + 150
				b[o+9], b[o+10], b[o+11] = byte(lo/(75*60)), byte((lo/75)%60), byte(lo%75)
			}
			x := extraOff + bi*8
			binary.LittleEndian.PutUint32(b[o+0x0c:], uint32(x))
			binary.LittleEndian.PutUint16(b[o+0x10:], uint16(e.secSize))
			binary.LittleEndian.PutUint32(b[o+0x24:], uint32(int32(e.plba)))
			binary.LittleEndian.PutUint64(b[o+0x28:], uint64(e.off))
			binary.LittleEndian.PutUint32(b[o+0x34:], uint32(fnOff))
			binary.LittleEndian.PutUint32(b[x:], uint32(e.pregap))
			binary.LittleEndian.PutUint32(b[x+4:], uint32(e.length))
			bi++
		}
	}
	binary.LittleEndian.PutUint32(b[fnOff:], uint32(nameOff))
	copy(b[nameOff:], "*.mdf")
	return b
}

func writeMDS(t *testing.T, dir string, mds, mdf []byte) string {
	t.Helper()
	p := filepath.Join(dir, "disc.mds")
	if err := os.WriteFile(p, mds, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "disc.mdf"), mdf, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func mdsMode1(lba int, fill byte) []byte {
	s := make([]byte, 2352)
	putBCDHeader(s, int64(lba), 1)
	for i := 16; i < 2064; i++ {
		s[i] = fill ^ byte(i)
	}
	binary.LittleEndian.PutUint32(s[2064:2068], EDC(s[:2064]))
	return s
}

func TestMDSCookedMode1(t *testing.T) {
	dir := t.TempDir()
	n := 20
	var mdf, want []byte
	for i := 0; i < n; i++ {
		s := mdsMode1(i, 0x33)
		want = append(want, s...)
		mdf = append(mdf, s[16:2064]...)
	}
	mds := buildMDS([][]mdsSpec{{
		{point: 0xa0, ctl: 0x14}, {point: 0xa1, ctl: 0x14}, {point: 0xa2, ctl: 0x14, length: int64(n)},
		{point: 1, mode: 0xaa, ctl: 0x14, secSize: 2048, length: int64(n)},
	}}, 0)
	d, err := Open(writeMDS(t, dir, mds, mdf), int64(n))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if d.Sectors() != int64(n) || d.LeadOut != int64(n) || len(d.Tracks) != 1 || d.Tracks[0].Mode != 1 {
		t.Fatalf("sectors %d leadout %d tracks %v", d.Sectors(), d.LeadOut, d.Tracks)
	}
	for i := 0; i < n; i++ {
		s, audio, ok := d.RawSector(int64(i))
		if !ok || audio || !bytes.Equal(s[:2068], want[i*2352:i*2352+2068]) {
			t.Fatalf("sector %d ok=%v audio=%v", i, ok, audio)
		}
		if d.Bad(int64(i)) {
			t.Fatalf("cooked sector %d reported bad", i)
		}
	}
	if d.HasSubchannel() {
		t.Fatal("cooked image without subchannel reports subchannel")
	}
}

func TestMDSMode2AndForm1(t *testing.T) {
	dir := t.TempDir()
	n := 8
	// Mode 2 2336: header, subheader, user data, EDC/ECC area.
	var mdf []byte
	for i := 0; i < n; i++ {
		s := make([]byte, 2336)
		f := i + 150
		s[3] = 2
		_ = f
		s[2] = 0x08
		for j := 8; j < 8+2048; j++ {
			s[j] = byte(i*3 + j)
		}
		mdf = append(mdf, s...)
	}
	mds := buildMDS([][]mdsSpec{{
		{point: 0xa2, ctl: 0x14, length: int64(n)},
		{point: 1, mode: 0xab, ctl: 0x14, secSize: 2336, length: int64(n)},
	}}, 0)
	d, err := Open(writeMDS(t, dir, mds, mdf), int64(n))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s, _, ok := d.RawSector(3)
	if !ok || !syncOK(s[:12]) || s[15] != 2 || s[18] != 0x08 || s[24] != byte(9+8) {
		t.Fatalf("mode2 sector %x sync=%v s15=%d s18=%d s24=%d", s[:26], syncOK(s[:12]), s[15], s[18], s[24])
	}
	if d.Tracks[0].Mode != 2 {
		t.Fatalf("mode %d", d.Tracks[0].Mode)
	}
	d.Close()

	// Mode 2 Form 1, 2048-byte user data.
	mdf = nil
	for i := 0; i < n; i++ {
		u := make([]byte, 2048)
		for j := range u {
			u[j] = byte(i + j)
		}
		mdf = append(mdf, u...)
	}
	mds = buildMDS([][]mdsSpec{{
		{point: 0xa2, ctl: 0x14, length: int64(n)},
		{point: 1, mode: 0xac, ctl: 0x14, secSize: 2048, length: int64(n)},
	}}, 0)
	d, err = Open(writeMDS(t, dir, mds, mdf), int64(n))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s, _, ok = d.RawSector(2)
	if !ok || s[15] != 2 || s[18] != 0x08 || s[24] != 2 || s[25] != 3 {
		t.Fatalf("form1 sector %x", s[:28])
	}
	if d.Bad(2) {
		t.Fatal("generated Form 1 sector reported bad")
	}
}

func TestMDSMultiSessionPregapAndSubchannel(t *testing.T) {
	dir := t.TempDir()
	// Session 1: track 1 data, 10 sectors. Session 2: track 2 audio, pregap 150
	// (not stored), 5 sectors, stored with interleaved subchannel.
	var mdf []byte
	for i := 0; i < 10; i++ {
		mdf = append(mdf, mdsMode1(i, 0x10)...)
	}
	subs := make([][]byte, 5)
	for i := 0; i < 5; i++ {
		a := make([]byte, 2352)
		for j := range a {
			a[j] = byte(i*11 + j)
		}
		sub := make([]byte, 96)
		for j := range sub {
			sub[j] = byte(i*5 + j*7)
		}
		subs[i] = sub
		packed := make([]byte, 96)
		for j := 0; j < 96; j++ {
			for ch := 0; ch < 8; ch++ {
				packed[j] = packed[j]<<1 | (sub[ch*12+j/8]>>(7-j%8))&1
			}
		}
		mdf = append(mdf, a...)
		mdf = append(mdf, packed...)
	}
	mds := buildMDS([][]mdsSpec{
		{
			{point: 0xa0, ctl: 0x14}, {point: 0xa1, ctl: 0x14}, {point: 0xa2, ctl: 0x14, length: 10},
			{point: 1, mode: 0xaa, ctl: 0x14, secSize: 2352, length: 10},
		},
		{
			{point: 0xa0, ctl: 0x10}, {point: 0xa1, ctl: 0x10}, {point: 0xa2, ctl: 0x10, length: 11400 + 5},
			{point: 2, mode: 0xa9, ctl: 0x10, subch: 8, secSize: 2448, pregap: 150, length: 5, plba: 11400, off: 10 * 2352},
		},
	}, 0)
	d, err := Open(writeMDS(t, dir, mds, mdf), 10)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if len(d.Tracks) != 2 {
		t.Fatalf("tracks %v", d.Tracks)
	}
	t2 := d.Tracks[1]
	if t2.Number != 2 || !t2.Audio || t2.Session != 2 || t2.Start != 11400 || t2.Index0 != 11250 {
		t.Fatalf("track 2 %+v", t2)
	}
	if d.Tracks[0].Session != 1 {
		t.Fatalf("track 1 session %d", d.Tracks[0].Session)
	}
	if d.LeadOut != 11405 {
		t.Fatalf("leadout %d", d.LeadOut)
	}
	if !d.HasSubchannel() {
		t.Fatal("subchannel not detected")
	}
	// Cooked LBA 0 is track 1. Audio sector 0 of track 2 is disc LBA 11400.
	s, audio, ok := d.RawSector(11400 - d.Base())
	if !ok || !audio || s[0] != 0 || s[5] != 5 {
		t.Fatalf("audio sector ok=%v audio=%v", ok, audio)
	}
	got := d.Subchannel(11402 - d.Base())
	if !bytes.Equal(got, subs[2]) {
		t.Fatalf("subchannel mismatch\n%x\n%x", got, subs[2])
	}
}

func TestMDSDVD(t *testing.T) {
	dir := t.TempDir()
	n := 6
	var mdf []byte
	for i := 0; i < n; i++ {
		u := make([]byte, 2048)
		u[0] = byte(i + 1)
		mdf = append(mdf, u...)
	}
	mds := buildMDS([][]mdsSpec{{
		{point: 1, mode: 0xaa, ctl: 0x14, secSize: 2048, length: int64(n)},
	}}, 0x10)
	// DVD: the extra offset field holds the track length.
	b := mds
	// find track block for point 1: header + session + 0 blocks before it
	o := 0x58 + 0x18
	binary.LittleEndian.PutUint32(b[o+0x0c:], uint32(n))
	d, err := Open(writeMDS(t, dir, b, mdf), int64(n))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s, _, ok := d.RawSector(4)
	if !ok || s[16] != 5 || d.Sectors() != int64(n) {
		t.Fatalf("dvd sector ok=%v sectors=%d", ok, d.Sectors())
	}
}
