// Format registry: recognizes retro optical, floppy, nibble/bitstream, flux
// and hard-disk image formats by extension, file size and header magic.
package library

import (
	"encoding/binary"
	"path/filepath"
	"sort"
	"strings"
)

// Media kinds reported in Image.MediaKind.
const (
	MediaOptical      = "optical"
	MediaFloppy       = "floppy"
	MediaFloppyNibble = "floppy_nibble"
	MediaFloppyFlux   = "floppy_flux"
	MediaDisk         = "disk"
)

// Capabilities describes how LanDisc can serve an image.
type Capabilities struct {
	// OpticalSlot is true when the image is optical media that may be loaded
	// into a CD/DVD slot.
	OpticalSlot bool `json:"optical_slot"`
	// RawBlock is true for headerless images made of 512-byte sectors, which
	// block servers such as NetDrive can serve directly.
	RawBlock bool `json:"raw_block"`
	// FileShare is always true: every image can be served as a raw file over
	// HTTP, SMB or AFP for emulators and hardware floppy emulators.
	FileShare bool `json:"file_share"`
}

// FormatInfo is one supported format variant.
type FormatInfo struct {
	Extension    string       `json:"extension"`
	Name         string       `json:"name"`
	Description  string       `json:"description"`
	MediaKind    string       `json:"media_kind"`
	Platforms    []string     `json:"platforms"`
	Capabilities Capabilities `json:"capabilities"`
	Descriptor   bool         `json:"descriptor,omitempty"` // companion sheet such as .cue, .mds, .ccd
}

func caps(kind string, raw bool) Capabilities {
	return Capabilities{OpticalSlot: kind == MediaOptical, RawBlock: raw, FileShare: true}
}

func fi(ext, name, desc, kind string, raw bool, plats ...string) FormatInfo {
	return FormatInfo{Extension: ext, Name: name, Description: desc, MediaKind: kind, Platforms: plats, Capabilities: caps(kind, raw)}
}

var (
	pc     = []string{"dos", "win31", "win9x"}
	pcAll  = []string{"dos", "win31", "win9x", "windows", "linux"}
	a2     = []string{"apple2"}
	mac    = []string{"classic-mac"}
	c64    = []string{"c64"}
	amiga  = []string{"amiga"}
	atari8 = []string{"atari8"}
	st     = []string{"atarist"}
)

