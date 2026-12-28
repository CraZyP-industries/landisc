package discimage

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CraZyP-industries/landisc/internal/appledouble"
	"github.com/CraZyP-industries/landisc/internal/hfs/hfstest"
	"github.com/CraZyP-industries/landisc/internal/iso9660"
)

func makeISO(t *testing.T, path, label string, joliet bool) []byte {
	t.Helper()
	err := iso9660.BuildISO(path, []iso9660.BuildFile{
		{Path: "README.TXT", Data: []byte("hello from " + label)},
		{Path: "DATA/FILE.BIN", Data: []byte(strings.Repeat("x", 5000))},
	}, iso9660.BuildOptions{Label: label, Joliet: joliet})
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// rawify wraps 2048-byte sectors into 2352-byte sectors.
func rawify(iso []byte, mode2 bool) []byte {
	n := len(iso) / 2048
	out := make([]byte, n*2352)
	for i := 0; i < n; i++ {
		s := out[i*2352:]
		s[0] = 0
		for j := 1; j < 11; j++ {
			s[j] = 0xFF
		}
		if mode2 {
			s[15] = 2
			copy(s[24:], iso[i*2048:(i+1)*2048])
		} else {
			s[15] = 1
			copy(s[16:], iso[i*2048:(i+1)*2048])
		}
	}
	return out
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("%s: %v", p, err)
	}
	return string(b)
}

func TestCueModes(t *testing.T) {
	dir := t.TempDir()
	iso := makeISO(t, filepath.Join(dir, "src.iso"), "CUEDISC", true)
	cases := []struct {
		name string
		mode string
		data []byte
	}{
		{"m1-2048", "MODE1/2048", iso},
		{"m1-2352", "MODE1/2352", rawify(iso, false)},
		{"m2-2352", "MODE2/2352", rawify(iso, true)},
	}
	for _, c := range cases {
		sub := filepath.Join(dir, c.name)
		os.MkdirAll(sub, 0o755)
		os.WriteFile(filepath.Join(sub, "Game.BIN"), c.data, 0o644)
		// lower-case reference to test case-insensitive lookup
		cue := "FILE \"game.bin\" BINARY\n  TRACK 01 " + c.mode + "\n    INDEX 01 00:00:00\n"
		cp := filepath.Join(sub, "game.cue")
		os.WriteFile(cp, []byte(cue), 0o644)
		im, err := Open(cp)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if im.Label() != "CUEDISC" || !strings.HasPrefix(im.Format(), "bin/cue ") {
			t.Errorf("%s: label %q format %q", c.name, im.Label(), im.Format())
		}
		out := t.TempDir()
		if _, _, err := im.ExtractPC(out, Options{}); err != nil {
			t.Fatalf("%s extract: %v", c.name, err)
		}
		if got := readFile(t, filepath.Join(out, "README.TXT")); got != "hello from CUEDISC" {
			t.Errorf("%s: %q", c.name, got)
		}
		if got := readFile(t, filepath.Join(out, "DATA", "FILE.BIN")); len(got) != 5000 {
			t.Errorf("%s: file size %d", c.name, len(got))
		}
		im.Close()
	}
}

