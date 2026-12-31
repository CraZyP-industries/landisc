package rip

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CraZyP-industries/landisc/internal/rawdisc"
)

func bcdB(x int) byte { return byte(x/10)<<4 | byte(x%10) }

func mode1(lba int) []byte {
	s := make([]byte, 2352)
	copy(s, syncPattern)
	f := lba + 150
	s[12], s[13], s[14], s[15] = bcdB(f/4500), bcdB((f/75)%60), bcdB(f%75), 1
	for i := 16; i < 2064; i++ {
		s[i] = byte(i + lba)
	}
	binary.LittleEndian.PutUint32(s[2064:], edc(s[:2064]))
	return s
}

func mode2f1(lba int) []byte {
	s := make([]byte, 2352)
	copy(s, syncPattern)
	f := lba + 150
	s[12], s[13], s[14], s[15] = bcdB(f/4500), bcdB((f/75)%60), bcdB(f%75), 2
	copy(s[16:24], []byte{0, 0, 0x08, 0, 0, 0, 0x08, 0})
	binary.LittleEndian.PutUint32(s[2072:], edc(s[16:2072]))
	return s
}

// fakeDrive is an in-memory SCSI drive.
type fakeDrive struct {
	profile  uint16
	cps      byte // DVD copyright protection system type
	tracks   [][3]int
	leadOut  int
	bad      map[int]bool
	noSub    bool
	dvdSize  int
	reads    int
	sectorFn func(lba int) []byte
}

func (f *fakeDrive) Close() error { return nil }

func (f *fakeDrive) Exec(cdb []byte, n int, out []byte) ([]byte, error) {
	switch cdb[0] {
	case 0x46:
		b := make([]byte, 8)
		binary.BigEndian.PutUint16(b[6:], f.profile)
		return b, nil
	case 0xad:
		if f.profile < 0x10 {
			return nil, &CommandError{Op: 0xad, Key: 5, ASC: 0x20}
		}
		b := make([]byte, 8)
		b[4] = f.cps
		return b, nil
	case 0x43:
		if cdb[2]&0x0f != 2 {
			return nil, errors.New("only full TOC")
		}
		b := []byte{0, 0, 1, 1}
		add := func(point byte, ctl byte, lba int) {
			m := lba + 150
			b = append(b, 1, 1<<4|ctl, 0, point, 0, 0, 0, 0, bcdB(m/4500), bcdB((m/75)%60), bcdB(m%75))
		}
		for _, t := range f.tracks {
			add(byte(t[0]), byte(t[1]), t[2])
		}
		add(0xa2, byte(f.tracks[len(f.tracks)-1][1]), f.leadOut)
		binary.BigEndian.PutUint16(b[0:], uint16(len(b)-2))
		return b, nil
	case 0xbe:
		f.reads++
		lba := int(int32(binary.BigEndian.Uint32(cdb[2:6])))
		cnt := int(cdb[6])<<16 | int(cdb[7])<<8 | int(cdb[8])
		sub := cdb[10]&7 == 1
		if sub && f.noSub {
			return nil, &CommandError{Op: 0xbe, Key: 5, ASC: 0x24}
		}
		var o []byte
		for i := 0; i < cnt; i++ {
			if f.bad[lba+i] {
				return nil, &CommandError{Op: 0xbe, Key: 3, ASC: 0x11}
			}
			s := f.sectorFn(lba + i)
			o = append(o, s...)
			if sub {
				raw := make([]byte, 96)
				for j := range raw {
					raw[j] = byte(lba + i + j)
				}
				o = append(o, raw...)
			}
		}
		return o, nil
	case 0x25:
		b := make([]byte, 8)
		binary.BigEndian.PutUint32(b[0:], uint32(f.dvdSize-1))
		binary.BigEndian.PutUint32(b[4:], 2048)
		return b, nil
	case 0xa8:
		lba := int(binary.BigEndian.Uint32(cdb[2:6]))
		cnt := int(binary.BigEndian.Uint32(cdb[6:10]))
		var o []byte
		for i := 0; i < cnt; i++ {
			if f.bad[lba+i] {
				return nil, &CommandError{Op: 0xa8, Key: 3, ASC: 0x11}
			}
			o = append(o, bytesRepeat(byte(lba+i), 2048)...)
		}
		return o, nil
	}
	return nil, &CommandError{Op: cdb[0], Key: 5, ASC: 0x20}
}