// registry lists every supported extension. The first entry for an extension
// is its default when sniffing cannot tell variants apart.
var registry = func() []FormatInfo {
	r := []FormatInfo{
		// Optical
		fi(".iso", "iso9660", "ISO 9660 / UDF / HFS optical image", MediaOptical, false, pcAll...),
		fi(".bin", "bin-optical", "Raw optical track (2048/2352-byte sectors), usually with a .cue sheet", MediaOptical, false, pcAll...),
		fi(".cue", "cue-sheet", "CUE sheet describing a BIN/ISO optical image", MediaOptical, false, pcAll...),
		fi(".chd", "chd", "MAME Compressed Hunks of Data (CD/DVD/hard disk)", MediaOptical, false, pcAll...),
		fi(".mdf", "mdf", "Alcohol 120% media image", MediaOptical, false, pcAll...),
		fi(".mds", "mds", "Alcohol 120% descriptor", MediaOptical, false, pcAll...),
		fi(".mdx", "mdx", "DAEMON Tools Media Data eXtended image", MediaOptical, false, pcAll...),
		fi(".b6i", "b6i", "BlindWrite 6 media image", MediaOptical, false, pcAll...),
		fi(".b6t", "b6t", "BlindWrite 6 descriptor", MediaOptical, false, pcAll...),
		fi(".b5i", "b5i", "BlindWrite 5 media image", MediaOptical, false, pcAll...),
		fi(".b5t", "b5t", "BlindWrite 5 descriptor", MediaOptical, false, pcAll...),
		fi(".nrg", "nrg", "Nero Burning ROM image", MediaOptical, false, pcAll...),
		fi(".ccd", "ccd", "CloneCD descriptor", MediaOptical, false, pcAll...),
		fi(".cdi", "cdi", "DiscJuggler image", MediaOptical, false, pcAll...),
		fi(".toc", "cdrdao-toc", "cdrdao TOC descriptor", MediaOptical, false, pcAll...),
		fi(".ecm", "ecm", "Error Code Modeler optical image", MediaOptical, false, pcAll...),
		fi(".toast", "toast", "Roxio Toast optical image", MediaOptical, false, "classic-mac", "dos", "win9x"),
		fi(".cdr", "cdr", "Classic Mac / DiscJuggler / raw optical image", MediaOptical, false, "classic-mac", "dos", "win9x"),
		fi(".dmg", "dmg", "Apple UDIF disk image", MediaOptical, false, "classic-mac", "macos"),
		fi(".cso", "cso", "Compressed ISO (CISO)", MediaOptical, false, pcAll...),
		fi(".isz", "isz", "Compressed ISO (UltraISO)", MediaOptical, false, pcAll...),

		// PC / x86 floppy
		fi(".img", "fat-floppy", "Raw sector image (PC floppy, or optical/hard disk)", MediaFloppy, true, pc...),
		fi(".ima", "fat-floppy", "Raw PC floppy image", MediaFloppy, true, pc...),
		fi(".vfd", "fat-floppy", "Virtual floppy disk (raw PC floppy)", MediaFloppy, true, pc...),
		fi(".flp", "fat-floppy", "Raw PC floppy image", MediaFloppy, true, pc...),
		fi(".dsk", "fat-floppy", "Raw PC floppy image", MediaFloppy, true, pc...),
		fi(".imd", "imd", "ImageDisk image", MediaFloppy, false, pc...),
		fi(".td0", "td0", "TeleDisk image", MediaFloppy, false, pc...),
		fi(".fdi", "fdi", "Formatted Disk Image", MediaFloppy, false, "dos", "zx-spectrum", "amstrad-cpc", "msx"),
		fi(".86f", "86f", "86Box floppy image", MediaFloppy, false, pc...),
		fi(".xdf", "xdf", "IBM XDF / Superformatted floppy image", MediaFloppy, true, pc...),
		fi(".dmf", "dmf", "Microsoft Distribution Media Format floppy", MediaFloppy, true, pc...),

		// Apple II
		fi(".nib", "apple2-nib", "Apple II raw GCR nibble image (232960 bytes)", MediaFloppyNibble, false, a2...),
		fi(".nb2", "apple2-nb2", "Apple II nibble image with timing bits", MediaFloppyNibble, false, a2...),
		fi(".woz", "apple2-woz", "Apple II WOZ bitstream image", MediaFloppyNibble, false, a2...),
		fi(".do", "apple2-do", "Apple II DOS 3.3 order sector image", MediaFloppy, true, a2...),
		fi(".po", "apple2-po", "Apple II ProDOS order sector image", MediaFloppy, true, a2...),
		fi(".2mg", "apple2-2mg", "Apple II 2IMG sector image", MediaFloppy, false, a2...),
		fi(".d13", "apple2-d13", "Apple II 13-sector DOS 3.2 image", MediaFloppy, false, a2...),
		fi(".hdv", "apple2-hdv", "Apple II ProDOS hard-disk image", MediaDisk, true, a2...),
		fi(".edd", "apple2-edd", "Apple II Essential Data Duplicator nibble image", MediaFloppyNibble, false, a2...),
		fi(".a2r", "apple2-a2r", "Applesauce A2R flux image", MediaFloppyFlux, false, a2...),

		// Classic Mac
		fi(".dc42", "dc42", "Disk Copy 4.2 image", MediaFloppy, false, mac...),
		fi(".image", "mac-diskcopy", "Disk Copy 4.2 or raw Mac floppy image", MediaFloppy, false, mac...),
		fi(".smi", "mac-smi", "Self Mounting Image (Classic Mac)", MediaDisk, false, mac...),
		fi(".ndif", "mac-ndif", "NDIF disk image (Classic Mac)", MediaDisk, false, mac...),
		fi(".hfv", "mac-hfv", "HFS volume file (Basilisk II / SheepShaver)", MediaDisk, false, mac...),
		fi(".hfs", "mac-hfs", "Raw HFS volume image", MediaDisk, false, mac...),

		// Commodore
		fi(".d64", "c64-d64", "Commodore 1541 disk image", MediaFloppy, false, c64...),
		fi(".g64", "c64-g64", "Commodore 1541 GCR bitstream image", MediaFloppyNibble, false, c64...),
		fi(".d71", "c128-d71", "Commodore 1571 disk image", MediaFloppy, false, "c128", "c64"),
		fi(".g71", "c128-g71", "Commodore 1571 GCR bitstream image", MediaFloppyNibble, false, "c128", "c64"),
		fi(".d81", "c1581-d81", "Commodore 1581 disk image", MediaFloppy, true, "c64", "c128"),
		fi(".d80", "cbm-d80", "Commodore 8050 disk image", MediaFloppy, false, "commodore-pet"),
		fi(".d82", "cbm-d82", "Commodore 8250 disk image", MediaFloppy, false, "commodore-pet"),
		fi(".nbz", "c64-nbz", "Compressed Commodore nibtools nibble image", MediaFloppyNibble, false, c64...),

		// Amiga
		fi(".adf", "amiga-adf", "AmigaDOS floppy image", MediaFloppy, true, amiga...),
		fi(".adz", "amiga-adz", "Gzip-compressed AmigaDOS floppy image", MediaFloppy, false, amiga...),
		fi(".dms", "amiga-dms", "DiskMasher compressed Amiga image", MediaFloppy, false, amiga...),
		fi(".ipf", "ipf", "SPS/CAPS IPF preserved image", MediaFloppyNibble, false, "amiga", "atarist", "amstrad-cpc"),
		fi(".hdf", "amiga-hdf", "Amiga hard-disk image", MediaDisk, true, amiga...),

		// Atari
		fi(".atr", "atari-atr", "Atari 8-bit disk image", MediaFloppy, false, atari8...),
		fi(".atx", "atari-atx", "Atari 8-bit VAPI protected image", MediaFloppy, false, atari8...),
		fi(".xfd", "atari-xfd", "Atari 8-bit raw sector image", MediaFloppy, false, atari8...),
		fi(".dcm", "atari-dcm", "Atari 8-bit DiskComm compressed image", MediaFloppy, false, atari8...),
		fi(".pro", "atari-pro", "Atari 8-bit APE ProSystem protected image", MediaFloppy, false, atari8...),
		fi(".st", "atarist-st", "Atari ST raw floppy image", MediaFloppy, true, st...),
		fi(".stx", "atarist-stx", "Atari ST Pasti protected image", MediaFloppy, false, st...),
		fi(".msa", "atarist-msa", "Atari ST Magic Shadow Archiver image", MediaFloppy, false, st...),
		fi(".dim", "atarist-dim", "Atari ST FastCopy PRO image", MediaFloppy, false, st...),

		// Other 8/16-bit machines
		fi(".ssd", "acorn-ssd", "BBC Micro / Acorn single-sided DFS image", MediaFloppy, false, "bbc", "acorn"),
		fi(".dsd", "acorn-dsd", "BBC Micro / Acorn double-sided DFS image", MediaFloppy, false, "bbc", "acorn"),
		fi(".adl", "acorn-adl", "Acorn ADFS large floppy image", MediaFloppy, false, "acorn", "archimedes"),
		fi(".trd", "zx-trd", "ZX Spectrum TR-DOS image", MediaFloppy, false, "zx-spectrum"),
		fi(".scl", "zx-scl", "ZX Spectrum SCL file image", MediaFloppy, false, "zx-spectrum"),
		fi(".d88", "pc98-d88", "NEC PC-88/PC-98 D88 image", MediaFloppy, false, "pc98", "pc88", "x1"),
		fi(".nfd", "x68k-nfd", "Sharp X68000 NFD image", MediaFloppy, false, "x68000"),
		fi(".hdm", "pc98-hdm", "NEC PC-98 raw floppy image", MediaFloppy, true, "pc98"),
		fi(".jv1", "trs80-jv1", "TRS-80 JV1 image", MediaFloppy, false, "trs80"),
		fi(".jv3", "trs80-jv3", "TRS-80 JV3 image", MediaFloppy, false, "trs80"),
		fi(".dmk", "dmk", "TRS-80 / CoCo DMK image", MediaFloppy, false, "trs80", "coco", "msx"),

		// Flux and hardware floppy emulators
		fi(".hfe", "hxc-hfe", "HxC / FlashFloppy HFE bitstream image", MediaFloppyFlux, false, "gotek", "flashfloppy", "dos", "amiga", "atarist"),
		fi(".scp", "supercard-pro", "SuperCard Pro flux image", MediaFloppyFlux, false, "dos", "amiga", "atarist", "c64", "apple2"),
		fi(".mfm", "kryoflux-mfm", "KryoFlux MFM stream or HxC MFM image", MediaFloppyFlux, false, "dos", "amiga", "atarist"),
		fi(".dfi", "discferret-dfi", "DiscFerret flux image", MediaFloppyFlux, false, "dos", "amiga", "c64"),
		fi(".ufi", "ufi", "UFI flux image", MediaFloppyFlux, false, "dos", "amiga", "atarist"),
	}
	for i := range r {
		switch r[i].Extension {
		case ".cue", ".mds", ".ccd", ".b6t", ".b5t", ".toc":
			r[i].Descriptor = true
		}
	}
	// Overloaded-extension variants, listed after their defaults.
	extra := []FormatInfo{
		fi(".nib", "c64-nib", "Commodore nibtools nibble image", MediaFloppyNibble, false, c64...),
		fi(".dsk", "apple2-dsk", "Apple II 5.25-inch sector image (140K)", MediaFloppy, true, a2...),
		fi(".dsk", "cpc-dsk", "Amstrad CPC / ZX Spectrum +3 DSK image", MediaFloppy, false, "amstrad-cpc", "zx-spectrum"),
		fi(".dsk", "pc98-dsk", "NEC PC-98 D88 image", MediaFloppy, false, "pc98"),
		fi(".img", "optical-img", "Optical image (ISO 9660 / UDF / HFS)", MediaOptical, false, pcAll...),
		fi(".img", "clonecd-img", "CloneCD data track", MediaOptical, false, pcAll...),
		fi(".img", "disk-img", "Raw hard-disk image", MediaDisk, true, pcAll...),
		fi(".image", "mac-raw-floppy", "Raw Classic Mac floppy image", MediaFloppy, true, mac...),
	}
	return append(r, extra...)
}()