func TestCueMixedModeAndMultiFile(t *testing.T) {
	dir := t.TempDir()
	iso := makeISO(t, filepath.Join(dir, "src.iso"), "MIXED", false)
	raw := rawify(iso, false)
	audio := make([]byte, 75*2352) // 1 second of silence
	// single file: data track then audio track
	os.WriteFile(filepath.Join(dir, "mixed.bin"), append(append([]byte(nil), raw...), audio...), 0o644)
	frames := len(raw) / 2352
	msf := func(f int) string {
		return string([]byte{}) + pad(f/(75*60)) + ":" + pad((f/75)%60) + ":" + pad(f%75)
	}
	cue := "FILE \"mixed.bin\" BINARY\n  TRACK 01 MODE1/2352\n    INDEX 01 00:00:00\n  TRACK 02 AUDIO\n    INDEX 00 " + msf(frames-10) + "\n    INDEX 01 " + msf(frames) + "\n"
	os.WriteFile(filepath.Join(dir, "mixed.cue"), []byte(cue), 0o644)
	im, err := Open(filepath.Join(dir, "mixed.cue"))
	if err != nil {
		t.Fatal(err)
	}
	if im.AudioTracks() != 1 || !strings.Contains(im.Format(), "+1 audio") {
		t.Errorf("audio tracks %d format %q", im.AudioTracks(), im.Format())
	}
	out := t.TempDir()
	if _, _, err := im.ExtractPC(out, Options{}); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(out, "README.TXT")); got != "hello from MIXED" {
		t.Errorf("mixed: %q", got)
	}
	im.Close()

	// multi-file: data in track01.bin, audio in track02.bin
	os.WriteFile(filepath.Join(dir, "track01.bin"), raw, 0o644)
	os.WriteFile(filepath.Join(dir, "track02.bin"), audio, 0o644)
	cue = "FILE \"track01.bin\" BINARY\n  TRACK 01 MODE1/2352\n    INDEX 01 00:00:00\nFILE \"track02.bin\" BINARY\n  TRACK 02 AUDIO\n    INDEX 00 00:00:00\n    INDEX 01 00:02:00\n"
	os.WriteFile(filepath.Join(dir, "multi.cue"), []byte(cue), 0o644)
	im, err = Open(filepath.Join(dir, "multi.cue"))
	if err != nil {
		t.Fatal(err)
	}
	out = t.TempDir()
	if _, _, err := im.ExtractPC(out, Options{}); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(out, "DATA", "FILE.BIN")); len(got) != 5000 {
		t.Errorf("multi size %d", len(got))
	}
	im.Close()
}

func pad(n int) string {
	if n < 10 {
		return "0" + string(rune('0'+n))
	}
	return string(rune('0'+n/10)) + string(rune('0'+n%10))
}

func TestStandaloneRawBin(t *testing.T) {
	dir := t.TempDir()
	iso := makeISO(t, filepath.Join(dir, "src.iso"), "RAWBIN", false)
	p := filepath.Join(dir, "raw.bin")
	os.WriteFile(p, rawify(iso, true), 0o644)
	im, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer im.Close()
	if im.Label() != "RAWBIN" || !strings.Contains(im.Format(), "mode2/2352") {
		t.Errorf("label %q format %q", im.Label(), im.Format())
	}
}

// ---- UDF ----

const (
	udfSectors   = 512
	udfPartStart = 300
)

func tag(id uint16) []byte {
	s := make([]byte, 2048)
	binary.LittleEndian.PutUint16(s[0:], id)
	binary.LittleEndian.PutUint16(s[2:], 3)
	return s
}

func longAD(b []byte, length, lbn uint32, part uint16) {
	binary.LittleEndian.PutUint32(b[0:], length)
	binary.LittleEndian.PutUint32(b[4:], lbn)
	binary.LittleEndian.PutUint16(b[8:], part)
}

func fid(name string, lbn uint32, flags byte, dir bool) []byte {
	il := 0
	if name != "" {
		il = 1 + len(name)
	}
	rec := make([]byte, (38+il+3)&^3)
	binary.LittleEndian.PutUint16(rec[0:], 0x101)
	binary.LittleEndian.PutUint16(rec[2:], 3)
	binary.LittleEndian.PutUint16(rec[16:], 1)
	rec[18] = flags
	if dir {
		rec[18] |= 0x02
	}
	rec[19] = byte(il)
	longAD(rec[20:], 2048, lbn, 0)
	if il > 0 {
		rec[38] = 8
		copy(rec[39:], name)
	}
	return rec
}

func fe(fileType byte, size uint64, lbn uint32) []byte {
	s := tag(0x105)
	binary.LittleEndian.PutUint16(s[20:], 4)
	s[27] = fileType
	binary.LittleEndian.PutUint64(s[56:], size)
	binary.LittleEndian.PutUint32(s[172:], 8)
	binary.LittleEndian.PutUint32(s[176:], uint32(size))
	binary.LittleEndian.PutUint32(s[180:], lbn)
	return s
}

