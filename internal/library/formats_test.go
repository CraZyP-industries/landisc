package library

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, dir, name string, size int, header []byte) {
	t.Helper()
	b := make([]byte, size)
	copy(b, header)
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func fatHeader() []byte {
	h := make([]byte, 512)
	h[0] = 0xEB
	h[1] = 0x3C
	h[2] = 0x90
	copy(h[3:], "MSDOS5.0")
	binary.LittleEndian.PutUint16(h[11:], 512)
	h[510], h[511] = 0x55, 0xAA
	return h
}

func dc42(size int) []byte {
	b := make([]byte, size)
	b[0] = 4
	copy(b[1:], "Disk")
	binary.BigEndian.PutUint32(b[64:], uint32(size-84))
	b[82], b[83] = 0x01, 0x00
	return b
}

func scan(t *testing.T) map[string]Image {
	dir := t.TempDir()
	// Apple II
	write(t, dir, "apple2/game.nib", 232960, nil)
	write(t, dir, "apple2/game.woz", 240000, []byte("WOZ2\xff\n\r\n"))
	write(t, dir, "apple2/game.2mg", 143400, []byte("2IMG"))
	write(t, dir, "apple2/dos.do", 143360, nil)
	write(t, dir, "apple2/prodos.po", 143360, nil)
	write(t, dir, "apple2/flux.a2r", 1000, []byte("A2R3\xff\n\r\n"))
	write(t, dir, "apple2/old.dsk", 143360, nil)
	write(t, dir, "apple2/hd.hdv", 33554432, nil)
	// Commodore
	write(t, dir, "c64/disk.nib", 327680, []byte("MNIB-1541-RAW\x01"))
	write(t, dir, "c64/plain.nib", 35*32512, nil)
	write(t, dir, "c64/disk.d64", 174848, nil)
	write(t, dir, "c64/disk.g64", 200000, []byte("GCR-1541"))
	// .dsk variants
	write(t, dir, "cpc/game.dsk", 194816, []byte("MV - CPCEMU Disk-File\r\nDisk-Info\r\n"))
	write(t, dir, "cpc/ext.dsk", 194816, []byte("EXTENDED CPC DSK File\r\nDisk-Info\r\n"))
	write(t, dir, "dos/floppy.dsk", 1474560, fatHeader())
	// Classic Mac
	p := filepath.Join(dir, "mac/disk.dc42")
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, dc42(84+819200), 0o644)
	write(t, dir, "mac/install.toast", 100000, nil)
	write(t, dir, "mac/image.dmg", 100000, nil)
	write(t, dir, "mac/vol.hfv", 100000, nil)
	// Amiga, Atari
	write(t, dir, "amiga/wb.adf", 901120, []byte("DOS\x00"))
	write(t, dir, "amiga/game.ipf", 1000, []byte("CAPS"))
	write(t, dir, "atari/game.atr", 92176, []byte{0x96, 0x02})
	write(t, dir, "atari/prot.atx", 1000, []byte("AT8X"))
	write(t, dir, "atarist/game.stx", 1000, []byte("RSY\x00"))
	write(t, dir, "atarist/game.st", 737280, nil)
	// PC
	write(t, dir, "dos/disk.imd", 1000, []byte("IMD 1.18"))
	write(t, dir, "dos/disk.td0", 1000, []byte("TD"))
	write(t, dir, "dos/adv.td0", 1000, []byte("td"))
	write(t, dir, "dos/boot.ima", 1474560, fatHeader())
	write(t, dir, "dos/boot.img", 1474560, fatHeader())
	write(t, dir, "dos/big.img", 8<<20, nil)
	// Flux
	write(t, dir, "flux/disk.hfe", 1000, []byte("HXCPICFE"))
	write(t, dir, "flux/v3.hfe", 1000, []byte("HXCHFEV3"))
	write(t, dir, "flux/disk.scp", 1000, []byte("SCP"))
	// Optical
	write(t, dir, "dos/plain.iso", 100000, nil)
	write(t, dir, "dos/game.chd", 1000, []byte("MComprHD"))
	write(t, dir, "pc/set.cue", 100, []byte("FILE \"set.bin\" BINARY\n  TRACK 01 MODE1/2352\n"))
	write(t, dir, "pc/set.bin", 2352*20, nil)
	write(t, dir, "pc/standalone.bin", 2352*20, nil)
	write(t, dir, "pc/alc.mds", 1000, nil)
	write(t, dir, "pc/alc.mdf", 1000, nil)
	write(t, dir, "pc/lone.mdf", 1000, nil)
	write(t, dir, "pc/bw6.b6t", 1000, []byte("BWT5 STREAM SIGN"))
	write(t, dir, "pc/bw6.b6i", 1000, nil)
	write(t, dir, "pc/lone.b6i", 1000, nil)
	write(t, dir, "pc/bw5.b5t", 1000, []byte("BWT5 STREAM SIGN"))
	write(t, dir, "pc/bw5.b5i", 1000, nil)
	write(t, dir, "pc/clone.ccd", 100, []byte("[CloneCD]\n"))
	write(t, dir, "pc/clone.img", 1000, nil)
	write(t, dir, "pc/clone.sub", 1000, nil)
	write(t, dir, "notes.txt", 10, nil)

	lib := New(dir)
	if err := lib.Rescan(); err != nil {
		t.Fatal(err)
	}
	out := map[string]Image{}
	for _, im := range lib.List() {
		out[im.Path] = im
	}
	return out
}