var byExt = func() map[string][]FormatInfo {
	m := map[string][]FormatInfo{}
	for _, f := range registry {
		m[f.Extension] = append(m[f.Extension], f)
	}
	return m
}()

// SupportedFormats returns every supported format variant, sorted by extension.
func SupportedFormats() []FormatInfo {
	out := append([]FormatInfo(nil), registry...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Extension < out[j].Extension })
	return out
}

// SupportedExtensions returns the sorted list of recognized file extensions.
func SupportedExtensions() []string {
	var out []string
	for e := range byExt {
		out = append(out, e)
	}
	sort.Strings(out)
	return out
}

// IsImageExtension reports whether ext (like ".nib") is a recognized image extension.
func IsImageExtension(ext string) bool {
	_, ok := byExt[strings.ToLower(ext)]
	return ok
}

func variant(ext, name string) FormatInfo {
	for _, f := range byExt[ext] {
		if f.Name == name {
			return f
		}
	}
	return byExt[ext][0]
}

func has(h []byte, off int, magic string) bool {
	return off >= 0 && len(h) >= off+len(magic) && string(h[off:off+len(magic)]) == magic
}

func isFATBoot(h []byte) bool {
	if len(h) < 512 || h[510] != 0x55 || h[511] != 0xAA {
		return false
	}
	if h[0] != 0xEB && h[0] != 0xE9 {
		return false
	}
	bps := binary.LittleEndian.Uint16(h[11:13])
	return bps == 128 || bps == 256 || bps == 512 || bps == 1024
}