// buildUDF makes a small UDF 1.02 image: root with README.TXT, DATA/HELLO.TXT.
func buildUDF(label string) []byte {
	img := make([]byte, udfSectors*2048)
	put := func(lba int, b []byte) { copy(img[lba*2048:], b) }
	part := func(lbn int, b []byte) { put(udfPartStart+lbn, b) }
	// VRS
	for i, id := range []string{"BEA01", "NSR02", "TEA01"} {
		s := make([]byte, 2048)
		copy(s[1:], id)
		put(16+i, s)
	}
	put(32, tag(1)) // PVD
	pd := tag(5)
	binary.LittleEndian.PutUint32(pd[188:], udfPartStart)
	binary.LittleEndian.PutUint32(pd[192:], 100)
	put(33, pd)
	lvd := tag(6)
	lvd[84] = 8
	copy(lvd[85:], label)
	lvd[84+127] = byte(1 + len(label))
	binary.LittleEndian.PutUint32(lvd[212:], 2048)
	copy(lvd[217:], "*OSTA UDF Compliant")
	binary.LittleEndian.PutUint16(lvd[240:], 0x0102)
	longAD(lvd[248:], 2048, 0, 0)
	binary.LittleEndian.PutUint32(lvd[264:], 6)
	binary.LittleEndian.PutUint32(lvd[268:], 1)
	lvd[440] = 1
	lvd[441] = 6
	binary.LittleEndian.PutUint16(lvd[442:], 1)
	put(34, lvd)
	put(35, tag(8))
	avdp := tag(2)
	binary.LittleEndian.PutUint32(avdp[16:], 4*2048)
	binary.LittleEndian.PutUint32(avdp[20:], 32)
	put(256, avdp)

	fsd := tag(0x100)
	longAD(fsd[400:], 2048, 1, 0)
	part(0, fsd)

	rootFids := append(fid("", 1, 0x08, true), fid("README.TXT", 3, 0, false)...)
	rootFids = append(rootFids, fid("DATA", 5, 0, true)...)
	part(1, fe(4, uint64(len(rootFids)), 2))
	part(2, rootFids)
	part(3, fe(5, 9, 4))
	part(4, []byte("udf hello"))
	dirFids := append(fid("", 1, 0x08, true), fid("HELLO.TXT", 6, 0, false)...)
	part(5, fe(4, uint64(len(dirFids)), 7))
	part(7, dirFids)
	part(6, fe(5, 11, 8))
	part(8, []byte("nested file"))
	return img
}

func TestUDF(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "dvd.iso")
	os.WriteFile(p, buildUDF("UDFLABEL"), 0o644)
	im, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer im.Close()
	if !strings.HasPrefix(im.Format(), "udf") || im.Label() != "UDFLABEL" {
		t.Errorf("format %q label %q", im.Format(), im.Label())
	}
	out := t.TempDir()
	if _, _, err := im.ExtractPC(out, Options{}); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(out, "README.TXT")); got != "udf hello" {
		t.Errorf("readme %q", got)
	}
	if got := readFile(t, filepath.Join(out, "DATA", "HELLO.TXT")); got != "nested file" {
		t.Errorf("nested %q", got)
	}
}

// ---- HFS hybrid ----

func macNodes() []hfstest.FixtureNode {
	var app [32]byte
	copy(app[0:], "APPLsyst")
	app[8] = 0x20
	var doc [32]byte
	copy(doc[0:], "TEXTttxt")
	return []hfstest.FixtureNode{
		{Parent: 2, Name: "My App", ID: 16, Data: []byte("data fork"), Rsrc: []byte("resource fork!"), Finder: app},
		{Parent: 2, Name: "Docs", ID: 17, Dir: true},
		{Parent: 17, Name: "Read Me", ID: 18, Data: []byte("hello mac"), Finder: doc},
	}
}

