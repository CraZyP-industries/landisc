package rawdisc

// BlindWrite 5/6 B6T/B6I (and B5T/B5I) reader.
//
// Format reference (public documentation of the reverse-engineered format;
// clean-room MIT implementation, no GPL code copied):
//   - libmirage B6T image parser:
//     https://github.com/cdemu/cdemu/tree/master/libmirage/images/image-b6t
//
// Layout summary:
//   - 16-byte header signature: "BWT5 STREAM SIGN"
//   - DiscBlock 1 (112 bytes): disc type at +0x20 (0x08/0x09/0x0A = CD, 0x10+ = DVD),
//     session count at +0x22, MCN valid flag at +0x30 + 13-byte MCN at +0x31,
//     lengths of PMA (+0x50), ATIP (+0x52), CD-TEXT (+0x54), CD-ROM info (+0x56),
//     DVD BCA (+0x58), DVD disc structures (+0x68), DVD info (+0x6C).
//   - 32 unknown bytes, 48-byte SCSI INQUIRY drive identifiers, 32-byte volume ID.
//   - DiscBlock 2 (20 bytes): lengths of Mode Page 2A (+0x00), unknown1 (+0x04),
//     data-blocks section (+0x08), sessions section (+0x0C), internal DPM (+0x10).
//   - Variable metadata blocks in order: Mode Page 2A, unknown1, PMA, ATIP,
//     CD-TEXT, DVD BCA, DVD structures, and CD-ROM or DVD info.
//   - Data blocks section: uint32 count, uint32 drive-path byte length, drive path,
//     then count entries each with a 52-byte header (type at +0x00 with bit 0x8000
//     for audio, byte length at +0x04, file offset at +0x18, signed start sector at
//     +0x28, signed sector count at +0x2C, UTF-16LE filename byte length at +0x30),
//     UTF-16LE filename, and 4 trailing bytes.
//   - Sessions section: per session, a 16-byte header (session number, entry count,
//     signed start/end sectors, first/last track) followed by entry count track
//     descriptors (64 bytes, plus 8 extra bytes when type != 0 and type != 6).
//     Track type: 0 = TOC entry (0xA0..0xA2), 1 = Audio, 2 = Mode 1, 3 = Mode 2,
//     4 = Mode 2 Form 1, 5 = Mode 2 Form 2, 6 = DVD.
//   - Optional internal DPM block, uint32 declared file length, and 16-byte footer
//     "BWT5 STREAM FOOT".

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf16"
)

const (
	b6tHeaderSig = "BWT5 STREAM SIGN"
	b6tFooterSig = "BWT5 STREAM FOOT"
)

type b6tDataBlock struct {
	blockType     uint32
	lengthBytes   int64
	fileOffset    int64
	startSector   int64
	lengthSectors int64
	filename      string
}

type b6tTrackInfo struct {
	tType       byte
	startSector int64
	length      int64
}