// floppySizes are common raw floppy image sizes (PC, PC-98, XDF, DMF).
var floppySizes = map[int64]bool{
	163840: true, 184320: true, 327680: true, 368640: true, 409600: true,
	655360: true, 737280: true, 819200: true, 1228800: true, 1261568: true,
	1474560: true, 1556480: true, 1720320: true, 1763328: true, 1884160: true,
	2949120: true, 1314816: true, 1689600: true, 1024000: true, 1265664: true,
	1280000: true, 1293312: true, 1250304: true, 1232896: true,
}

// Detect classifies a file by extension, size and the first bytes of its
// header (at most 512 bytes are used). ok is false for unknown extensions.
func Detect(name string, size int64, header []byte) (FormatInfo, bool) {
	ext := strings.ToLower(filepath.Ext(name))
	list, ok := byExt[ext]
	if !ok {
		return FormatInfo{}, false
	}
	if len(header) > 512 {
		header = header[:512]
	}
	h := header
	def := list[0]
	switch ext {
	case ".nib":
		if has(h, 0, "MNIB-1541-RAW") || has(h, 0, "MNIB") {
			return variant(ext, "c64-nib"), true
		}
		if size == 232960 {
			return variant(ext, "apple2-nib"), true
		}
		// Headerless nibtools dumps: 32512 bytes per track, 35-42 tracks,
		// optionally with half tracks.
		if size >= 30*32512 && size <= 84*32512+4096 {
			return variant(ext, "c64-nib"), true
		}
		return def, true
	case ".dsk":
		switch {
		case has(h, 0, "MV - CPC") || has(h, 0, "EXTENDED CPC DSK"):
			return variant(ext, "cpc-dsk"), true
		case size == 143360 || size == 143488:
			return variant(ext, "apple2-dsk"), true
		case isD88(h, size):
			return variant(ext, "pc98-dsk"), true
		case isFATBoot(h) || floppySizes[size]:
			return def, true
		case size == 819200:
			return variant(ext, "apple2-dsk"), true
		}
		return def, true
	case ".img":
		if isFATBoot(h) || floppySizes[size] {
			return def, true
		}
		if size <= 4<<20 {
			// Small non-FAT images: could be a raw Mac/other floppy; keep floppy.
			return def, true
		}
		return variant(ext, "disk-img"), true
	case ".image":
		if isDC42(h, size) {
			return def, true
		}
		if floppySizes[size] || size == 819200 || size == 409600 || size == 1474560 {
			return variant(ext, "mac-raw-floppy"), true
		}
		return def, true
	}
	return def, true
}