func bytesRepeat(b byte, n int) []byte {
	o := make([]byte, n)
	for i := range o {
		o[i] = b
	}
	return o
}

func TestParseFullTOC(t *testing.T) {
	f := &fakeDrive{tracks: [][3]int{{1, 4, 0}, {2, 0, 30}}, leadOut: 100}
	raw, _ := f.Exec([]byte{0x43, 0x02, 0x02, 0, 0, 0, 0, 0x10, 0x00, 0}, 4096, nil)
	if _, err := ParseFullTOC(raw); err != nil {
		t.Fatalf("parse: %v %x", err, raw)
	}
	toc, err := ReadFullTOC(f)
	if err != nil {
		t.Fatal(err)
	}
	if len(toc.Tracks) != 2 || toc.LeadOut != 100 || toc.Tracks[1].Start != 30 || !toc.Tracks[1].Audio() || toc.Tracks[0].Audio() {
		t.Fatalf("toc %+v", toc)
	}
	if toc.TrackAt(29).Number != 1 || toc.TrackAt(30).Number != 2 {
		t.Fatal("TrackAt")
	}
}

func TestParseTOCFormat0(t *testing.T) {
	b := []byte{0, 0x1a, 1, 2,
		0, 0x14, 1, 0, 0, 0, 2, 0,
		0, 0x10, 2, 0, 0, 0, 0x00, 0x20,
		0, 0x10, 0xaa, 0, 0, 0, 0, 100}
	toc, err := ParseTOC(b, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(toc.Tracks) != 2 || toc.LeadOut != 100 || toc.Tracks[1].Start != 32 || !toc.Tracks[1].Audio() {
		t.Fatalf("toc %+v", toc)
	}
}

func TestMarkUnreadableIsSeenByLanDisc(t *testing.T) {
	for _, tc := range []struct {
		name string
		s    []byte
		m    int
	}{{"mode1", mode1(5), 1}, {"mode2", mode2f1(5), 2}, {"blank", make([]byte, 2352), 1}, {"blank mode2", make([]byte, 2352), 2}} {
		if tc.name != "blank" && tc.name != "blank mode2" && rawdisc.SectorBad(tc.s, false) {
			t.Fatalf("%s: good sector reported bad", tc.name)
		}
		MarkUnreadable(tc.s, 5, tc.m)
		if !rawdisc.SectorBad(tc.s, false) {
			t.Errorf("%s: marked sector not seen as bad", tc.name)
		}
	}
	// A sector already stored with a bad EDC is left alone.
	s := mode1(7)
	s[100] ^= 1
	c := append([]byte(nil), s...)
	MarkUnreadable(s, 7, 1)
	if string(c) != string(s) {
		t.Error("already bad sector changed")
	}
}

func TestDeinterleaveSub(t *testing.T) {
	raw := make([]byte, 96)
	for i := range raw {
		raw[i] = byte(i * 7)
	}
	d := DeinterleaveSub(raw)
	for i := 0; i < 96; i++ {
		for ch := 0; ch < 8; ch++ {
			want := (raw[i] >> (7 - ch)) & 1
			got := (d[ch*12+i/8] >> (7 - i%8)) & 1
			if want != got {
				t.Fatalf("bit %d ch %d", i, ch)
			}
		}
	}
}

func mixedDrive() *fakeDrive {
	return &fakeDrive{profile: 0x08, tracks: [][3]int{{1, 4, 0}, {2, 0, 40}}, leadOut: 80, bad: map[int]bool{10: true},
		sectorFn: func(lba int) []byte {
			if lba >= 40 {
				return bytesRepeat(0x55, 2352)
			}
			return mode1(lba)
		}}
}

func TestRipMixedCDWithSubchannelAndBadSector(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "disc")
	res, err := Rip(mixedDrive(), Options{Output: base + ".cue", Retries: 2, Subchannel: true})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Subchannel || len(res.Unreadable) != 1 || res.Unreadable[0] != 10 || res.Sectors != 80 {
		t.Fatalf("result %+v", res)
	}
	cue, _ := os.ReadFile(base + ".cue")
	want := "FILE \"disc.bin\" BINARY\n  TRACK 01 MODE1/2352\n    INDEX 01 00:00:00\n  TRACK 02 AUDIO\n    INDEX 01 00:00:40\n"
	if string(cue) != want {
		t.Fatalf("cue:\n%s", cue)
	}
	st, _ := os.Stat(base + ".bin")
	if st.Size() != 80*2352 {
		t.Fatalf("bin size %d", st.Size())
	}
	st, _ = os.Stat(base + ".sub")
	if st.Size() != 80*96 {
		t.Fatalf("sub size %d", st.Size())
	}
	d, err := rawdisc.Open(base+".cue", 80)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if len(d.Tracks) != 2 || !d.Tracks[1].Audio || d.Tracks[1].Start != 40 {
		t.Fatalf("tracks %+v", d.Tracks)
	}
	if !d.Bad(10) || d.Bad(9) || d.Bad(11) {
		t.Fatal("bad sector map wrong")
	}
	if s, _, _ := d.RawSector(3); string(s) != string(mode1(3)) {
		t.Fatal("sector 3 differs")
	}
	if !d.HasSubchannel() {
		t.Fatal("no subchannel")
	}
	sub := d.Subchannel(4)
	raw := make([]byte, 96)
	for j := range raw {
		raw[j] = byte(4 + j)
	}
	if string(sub) != string(DeinterleaveSub(raw)) {
		t.Fatal("subchannel differs")
	}
}