func TestScanFormats(t *testing.T) {
	imgs := scan(t)
	cases := []struct {
		path, kind, format string
		optical, raw       bool
	}{
		{"apple2/game.nib", MediaFloppyNibble, "apple2-nib", false, false},
		{"apple2/game.woz", MediaFloppyNibble, "apple2-woz", false, false},
		{"apple2/game.2mg", MediaFloppy, "apple2-2mg", false, false},
		{"apple2/dos.do", MediaFloppy, "apple2-do", false, true},
		{"apple2/prodos.po", MediaFloppy, "apple2-po", false, true},
		{"apple2/flux.a2r", MediaFloppyFlux, "apple2-a2r", false, false},
		{"apple2/old.dsk", MediaFloppy, "apple2-dsk", false, true},
		{"apple2/hd.hdv", MediaDisk, "apple2-hdv", false, true},
		{"c64/disk.nib", MediaFloppyNibble, "c64-nib", false, false},
		{"c64/plain.nib", MediaFloppyNibble, "c64-nib", false, false},
		{"c64/disk.d64", MediaFloppy, "c64-d64", false, false},
		{"c64/disk.g64", MediaFloppyNibble, "c64-g64", false, false},
		{"cpc/game.dsk", MediaFloppy, "cpc-dsk", false, false},
		{"cpc/ext.dsk", MediaFloppy, "cpc-dsk", false, false},
		{"dos/floppy.dsk", MediaFloppy, "fat-floppy", false, true},
		{"mac/disk.dc42", MediaFloppy, "dc42", false, false},
		{"mac/install.toast", MediaOptical, "toast", true, false},
		{"mac/image.dmg", MediaOptical, "dmg", true, false},
		{"mac/vol.hfv", MediaDisk, "mac-hfv", false, false},
		{"amiga/wb.adf", MediaFloppy, "amiga-adf", false, true},
		{"amiga/game.ipf", MediaFloppyNibble, "ipf", false, false},
		{"atari/game.atr", MediaFloppy, "atari-atr", false, false},
		{"atari/prot.atx", MediaFloppy, "atari-atx", false, false},
		{"atarist/game.stx", MediaFloppy, "atarist-stx", false, false},
		{"atarist/game.st", MediaFloppy, "atarist-st", false, true},
		{"dos/disk.imd", MediaFloppy, "imd", false, false},
		{"dos/disk.td0", MediaFloppy, "td0", false, false},
		{"dos/adv.td0", MediaFloppy, "td0", false, false},
		{"dos/boot.ima", MediaFloppy, "fat-floppy", false, true},
		{"dos/boot.img", MediaFloppy, "fat-floppy", false, true},
		{"dos/big.img", MediaDisk, "disk-img", false, true},
		{"flux/disk.hfe", MediaFloppyFlux, "hxc-hfe", false, false},
		{"flux/v3.hfe", MediaFloppyFlux, "hxc-hfe", false, false},
		{"flux/disk.scp", MediaFloppyFlux, "supercard-pro", false, false},
		{"dos/plain.iso", MediaOptical, "iso9660", true, false},
		{"dos/game.chd", MediaOptical, "chd", true, false},
		{"pc/set.cue", MediaOptical, "cue-sheet", true, false},
		{"pc/standalone.bin", MediaOptical, "bin-optical", true, false},
		{"pc/alc.mds", MediaOptical, "mds", true, false},
		{"pc/lone.mdf", MediaOptical, "mdf", true, false},
		{"pc/bw6.b6t", MediaOptical, "b6t", true, false},
		{"pc/lone.b6i", MediaOptical, "b6i", true, false},
		{"pc/bw5.b5t", MediaOptical, "b5t", true, false},
		{"pc/clone.ccd", MediaOptical, "ccd", true, false},
	}
	for _, c := range cases {
		im, ok := imgs[c.path]
		if !ok {
			t.Errorf("%s: not indexed", c.path)
			continue
		}
		if im.MediaKind != c.kind || im.FormatID != c.format {
			t.Errorf("%s: got kind=%s format_id=%s, want %s/%s", c.path, im.MediaKind, im.FormatID, c.kind, c.format)
		}
		if im.Capabilities.OpticalSlot != c.optical || im.Capabilities.RawBlock != c.raw || !im.Capabilities.FileShare {
			t.Errorf("%s: caps %+v, want optical=%v raw=%v", c.path, im.Capabilities, c.optical, c.raw)
		}
		if im.Format == "" || len(im.Platforms) == 0 {
			t.Errorf("%s: missing format or platforms: %+v", c.path, im)
		}
	}
	for _, hidden := range []string{"pc/set.bin", "pc/alc.mdf", "pc/bw6.b6i", "pc/bw5.b5i", "pc/clone.img", "pc/clone.sub", "notes.txt"} {
		if _, ok := imgs[hidden]; ok {
			t.Errorf("%s should not be indexed separately", hidden)
		}
	}
	if im := imgs["apple2/game.nib"]; !contains(im.Platforms, "apple2") {
		t.Errorf("apple2 nib platforms %v", im.Platforms)
	}
	if im := imgs["c64/disk.nib"]; !contains(im.Platforms, "c64") {
		t.Errorf("c64 nib platforms %v", im.Platforms)
	}
	// Legacy fields stay as before: unreadable legacy images report "unknown".
	if im := imgs["dos/plain.iso"]; im.Format != "unknown" {
		t.Errorf("legacy format field changed: %q", im.Format)
	}
	if im := imgs["apple2/game.nib"]; im.Format != "apple2-nib" {
		t.Errorf("new format field: %q", im.Format)
	}
	if im := imgs["apple2/game.nib"]; im.Platform != "apple2" {
		t.Errorf("folder platform: %q", im.Platform)
	}
}