func isD88(h []byte, size int64) bool {
	if len(h) < 0x2b0 || (h[0x1a] != 0 && h[0x1a] != 0x10) {
		return false
	}
	ds := int64(binary.LittleEndian.Uint32(h[0x1c:0x20]))
	if ds != size || ds < 0x2b0 {
		return false
	}
	m := h[0x1b]
	return m == 0x00 || m == 0x10 || m == 0x20 || m == 0x30 || m == 0x40
}

func isDC42(h []byte, size int64) bool {
	if len(h) < 84 || h[82] != 0x01 || h[83] != 0x00 || h[0] > 63 {
		return false
	}
	data := int64(binary.BigEndian.Uint32(h[64:68]))
	tags := int64(binary.BigEndian.Uint32(h[68:72]))
	return data > 0 && 84+data+tags == size
}

// HeaderHint returns a short note when the header magic confirms the format,
// or "" when there is no known magic. It is informational.
func HeaderHint(ext string, h []byte) string {
	switch strings.ToLower(ext) {
	case ".woz":
		if has(h, 0, "WOZ1") || has(h, 0, "WOZ2") {
			return string(h[:4])
		}
	case ".2mg":
		if has(h, 0, "2IMG") {
			return "2IMG"
		}
	case ".a2r":
		if has(h, 0, "A2R2") || has(h, 0, "A2R3") {
			return string(h[:4])
		}
	case ".hfe":
		if has(h, 0, "HXCPICFE") || has(h, 0, "HXCHFEV3") {
			return "HXCHFE"
		}
	case ".scp":
		if has(h, 0, "SCP") {
			return "SCP"
		}
	case ".imd":
		if has(h, 0, "IMD ") {
			return "IMD"
		}
	case ".td0":
		if has(h, 0, "TD") || has(h, 0, "td") {
			return "TD"
		}
	case ".g64":
		if has(h, 0, "GCR-1541") {
			return "GCR-1541"
		}
	case ".atx":
		if has(h, 0, "AT8X") {
			return "AT8X"
		}
	case ".ipf":
		if has(h, 0, "CAPS") {
			return "CAPS"
		}
	case ".chd":
		if has(h, 0, "MComprHD") {
			return "MComprHD"
		}
	case ".b6t", ".b5t":
		if has(h, 0, "BWT5 STREAM SIGN") {
			return "BWT5"
		}
	}
	return ""
}
