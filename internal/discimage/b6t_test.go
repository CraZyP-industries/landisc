package discimage

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf16"

	"github.com/CraZyP-industries/landisc/internal/rawdisc"
)

func TestB6TOpensAndCooksISO(t *testing.T) {
	dir := t.TempDir()
	const pregap = 150
	negPregap := int32(-pregap)
	const n = 24
	const total = pregap + n

	// Build raw 2352-byte .b6i with 150-sector pregap and ISO 9660 PVD at cooked LBA 16.
	bcd := func(x int) byte { return byte((x/10)<<4 | x%10) }
	b6i := make([]byte, 0, total*2352)
	for i := 0; i < total; i++ {
		s := make([]byte, 2352)
		for j := 1; j < 11; j++ {
			s[j] = 0xff
		}
		f := i // dlba + 150 = (i - 150) + 150 = i
		s[12], s[13], s[14], s[15] = bcd(f/(75*60)), bcd((f/75)%60), bcd(f%75), 1
		if i-pregap == 16 {
			pvd := s[16:]
			pvd[0] = 1
			copy(pvd[1:6], "CD001")
			pvd[6] = 1
			copy(pvd[40:72], "B6TTEST                         ")
			binary.LittleEndian.PutUint32(pvd[80:], uint32(n))
		}
		binary.LittleEndian.PutUint32(s[2064:2068], rawdisc.EDC(s[:2064]))
		b6i = append(b6i, s...)
	}

	u16 := func(s string) []byte {
		u := utf16.Encode([]rune(s))
		out := make([]byte, len(u)*2)
		for i, c := range u {
			binary.LittleEndian.PutUint16(out[i*2:], c)
		}
		return out
	}

	var dbBuf bytes.Buffer
	binary.Write(&dbBuf, binary.LittleEndian, uint32(1))
	binary.Write(&dbBuf, binary.LittleEndian, uint32(0))
	var bl [52]byte
	binary.LittleEndian.PutUint32(bl[0:], 0xff000500)
	binary.LittleEndian.PutUint32(bl[4:], uint32(len(b6i)))
	binary.LittleEndian.PutUint32(bl[40:], uint32(negPregap))
	binary.LittleEndian.PutUint32(bl[44:], uint32(int32(total)))
	fn := u16("game.b6i")
	binary.LittleEndian.PutUint32(bl[48:], uint32(len(fn)))
	dbBuf.Write(bl[:])
	dbBuf.Write(fn)
	binary.Write(&dbBuf, binary.LittleEndian, uint32(0))

	var sessBuf bytes.Buffer
	binary.Write(&sessBuf, binary.LittleEndian, uint16(1))
	sessBuf.Write([]byte{4, 3})
	binary.Write(&sessBuf, binary.LittleEndian, int32(-pregap))
	binary.Write(&sessBuf, binary.LittleEndian, int32(n))
	binary.Write(&sessBuf, binary.LittleEndian, uint16(1))
	binary.Write(&sessBuf, binary.LittleEndian, uint16(1))
	lo := n + 150
	for _, tc := range [][5]byte{{0xa0, 4, 1, 0, 0}, {0xa1, 4, 1, 0, 0}, {0xa2, 4, byte(lo / (75 * 60)), byte((lo / 75) % 60), byte(lo % 75)}} {
		var e [64]byte
		e[10], e[11], e[12], e[18], e[19], e[20] = tc[1], 1, tc[0], tc[2], tc[3], tc[4]
		sessBuf.Write(e[:])
	}
	var tr [64]byte
	tr[0], tr[10], tr[11], tr[12], tr[19] = 2, 4, 1, 1, 2
	binary.LittleEndian.PutUint32(tr[22:], pregap)
	binary.LittleEndian.PutUint32(tr[42:], uint32(negPregap))
	binary.LittleEndian.PutUint32(tr[46:], uint32(int32(total)))
	binary.LittleEndian.PutUint32(tr[58:], 1)
	sessBuf.Write(tr[:])
	sessBuf.Write(make([]byte, 8))

	var b6t bytes.Buffer
	b6t.WriteString("BWT5 STREAM SIGN")
	var db1 [112]byte
	binary.LittleEndian.PutUint16(db1[32:], 0x08)
	binary.LittleEndian.PutUint16(db1[34:], 1)
	b6t.Write(db1[:])
	b6t.Write(make([]byte, 112))
	var db2 [20]byte
	binary.LittleEndian.PutUint32(db2[8:], uint32(dbBuf.Len()))
	binary.LittleEndian.PutUint32(db2[12:], uint32(sessBuf.Len()))
	b6t.Write(db2[:])
	b6t.Write(dbBuf.Bytes())
	b6t.Write(sessBuf.Bytes())
	binary.Write(&b6t, binary.LittleEndian, uint32(b6t.Len()+20))
	b6t.WriteString("BWT5 STREAM FOOT")

	p := filepath.Join(dir, "game.b6t")
	if err := os.WriteFile(p, b6t.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "game.b6i"), b6i, 0o644); err != nil {
		t.Fatal(err)
	}

	im, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer im.Close()
	if im.Label() != "B6TTEST" {
		t.Fatalf("label = %q format = %q", im.Label(), im.Format())
	}
	out := filepath.Join(dir, "disc.iso")
	if _, err := im.WriteCookedISO(out); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(out)
	if len(got) != n*2048 || string(got[16*2048+1:16*2048+6]) != "CD001" {
		t.Fatalf("cooked ISO mismatch: len=%d", len(got))
	}
}