func (d *Disc) openB6T(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	// Minimum size: 16 header + 112 discBlock1 + 112 drive/vol + 20 discBlock2 = 260 bytes.
	if len(b) < 260 || string(b[:16]) != b6tHeaderSig {
		return ErrNotRaw
	}

	off := 16
	skip := func(n int) error {
		if n < 0 || n > len(b)-off {
			return fmt.Errorf("rawdisc: truncated b6t descriptor %s", filepath.Base(path))
		}
		off += n
		return nil
	}

	// DiscBlock 1 (112 bytes).
	db1 := b[off : off+112]
	discType := le16(db1[32:])
	numSessions := le16(db1[34:])
	mcnValid := db1[48]
	mcnRaw := strings.TrimRight(string(db1[49:62]), "\x00 ")
	pmaLen := le16(db1[80:])
	atipLen := le16(db1[82:])
	cdtextLen := le16(db1[84:])
	cdromInfoLen := le16(db1[86:])
	dvdBcaLen := int(le32(db1[88:]))
	dvdStructLen := int(le32(db1[104:]))
	dvdInfoLen := int(le32(db1[108:]))
	off += 112

	if mcnValid != 0 && validCatalog(mcnRaw) {
		d.b6tMCN = mcnRaw
	}

	// 32 unknown + 48 drive inquiry + 32 volume ID.
	if err := skip(32 + 48 + 32); err != nil {
		return err
	}

	// DiscBlock 2 (20 bytes).
	if len(b)-off < 20 {
		return fmt.Errorf("rawdisc: truncated b6t descriptor %s", filepath.Base(path))
	}
	modePage2aLen := int(le32(b[off:]))
	unk1Len := int(le32(b[off+4:]))
	dataBlocksLen := int(le32(b[off+8:]))
	sessionsLen := int(le32(b[off+12:]))
	_ = le32(b[off+16:]) // internal DPM length
	off += 20

	infoLen := dvdInfoLen
	if discType == 0x08 || discType == 0x09 || discType == 0x0a {
		infoLen = cdromInfoLen
	}
	readSlice := func(n int) ([]byte, error) {
		if n < 0 || n > len(b)-off {
			return nil, fmt.Errorf("rawdisc: truncated b6t descriptor %s", filepath.Base(path))
		}
		var cp []byte
		if n > 0 {
			cp = append([]byte(nil), b[off:off+n]...)
		}
		off += n
		return cp, nil
	}
	for _, n := range []int{modePage2aLen, unk1Len, pmaLen, atipLen} {
		if err := skip(n); err != nil {
			return err
		}
	}
	if d.cdText, err = readSlice(cdtextLen); err != nil {
		return err
	}
	if d.dvdBCA, err = readSlice(dvdBcaLen); err != nil {
		return err
	}
	if d.dvdStruct, err = readSlice(dvdStructLen); err != nil {
		return err
	}
	if err := skip(infoLen); err != nil {
		return err
	}

	// Data blocks section.
	dbStart := off
	if len(b)-off < 8 {
		return fmt.Errorf("rawdisc: truncated b6t data blocks in %s", filepath.Base(path))
	}
	numDataBlocks := int(le32(b[off:]))
	drivePathLen := int(le32(b[off+4:]))
	off += 8
	if err := skip(drivePathLen); err != nil {
		return err
	}
	var blocks []b6tDataBlock
	for i := 0; i < numDataBlocks; i++ {
		if len(b)-off < 52 {
			return fmt.Errorf("rawdisc: truncated b6t data block %d in %s", i, filepath.Base(path))
		}
		db := b6tDataBlock{
			blockType:     le32(b[off:]),
			lengthBytes:   int64(le32(b[off+4:])),
			fileOffset:    int64(le32(b[off+24:])),
			startSector:   int64(int32(le32(b[off+40:]))),
			lengthSectors: int64(int32(le32(b[off+44:]))),
		}
		fnLen := int(le32(b[off+48:]))
		off += 52
		if fnLen < 0 || fnLen+4 > len(b)-off {
			return fmt.Errorf("rawdisc: truncated b6t filename in %s", filepath.Base(path))
		}
		db.filename = decodeUTF16LE(b[off : off+fnLen])
		off += fnLen + 4
		blocks = append(blocks, db)
	}
	if dataBlocksLen > 0 && dbStart+dataBlocksLen <= len(b) && off < dbStart+dataBlocksLen {
		off = dbStart + dataBlocksLen
	}
	if len(blocks) == 0 {
		return ErrNotRaw
	}
	sort.Slice(blocks, func(i, j int) bool {
		return blocks[i].startSector < blocks[j].startSector
	})

	// Sessions and tracks section.
	sessStart := off
	leadOut := int64(-1)
	var trackInfos []b6tTrackInfo
	for s := 0; s < numSessions; s++ {
		if len(b)-off < 16 {
			return fmt.Errorf("rawdisc: truncated b6t session %d in %s", s, filepath.Base(path))
		}
		sessNum := le16(b[off:])
		if sessNum <= 0 {
			sessNum = s + 1
		}
		numEntries := int(b[off+2])
		sessEnd := int64(int32(le32(b[off+8:])))
		off += 16
		for e := 0; e < numEntries; e++ {
			if len(b)-off < 64 {
				return fmt.Errorf("rawdisc: truncated b6t track entry in %s", filepath.Base(path))
			}
			tType := b[off]
			ctl := b[off+10] & 0x0f
			point := int(b[off+12])
			pmin, psec, pframe := b[off+18], b[off+19], b[off+20]
			pregap := int64(le32(b[off+22:]))
			startSec := int64(int32(le32(b[off+42:])))
			length := int64(int32(le32(b[off+46:])))
			off += 64
			if tType != 0 && tType != 6 {
				if err := skip(8); err != nil {
					return err
				}
			}
			if tType == 0 {
				if point == 0xa2 && s == numSessions-1 {
					leadOut = int64(pmin)*60*75 + int64(psec)*75 + int64(pframe) - 150
				}
				continue
			}
			audio := tType == 1 || (tType != 6 && ctl&0x04 == 0)
			mode := 1
			switch tType {
			case 1:
				mode = 0
			case 3, 4, 5:
				mode = 2
			}
			if audio {
				mode = 0
			}
			if tType == 6 && ctl == 0 {
				ctl = 0x04
			}
			tr := Track{
				Number:  point,
				Audio:   audio,
				Mode:    mode,
				Control: ctl,
				Start:   startSec + pregap,
				Index0:  -1,
				Session: sessNum,
			}
			if pregap > 0 {
				tr.Index0 = startSec
			}
			d.Tracks = append(d.Tracks, tr)
			trackInfos = append(trackInfos, b6tTrackInfo{tType: tType, startSector: startSec, length: length})
		}
		if s == numSessions-1 && leadOut < 0 && sessEnd > 0 {
			leadOut = sessEnd
		}
	}
	if sessionsLen > 0 && sessStart+sessionsLen <= len(b) && off < sessStart+sessionsLen {
		off = sessStart + sessionsLen
	}
	if len(d.Tracks) == 0 {
		return ErrNotRaw
	}

	// Open companion data file(s) and build segments.
	opened := map[string]*os.File{}
	sizes := map[string]int64{}
	openData := func(name string) (*os.File, int64, error) {
		p := resolveB6TDataFile(path, name)
		if p == "" {
			want := name
			if want == "" {
				want = ".b6i"
			}
			return nil, 0, fmt.Errorf("rawdisc: missing data file %q for %s", want, filepath.Base(path))
		}
		if f, ok := opened[p]; ok {
			return f, sizes[p], nil
		}
		f, sz, err := d.addFile(p)
		if err != nil {
			return nil, 0, err
		}
		opened[p] = f
		sizes[p] = sz
		return f, sz, nil
	}

	trackTypeAt := func(sector int64) byte {
		for _, ti := range trackInfos {
			if sector >= ti.startSector && sector < ti.startSector+ti.length {
				return ti.tType
			}
		}
		return 0
	}

	cooked := false
	for _, db := range blocks {
		if db.lengthSectors <= 0 || db.lengthBytes <= 0 || db.lengthBytes%db.lengthSectors != 0 {
			return ErrNotRaw
		}
		ss := db.lengthBytes / db.lengthSectors
		main := ss
		sub := byte(subNone)
		if ss > rawSector {
			extra := ss - rawSector
			main = rawSector
			switch extra {
			case subSize:
				sub = subLinear96
			case 16:
				sub = subQ16
			default:
				return ErrNotRaw
			}
		} else {
			switch ss {
			case 2048 + subSize, 2336 + subSize, 2324 + subSize, 2328 + subSize:
				main = ss - subSize
				sub = subLinear96
			}
		}

		audio := db.blockType&0x00008000 != 0
		store := byte(storeRaw)
		switch main {
		case rawSector:
			store = storeRaw
		case 2048:
			store = storeUser2048
			if trackTypeAt(db.startSector) == 4 {
				store = storeForm1_2048
			}
		case 2336:
			store = storeMode2_2336
		case 2324, 2328:
			store = storeForm2
		default:
			if audio {
				continue
			}
			return ErrNotRaw
		}
		if store != storeRaw {
			cooked = true
		}

		f, fsize, err := openData(db.filename)
		if err != nil {
			return err
		}
		if db.fileOffset < 0 || db.fileOffset >= fsize {
			continue
		}
		avail := (fsize - db.fileOffset) / ss
		n := db.lengthSectors
		if n > avail {
			n = avail
		}
		if n <= 0 {
			continue
		}
		d.segments = append(d.segments, segment{
			f:       f,
			off:     db.fileOffset,
			n:       n,
			start:   db.startSector,
			size:    ss,
			audio:   audio,
			store:   store,
			subKind: sub,
		})
	}
	if len(d.segments) == 0 {
		return ErrNotRaw
	}

	last := d.segments[len(d.segments)-1]
	if leadOut < 0 {
		leadOut = last.start + last.n
	}
	d.LeadOut = leadOut
	for _, t := range d.Tracks {
		if !t.Audio {
			d.base = t.Start
			break
		}
	}
	if strings.EqualFold(filepath.Ext(path), ".b5t") {
		d.Format = "b5t/b5i"
	} else {
		d.Format = "b6t/b6i"
	}
	if cooked {
		d.Format += " cooked"
	}
	return nil
}

func decodeUTF16LE(b []byte) string {
	n := len(b) / 2
	u := make([]uint16, n)
	for i := 0; i < n; i++ {
		u[i] = binary.LittleEndian.Uint16(b[i*2:])
	}
	s := string(utf16.Decode(u))
	return strings.TrimRight(s, "\x00")
}

func resolveB6TDataFile(descPath, declared string) string {
	dir := filepath.Dir(descPath)
	if declared != "" {
		base := filepath.Base(strings.ReplaceAll(declared, "\\", "/"))
		cand := filepath.Join(dir, base)
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
		want := strings.ToLower(base)
		if ents, err := os.ReadDir(dir); err == nil {
			for _, e := range ents {
				if strings.ToLower(e.Name()) == want {
					return filepath.Join(dir, e.Name())
				}
			}
		}
	}
	if strings.EqualFold(filepath.Ext(descPath), ".b5t") {
		if p := sibling(descPath, ".b5i"); p != "" {
			return p
		}
		return sibling(descPath, ".b6i")
	}
	if p := sibling(descPath, ".b6i"); p != "" {
		return p
	}
	return sibling(descPath, ".b5i")
}