func checkMacView(t *testing.T, mac string) {
	t.Helper()
	if got := readFile(t, filepath.Join(mac, "My App")); got != "data fork" {
		t.Errorf("data fork %q", got)
	}
	f, r, err := appledouble.Parse([]byte(readFile(t, filepath.Join(mac, "._My App"))))
	if err != nil || string(r) != "resource fork!" || string(f[0:8]) != "APPLsyst" || f[8] != 0x20 {
		t.Errorf("sidecar: %v rsrc %q finder %q", err, r, f[:10])
	}
	if got := readFile(t, filepath.Join(mac, "Docs", "Read Me")); got != "hello mac" {
		t.Errorf("read me %q", got)
	}
	if _, err := os.Stat(filepath.Join(mac, "Docs", "._Read Me")); err != nil {
		t.Errorf("finder-info sidecar missing: %v", err)
	}
}

func TestHybridMacView(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "hybrid.iso")
	iso := makeISO(t, p, "HYBRID", true)
	h := hfstest.BuildClassicFixture("Hybrid Mac", macNodes())
	if len(h) > 16*2048 {
		t.Fatalf("fixture too big: %d", len(h))
	}
	copy(iso[:len(h)], h)
	os.WriteFile(p, iso, 0o644)
	im, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer im.Close()
	if !im.IsMac() || im.Format() != "iso9660+joliet+hfs-hybrid" || im.Label() != "HYBRID" {
		t.Errorf("mac %v format %q label %q", im.IsMac(), im.Format(), im.Label())
	}
	pc := t.TempDir()
	if _, _, err := im.ExtractPC(pc, Options{}); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(pc, "README.TXT")); got != "hello from HYBRID" {
		t.Errorf("pc view %q", got)
	}
	mac := t.TempDir()
	if _, _, err := im.ExtractMac(mac, Options{AppleDouble: true}); err != nil {
		t.Fatal(err)
	}
	checkMacView(t, mac)
}

func TestHFSOnlyAndPlus(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "mac.img")
	os.WriteFile(p, hfstest.BuildPlusFixture("Plus Mac", macNodes(), "H+"), 0o644)
	im, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer im.Close()
	if im.Format() != "hfs+" || im.Label() != "Plus Mac" || im.Platform() != "mac" {
		t.Errorf("format %q label %q", im.Format(), im.Label())
	}
	// HFS-only: PC view gets data forks so PC clients can still read files
	pc := t.TempDir()
	if _, _, err := im.ExtractPC(pc, Options{}); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(pc, "My App")); got != "data fork" {
		t.Errorf("pc %q", got)
	}
	if _, err := os.Stat(filepath.Join(pc, "._My App")); err == nil {
		t.Error("PC view should not contain AppleDouble sidecars")
	}
	mac := t.TempDir()
	if _, _, err := im.ExtractMac(mac, Options{AppleDouble: true}); err != nil {
		t.Fatal(err)
	}
	checkMacView(t, mac)
	// AppleDouble disabled
	mac2 := t.TempDir()
	if _, _, err := im.ExtractMac(mac2, Options{AppleDouble: false}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(mac2, "._My App")); err == nil {
		t.Error("sidecar written although disabled")
	}
}

func TestMacCue(t *testing.T) {
	dir := t.TempDir()
	h := hfstest.BuildClassicFixture("Cue Mac", macNodes())
	// pad to whole sectors and wrap as MODE1/2352
	for len(h)%2048 != 0 {
		h = append(h, 0)
	}
	os.WriteFile(filepath.Join(dir, "mac.bin"), rawify(h, false), 0o644)
	os.WriteFile(filepath.Join(dir, "mac.cue"), []byte(`FILE "mac.bin" BINARY
  TRACK 01 MODE1/2352
    INDEX 01 00:00:00
`), 0o644)
	im, err := Open(filepath.Join(dir, "mac.cue"))
	if err != nil {
		t.Fatal(err)
	}
	defer im.Close()
	if !im.IsMac() || !strings.Contains(im.Format(), "hfs") {
		t.Errorf("format %q", im.Format())
	}
	mac := t.TempDir()
	if _, _, err := im.ExtractMac(mac, Options{AppleDouble: true}); err != nil {
		t.Fatal(err)
	}
	checkMacView(t, mac)
}