func TestRipWithoutSubchannelSupport(t *testing.T) {
	f := mixedDrive()
	f.noSub = true
	base := filepath.Join(t.TempDir(), "d")
	res, err := Rip(f, Options{Output: base, Retries: 1, Subchannel: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Subchannel {
		t.Fatal("subchannel reported")
	}
	if _, err := os.Stat(base + ".sub"); err == nil {
		t.Fatal(".sub left behind")
	}
}

func TestRipAudioCD(t *testing.T) {
	f := &fakeDrive{profile: 0x08, tracks: [][3]int{{1, 0, 0}, {2, 0, 20}}, leadOut: 50, bad: map[int]bool{},
		sectorFn: func(lba int) []byte { return bytesRepeat(0x22, 2352) }}
	base := filepath.Join(t.TempDir(), "a")
	if _, err := Rip(f, Options{Output: base, Subchannel: false}); err != nil {
		t.Fatal(err)
	}
	cue, _ := os.ReadFile(base + ".cue")
	if !strings.Contains(string(cue), "TRACK 01 AUDIO") || !strings.Contains(string(cue), "TRACK 02 AUDIO") {
		t.Fatalf("cue %s", cue)
	}
}

func TestRipRefusesEncryptedDiscs(t *testing.T) {
	for _, f := range []*fakeDrive{{profile: 0x10, cps: 1}, {profile: 0x10, cps: 2}, {profile: 0x40}, {profile: 0x41}} {
		base := filepath.Join(t.TempDir(), "x")
		_, err := Rip(f, Options{Output: base})
		if !errors.Is(err, ErrProtected) {
			t.Errorf("profile %x cps %d: err %v", f.profile, f.cps, err)
		}
		if _, err := os.Stat(base + ".iso"); err == nil {
			t.Error("output written for encrypted disc")
		}
	}
}

func TestRipDataDVD(t *testing.T) {
	f := &fakeDrive{profile: 0x10, cps: 0, dvdSize: 40, bad: map[int]bool{7: true}}
	base := filepath.Join(t.TempDir(), "v")
	res, err := Rip(f, Options{Output: base + ".iso", Retries: 1})
	if err != nil {
		t.Fatal(err)
	}
	if res.Kind != "dvd" || len(res.Unreadable) != 1 {
		t.Fatalf("result %+v", res)
	}
	b, _ := os.ReadFile(base + ".iso")
	if len(b) != 40*2048 || b[3*2048] != 3 || b[7*2048] != 0 {
		t.Fatal("dvd image wrong")
	}
}