func TestRegistryComplete(t *testing.T) {
	want := []string{
		".iso", ".bin", ".cue", ".chd", ".mdf", ".mds", ".b6i", ".b6t", ".b5i", ".b5t", ".nrg", ".ccd", ".cdi", ".toast", ".cdr", ".dmg", ".cso", ".isz",
		".img", ".ima", ".vfd", ".flp", ".dsk", ".imd", ".td0", ".fdi", ".86f", ".xdf", ".dmf",
		".nib", ".nb2", ".woz", ".do", ".po", ".2mg", ".d13", ".hdv", ".edd", ".a2r",
		".dc42", ".image", ".smi", ".ndif", ".hfv", ".hfs",
		".d64", ".g64", ".d71", ".g71", ".d81", ".d80", ".d82", ".nbz",
		".adf", ".adz", ".dms", ".ipf", ".hdf",
		".atr", ".atx", ".xfd", ".dcm", ".pro", ".st", ".stx", ".msa", ".dim",
		".ssd", ".dsd", ".adl", ".trd", ".scl", ".d88", ".nfd", ".hdm", ".jv1", ".jv3", ".dmk",
		".hfe", ".scp", ".mfm", ".dfi", ".ufi", ".mdx", ".toc", ".ecm",
	}
	for _, e := range want {
		if !IsImageExtension(e) || !IsImageExtension(upper(e)) {
			t.Errorf("extension %s not supported", e)
		}
	}
	if got := len(SupportedExtensions()); got != len(want) {
		t.Errorf("extensions = %d, want %d: %v", got, len(want), SupportedExtensions())
	}
	for _, f := range SupportedFormats() {
		if !f.Capabilities.FileShare || f.Capabilities.OpticalSlot != (f.MediaKind == MediaOptical) {
			t.Errorf("%s %s: bad caps %+v", f.Extension, f.Name, f.Capabilities)
		}
	}
}

func upper(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - 32
		}
	}
	return string(b)
}

func TestHeaderHints(t *testing.T) {
	for ext, magic := range map[string]string{".woz": "WOZ1", ".2mg": "2IMG", ".a2r": "A2R2", ".hfe": "HXCPICFE", ".scp": "SCP", ".imd": "IMD ", ".td0": "td", ".g64": "GCR-1541", ".atx": "AT8X", ".ipf": "CAPS", ".chd": "MComprHD", ".b6t": "BWT5 STREAM SIGN", ".b5t": "BWT5 STREAM SIGN"} {
		if HeaderHint(ext, []byte(magic+"xxxx")) == "" {
			t.Errorf("%s magic %q not recognized", ext, magic)
		}
	}
}
