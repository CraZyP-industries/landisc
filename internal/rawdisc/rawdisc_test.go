package rawdisc

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

var syncPat = append([]byte{0}, append(bytesFF(), 0)...)

func bytesFF() []byte {
	b := make([]byte, 10)
	for i := range b {
		b[i] = 0xff
	}
	return b
}

func bcd(x int) byte { return byte((x/10)<<4 + x%10) }

// mode1 builds a Mode 1 sector for disc LBA with user data filled with fill.
func mode1(lba int, fill byte) []byte {
	s := make([]byte, 2352)
	copy(s, syncPat)
	f := lba + 150
	s[12], s[13], s[14], s[15] = bcd(f/(75*60)), bcd((f/75)%60), bcd(f%75), 1
	for i := 16; i < 2064; i++ {
		s[i] = fill
	}
	binary.LittleEndian.PutUint32(s[2064:2068], EDC(s[:2064]))
	return s
}

const oneCue = `FILE "d.bin" BINARY` + "\n  TRACK 01 MODE1/2352\n    INDEX 01 00:00:00\n"

// writeCue writes a one-track MODE1/2352 cue with n sectors; bad lists LBAs
// whose EDC is deliberately broken.
func writeCue(t *testing.T, dir string, n int, bad []int) string {
	t.Helper()
	var img []byte
	badSet := map[int]bool{}
	for _, b := range bad {
		badSet[b] = true
	}
	for i := 0; i < n; i++ {
		s := mode1(i, byte(i))
		if badSet[i] {
			s[100] ^= 0x5a // damage data but keep the stored EDC: EDC no longer matches
		}
		img = append(img, s...)
	}
	if err := os.WriteFile(filepath.Join(dir, "d.bin"), img, 0o644); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "d.cue")
	if err := os.WriteFile(p, []byte(oneCue), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCueBadSectors(t *testing.T) {
	dir := t.TempDir()
	p := writeCue(t, dir, 64, []int{5, 6, 40})
	d, err := Open(p, 64)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if got := d.BadCount(); got != 3 {
		t.Fatalf("bad count %d, want 3", got)
	}
	for _, l := range []int64{5, 6, 40} {
		if !d.Bad(l) {
			t.Errorf("LBA %d should be bad", l)
		}
	}
	for _, l := range []int64{0, 4, 7, 39, 41, 63} {
		if d.Bad(l) {
			t.Errorf("LBA %d should be good", l)
		}
	}
	if b := d.FirstBad(0, 64); b != 5 {
		t.Errorf("first bad %d", b)
	}
	if b := d.FirstBad(7, 10); b != -1 {
		t.Errorf("first bad in 7..16 = %d", b)
	}
	s, audio, ok := d.RawSector(5)
	if !ok || audio || len(s) != 2352 || s[16] != 5 {
		t.Fatalf("raw sector 5 ok=%v audio=%v", ok, audio)
	}
	if d.Sectors() != 64 || d.LeadOut != 64 || len(d.Tracks) != 1 {
		t.Errorf("layout sectors=%d leadout=%d tracks=%v", d.Sectors(), d.LeadOut, d.Tracks)
	}
}

func TestPlainISOIsNotRaw(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "d.iso")
	os.WriteFile(p, make([]byte, 2048*20), 0o644)
	if _, err := Open(p, 20); err != ErrNotRaw {
		t.Fatalf("iso: err=%v, want ErrNotRaw", err)
	}
}

func TestCloneCDWithSub(t *testing.T) {
	dir := t.TempDir()
	n := 32
	var img, sub []byte
	for i := 0; i < n; i++ {
		s := mode1(i, 0x11)
		if i == 9 {
			s[2064] ^= 1 // corrupt stored EDC
		}
		img = append(img, s...)
		sb := make([]byte, 96)
		sb[12] = 0x41
		sb[13] = 1
		sb[14] = 1
		sb[20] = byte(i)
		sub = append(sub, sb...)
	}
	os.WriteFile(filepath.Join(dir, "c.img"), img, 0o644)
	os.WriteFile(filepath.Join(dir, "c.sub"), sub, 0o644)
	ccd := fmt.Sprintf("[CloneCD]\nVersion=3\n[Disc]\nTocEntries=2\nSessions=1\n[Entry 0]\nSession=1\nPoint=0xa2\nADR=0x01\nControl=0x04\nPLBA=%d\n[Entry 1]\nSession=1\nPoint=0x01\nADR=0x01\nControl=0x04\nPLBA=0\n[TRACK 1]\nMODE=1\n", n)
	p := filepath.Join(dir, "c.ccd")
	os.WriteFile(p, []byte(ccd), 0o644)
	d, err := Open(p, int64(n))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if !d.HasSubchannel() {
		t.Fatal("subchannel not found")
	}
	if q := d.Subchannel(7); q == nil || q[20] != 7 || q[12] != 0x41 {
		t.Fatalf("sub %x", q)
	}
	if d.BadCount() != 1 || !d.Bad(9) {
		t.Fatalf("bad count %d", d.BadCount())
	}
	if d.LeadOut != int64(n) || len(d.Tracks) != 1 || d.Tracks[0].Number != 1 {
		t.Fatalf("leadout %d tracks %v", d.LeadOut, d.Tracks)
	}
}

func TestAlcoholMDS(t *testing.T) {
	dir := t.TempDir()
	n := 20
	var mdf []byte
	for i := 0; i < n; i++ {
		s := mode1(i, 0x22)
		if i == 3 {
			s[500] ^= 0xff
		}
		mdf = append(mdf, s...)
	}
	os.WriteFile(filepath.Join(dir, "a.mdf"), mdf, 0o644)
	// Header 0x58, one session block 0x18, four data blocks (A0, A1, A2, track 1), index blocks.
	mds := make([]byte, 0x58+0x18+4*0x50+4*8)
	copy(mds, "MEDIA DESCRIPTOR")
	binary.LittleEndian.PutUint16(mds[0x14:], 1)
	binary.LittleEndian.PutUint32(mds[0x50:], 0x58)
	so := 0x58
	mds[so+0x0a] = 4
	binary.LittleEndian.PutUint32(mds[so+0x14:], uint32(so+0x18))
	db := so + 0x18
	for i, pt := range []byte{0xa0, 0xa1, 0xa2, 1} {
		o := db + i*0x50
		mds[o+4] = pt
		mds[o+2] = 0x14
	}
	lo := n + 150
	a2 := db + 2*0x50
	mds[a2+9], mds[a2+10], mds[a2+11] = byte(lo/(75*60)), byte((lo/75)%60), byte(lo%75)
	t1 := db + 3*0x50
	mds[t1] = 0xaa
	binary.LittleEndian.PutUint16(mds[t1+0x10:], 2352)
	idx := db + 4*0x50
	binary.LittleEndian.PutUint32(mds[t1+0x0c:], uint32(idx+3*8))
	binary.LittleEndian.PutUint32(mds[idx+3*8+4:], uint32(n))
	p := filepath.Join(dir, "a.mds")
	os.WriteFile(p, mds, 0o644)
	d, err := Open(p, int64(n))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if d.Sectors() != int64(n) || d.LeadOut != int64(n) {
		t.Fatalf("sectors %d leadout %d", d.Sectors(), d.LeadOut)
	}
	if d.BadCount() != 1 || !d.Bad(3) {
		t.Fatalf("bad count %d", d.BadCount())
	}
	if len(d.Tracks) != 1 || d.Tracks[0].Number != 1 || d.Tracks[0].Audio {
		t.Fatalf("tracks %v", d.Tracks)
	}
}
