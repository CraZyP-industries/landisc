package discimage

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// TestCookedMDSOpens builds a tiny synthetic Alcohol 120% image whose MDF
// stores only 2048-byte Mode 1 user data, with an ISO 9660 descriptor.
func TestCookedMDSOpens(t *testing.T) {
	dir := t.TempDir()
	n := 24
	mdf := make([]byte, n*2048)
	pvd := mdf[16*2048:]
	pvd[0] = 1
	copy(pvd[1:6], "CD001")
	pvd[6] = 1
	copy(pvd[40:72], "MDSTEST                          ")
	binary.LittleEndian.PutUint32(pvd[80:], uint32(n))

	sessions := 1
	mds := make([]byte, 0x58+0x18+4*0x50+4*8+16+6)
	copy(mds, "MEDIA DESCRIPTOR")
	binary.LittleEndian.PutUint16(mds[0x14:], uint16(sessions))
	binary.LittleEndian.PutUint32(mds[0x50:], 0x58)
	mds[0x58+0x0a] = 4
	binary.LittleEndian.PutUint32(mds[0x58+0x14:], 0x70)
	db := 0x70
	extra := db + 4*0x50
	for i, pt := range []byte{0xa0, 0xa1, 0xa2, 1} {
		o := db + i*0x50
		mds[o+2] = 0x14
		mds[o+4] = pt
		binary.LittleEndian.PutUint32(mds[o+0x0c:], uint32(extra+i*8))
	}
	lo := n + 150
	a2 := db + 2*0x50
	mds[a2+9], mds[a2+10], mds[a2+11] = byte(lo/(75*60)), byte((lo/75)%60), byte(lo%75)
	t1 := db + 3*0x50
	mds[t1] = 0xaa
	binary.LittleEndian.PutUint16(mds[t1+0x10:], 2048)
	binary.LittleEndian.PutUint32(mds[extra+3*8+4:], uint32(n))
	p := filepath.Join(dir, "game.mds")
	if err := os.WriteFile(p, mds, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "game.mdf"), mdf, 0o644); err != nil {
		t.Fatal(err)
	}
	im, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer im.Close()
	if im.Label() != "MDSTEST" {
		t.Fatalf("label %q format %q", im.Label(), im.Format())
	}
	out := filepath.Join(dir, "disc.iso")
	if _, err := im.WriteCookedISO(out); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(out)
	if len(got) != len(mdf) || string(got[16*2048+1:16*2048+6]) != "CD001" {
		t.Fatalf("cooked view length %d", len(got))
	}
}
