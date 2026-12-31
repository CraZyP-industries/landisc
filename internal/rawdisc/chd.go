package rawdisc

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// Clean-room MAME CHD (Compressed Hunks of Data) v4 and v5 reader for CD and DVD.
//
// Supports:
//   - CHD v4 (108-byte header): uncompressed and zlib-compressed hunks
//   - CHD v5 (124-byte header): zlib, lzma, zstd, flac, huff, CD codecs, and parent/child diffs
//   - CD CHDs (unitBytes = 2448 = 2352 raw + 96 subchannel) with CHT2/CHTR/CHGD track metadata
//   - DVD CHDs (unitBytes = 2048) with DVD metadata or raw logical byte layout
//   - 4-frame CD track padding per MAME CHD CD specification
const (
	chdMagic   = "MComprHD"
	chdCDFrame = 2448 // 2352 raw sector + 96 subchannel bytes
)

type chdHunkEntry struct {
	compType byte   // 0..3 = compressor index, 4 = uncompressed, 5 = self, 6 = parent, 7 = mini/zero
	offset   uint64 // byte offset in .chd file
	compLen  uint32 // compressed length in bytes
}

type chdTrackMap struct {
	discStart int64 // logical disc LBA
	chdFrame  int64 // frame index inside CHD hunk stream (with 4-frame padding)
	frames    int64
	audio     bool
	mode      int
	ctl       byte
	pregap    int64
	num       int
	kind      string
	subType   string
}

type chdReader struct {
	f            *os.File
	version      uint32
	hunkBytes    uint32
	unitBytes    uint32
	logicalBytes uint64
	compressors  [4][4]byte
	hunks        []chdHunkEntry
	isDVD        bool
	tracks       []chdTrackMap

	mu        sync.Mutex
	cacheIdx  int64
	cacheData []byte
	parent    *chdReader
}

func openCHDReader(path string) (*chdReader, error) {
	return openCHDReaderChain(path, nil)
}

func openCHDReaderChain(path string, chain []string) (*chdReader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	var hdr [124]byte
	if _, err := f.ReadAt(hdr[:], 0); err != nil && err != io.EOF {
		f.Close()
		return nil, err
	}
	if string(hdr[0:8]) != chdMagic {
		f.Close()
		return nil, ErrNotRaw
	}
	hdrLen := binary.BigEndian.Uint32(hdr[8:12])
	ver := binary.BigEndian.Uint32(hdr[12:16])

	cr := &chdReader{f: f, version: ver, cacheIdx: -1}
	var metaOff uint64
	switch ver {
	case 4:
		if hdrLen < 108 {
			f.Close()
			return nil, fmt.Errorf("rawdisc: invalid chd v4 header length %d", hdrLen)
		}
		comp := binary.BigEndian.Uint32(hdr[20:24])
		totalHunks := binary.BigEndian.Uint32(hdr[24:28])
		cr.logicalBytes = binary.BigEndian.Uint64(hdr[28:36])
		metaOff = binary.BigEndian.Uint64(hdr[36:44])
		cr.hunkBytes = binary.BigEndian.Uint32(hdr[44:48])
		if cr.hunkBytes == 0 || totalHunks == 0 {
			f.Close()
			return nil, fmt.Errorf("rawdisc: invalid chd v4 geometry in %s", filepath.Base(path))
		}
		switch comp {
		case 0: // none
		case 1: // zlib
			cr.compressors[0] = [4]byte{'z', 'l', 'i', 'b'}
		case 2: // zlib+
			cr.compressors[0] = [4]byte{'z', 'l', 'i', 'b'}
		default:
			f.Close()
			return nil, fmt.Errorf("rawdisc: unsupported chd v4 compression %d in %s", comp, filepath.Base(path))
		}
		// v4 hunk map starts immediately after header: 16 bytes per hunk.
		mapBuf := make([]byte, int64(totalHunks)*16)
		if _, err := f.ReadAt(mapBuf, int64(hdrLen)); err != nil {
			f.Close()
			return nil, err
		}
		cr.hunks = make([]chdHunkEntry, totalHunks)
		for i := uint32(0); i < totalHunks; i++ {
			e := mapBuf[i*16 : (i+1)*16]
			off := binary.BigEndian.Uint64(e[0:8])
			clen := uint32(binary.BigEndian.Uint16(e[12:14])) | (uint32(e[15]&0x0f) << 16)
			flags := e[14] & 0x0f
			ct := byte(0)
			switch flags {
			case 0x01: // compressed
				ct = 0
			case 0x02: // uncompressed
				ct = 4
				clen = cr.hunkBytes
			case 0x03: // mini (8-byte repeated value)
				ct = 7
			default:
				ct = 4
			}
			cr.hunks[i] = chdHunkEntry{compType: ct, offset: off, compLen: clen}
		}
		if cr.hunkBytes%chdCDFrame == 0 {
			cr.unitBytes = chdCDFrame
		} else {
			cr.unitBytes = 2048
		}

	case 5:
		if hdrLen < 124 {
			f.Close()
			return nil, fmt.Errorf("rawdisc: invalid chd v5 header length %d", hdrLen)
		}
		for i := 0; i < 4; i++ {
			copy(cr.compressors[i][:], hdr[16+i*4:20+i*4])
		}
		cr.logicalBytes = binary.BigEndian.Uint64(hdr[32:40])
		mapOff := binary.BigEndian.Uint64(hdr[40:48])
		metaOff = binary.BigEndian.Uint64(hdr[48:56])
		cr.hunkBytes = binary.BigEndian.Uint32(hdr[56:60])
		cr.unitBytes = binary.BigEndian.Uint32(hdr[60:64])
		if cr.hunkBytes == 0 || cr.unitBytes == 0 {
			f.Close()
			return nil, fmt.Errorf("rawdisc: invalid chd v5 geometry in %s", filepath.Base(path))
		}
		totalHunks := (cr.logicalBytes + uint64(cr.hunkBytes) - 1) / uint64(cr.hunkBytes)
		if cr.compressors[0] == [4]byte{} {
			// Uncompressed v5 map: uint32 BE hunk block index per hunk.
			mapBuf := make([]byte, totalHunks*4)
			if _, err := f.ReadAt(mapBuf, int64(mapOff)); err != nil {
				f.Close()
				return nil, err
			}
			cr.hunks = make([]chdHunkEntry, totalHunks)
			for i := uint64(0); i < totalHunks; i++ {
				blk := binary.BigEndian.Uint32(mapBuf[i*4 : i*4+4])
				if blk == 0 {
					cr.hunks[i] = chdHunkEntry{compType: 7} // zero hunk
				} else {
					cr.hunks[i] = chdHunkEntry{compType: 4, offset: uint64(blk) * uint64(cr.hunkBytes), compLen: cr.hunkBytes}
				}
			}
		} else {
			if err := cr.readV5CompressedMap(mapOff, totalHunks); err != nil {
				f.Close()
				return nil, fmt.Errorf("rawdisc: chd v5 map in %s: %w", filepath.Base(path), err)
			}
		}

	default:
		f.Close()
		return nil, fmt.Errorf("rawdisc: unsupported chd version %d in %s", ver, filepath.Base(path))
	}

	if ver == 5 {
		var parentSHA [20]byte
		copy(parentSHA[:], hdr[104:124])
		if parentSHA != [20]byte{} {
			cr.parent, err = openCHDParent(path, parentSHA, cr.unitBytes, chain)
			if err != nil {
				f.Close()
				return nil, err
			}
			if cr.compressors[0] == [4]byte{} {
				for i := range cr.hunks {
					if cr.hunks[i].compType == 7 {
						cr.hunks[i] = chdHunkEntry{compType: 6, offset: uint64(i) * uint64(cr.hunkBytes) / uint64(cr.unitBytes)}
					}
				}
			}
		}
	}
	if err := cr.readMetadata(metaOff); err != nil {
		cr.Close()
		return nil, err
	}
	if len(cr.tracks) == 0 {
		// DVD or raw sector CHD without CD track metadata.
		cr.isDVD = cr.unitBytes == 2048
		secSz := uint64(cr.unitBytes)
		if secSz == 0 {
			secSz = 2048
		}
		nSec := int64(cr.logicalBytes / secSz)
		cr.tracks = append(cr.tracks, chdTrackMap{
			num: 1, discStart: 0, chdFrame: 0, frames: nSec,
			audio: false, mode: 1, ctl: 0x04,
		})
	}
	return cr, nil
}

// readV5CompressedMap decodes the CHD v5 compressed hunk map (16-byte header +
// canonical Huffman-coded compression types + bit-packed lengths/offsets).
func (cr *chdReader) readV5CompressedMap(mapOff, totalHunks uint64) error {
	var mh [16]byte
	if _, err := cr.f.ReadAt(mh[:], int64(mapOff)); err != nil {
		return err
	}
	mapBytes := binary.BigEndian.Uint32(mh[0:4])
	firstOff := uint64(mh[4])<<40 | uint64(mh[5])<<32 | uint64(mh[6])<<24 | uint64(mh[7])<<16 | uint64(mh[8])<<8 | uint64(mh[9])
	lenBits := uint(mh[12])
	hunkBits := uint(mh[13])
	parentUnitBits := uint(mh[14])
	if lenBits > 64 || hunkBits > 64 || parentUnitBits > 64 {
		return fmt.Errorf("invalid map bit width")
	}
	st, err := cr.f.Stat()
	if err != nil {
		return err
	}
	if mapOff > uint64(st.Size()) || uint64(mapBytes)+16 > uint64(st.Size())-mapOff {
		return io.ErrUnexpectedEOF
	}
	// Each hunk needs at least one compressed bit stream bit or belongs to a run.
	if totalHunks > 1<<26 {
		return fmt.Errorf("too many hunks: %d", totalHunks)
	}
	data := make([]byte, mapBytes)
	if _, err := cr.f.ReadAt(data, int64(mapOff)+16); err != nil {
		return err
	}
	br := &bitReader{b: data}

	var lengths [16]uint8
	for i := 0; i < len(lengths); {
		v := uint8(br.read(4))
		count := 1
		if v == 1 {
			v = uint8(br.read(4))
			if v != 1 {
				count = int(br.read(4)) + 3
			}
		}
		if v > 8 || i+count > len(lengths) || br.overflow() {
			return fmt.Errorf("invalid Huffman tree")
		}
		for j := 0; j < count; j++ {
			lengths[i] = v
			i++
		}
	}
	ht, err := newCHDTree(lengths[:], 8)
	if err != nil {
		return err
	}

	cr.hunks = make([]chdHunkEntry, totalHunks)
	var lastComp byte
	repCount := 0
	for i := uint64(0); i < totalHunks; i++ {
		if repCount > 0 {
			cr.hunks[i].compType = lastComp
			repCount--
			continue
		}
		sym := ht.decode(br)
		switch sym {
		case 7: // small RLE
			cr.hunks[i].compType = lastComp
			repCount = 2 + int(ht.decode(br))
		case 8: // large RLE
			cr.hunks[i].compType = lastComp
			repCount = 2 + 16 + int(ht.decode(br))<<4
			repCount += int(ht.decode(br))
		default:
			cr.hunks[i].compType = sym
			lastComp = sym
		}
		if br.overflow() {
			return fmt.Errorf("invalid or truncated compression map")
		}
	}

	curOff := firstOff
	var lastSelf, lastParent uint64
	for i := range cr.hunks {
		e := &cr.hunks[i]
		switch e.compType {
		case 0, 1, 2, 3:
			clen := br.read(lenBits)
			if clen > 0xffffff {
				return fmt.Errorf("compressed hunk length too large")
			}
			e.compLen = uint32(clen)
			e.offset = curOff
			curOff += clen
			br.read(16)
		case 4:
			e.offset = curOff
			e.compLen = cr.hunkBytes
			curOff += uint64(cr.hunkBytes)
			br.read(16)
		case 5:
			lastSelf = br.read(hunkBits)
			e.offset = lastSelf
		case 6:
			lastParent = br.read(parentUnitBits)
			e.offset = lastParent
		case 9:
			e.compType = 5
			e.offset = lastSelf
		case 10:
			lastSelf++
			e.compType = 5
			e.offset = lastSelf
		case 11:
			e.compType = 6
			lastParent = uint64(i) * uint64(cr.hunkBytes) / uint64(cr.unitBytes)
			e.offset = lastParent
		case 12:
			e.compType = 6
			e.offset = lastParent
		case 13:
			e.compType = 6
			lastParent += uint64(cr.hunkBytes / cr.unitBytes)
			e.offset = lastParent
		default:
			return fmt.Errorf("invalid hunk type %d", e.compType)
		}
		if br.overflow() {
			return fmt.Errorf("truncated compression map")
		}
	}
	return nil
}

func (cr *chdReader) readMetadata(off uint64) error {
	var curLBA, curFrame int64
	for off != 0 {
		var hdr [16]byte
		if _, err := cr.f.ReadAt(hdr[:], int64(off)); err != nil {
			return err
		}
		tag := string(hdr[0:4])
		mlen := uint32(hdr[5])<<16 | uint32(hdr[6])<<8 | uint32(hdr[7])
		next := binary.BigEndian.Uint64(hdr[8:16])
		if mlen > 1<<20 {
			break
		}
		body := make([]byte, mlen)
		if _, err := cr.f.ReadAt(body, int64(off)+16); err != nil {
			return err
		}
		s := strings.TrimRight(string(body), "\x00 ")
		switch tag {
		case "CHT2", "CHTR", "CHGD":
			tm := parseCHDTrackMeta(s, curLBA, curFrame)
			if tm.frames > 0 {
				cr.tracks = append(cr.tracks, tm)
				curLBA += tm.frames
				// MAME CD CHDs pad each track to a 4-frame boundary in the hunk stream.
				curFrame += (tm.frames + 3) &^ 3
			}
		case "DVD ":
			cr.isDVD = true
		}
		off = next
	}
	return nil
}

func parseCHDTrackMeta(s string, discLBA, chdFrame int64) chdTrackMap {
	tm := chdTrackMap{discStart: discLBA, chdFrame: chdFrame, mode: 1, ctl: 0x04}
	for _, field := range strings.Fields(s) {
		k, v, ok := strings.Cut(field, ":")
		if !ok {
			continue
		}
		switch k {
		case "TRACK":
			tm.num, _ = strconv.Atoi(v)
		case "SUBTYPE":
			tm.subType = v
		case "FRAMES":
			tm.frames, _ = strconv.ParseInt(v, 10, 64)
		case "PREGAP":
			tm.pregap, _ = strconv.ParseInt(v, 10, 64)
		case "TYPE":
			tm.kind = v
			switch v {
			case "AUDIO":
				tm.audio = true
				tm.mode = 0
				tm.ctl = 0x00
			case "MODE1", "MODE1_RAW":
				tm.mode = 1
				tm.ctl = 0x04
			default:
				tm.mode = 2
				tm.ctl = 0x04
			}
		}
	}
	return tm
}

func (cr *chdReader) readHunk(idx int64) ([]byte, error) {
	if idx < 0 || idx >= int64(len(cr.hunks)) {
		return nil, io.EOF
	}
	cr.mu.Lock()
	if cr.cacheIdx == idx && len(cr.cacheData) == int(cr.hunkBytes) {
		out := cr.cacheData
		cr.mu.Unlock()
		return out, nil
	}
	cr.mu.Unlock()

	e := cr.hunks[idx]
	var out []byte
	switch e.compType {
	case 5: // COMP_SELF
		for depth := 0; e.compType == 5; depth++ {
			if depth > len(cr.hunks) || e.offset >= uint64(len(cr.hunks)) {
				return nil, fmt.Errorf("rawdisc: invalid or cyclic chd self reference")
			}
			if e.offset == uint64(idx) {
				return nil, fmt.Errorf("rawdisc: cyclic chd self reference")
			}
			idx = int64(e.offset)
			e = cr.hunks[idx]
			if e.compType != 5 {
				return cr.readHunk(idx)
			}
		}
		return nil, fmt.Errorf("rawdisc: invalid chd self reference")
	case 6:
		var err error
		out, err = cr.readParent(e.offset)
		if err != nil {
			return nil, err
		}
	case 7: // zero / mini
		out = make([]byte, cr.hunkBytes)
		if e.offset != 0 {
			var pat [8]byte
			binary.BigEndian.PutUint64(pat[:], e.offset)
			for i := 0; i < len(out); i += 8 {
				copy(out[i:], pat[:])
			}
		}
	case 4: // uncompressed
		out = make([]byte, cr.hunkBytes)
		if _, err := cr.f.ReadAt(out, int64(e.offset)); err != nil && err != io.EOF {
			return nil, err
		}
	case 0, 1, 2, 3:
		compTag := string(cr.compressors[e.compType][:])
		raw := make([]byte, e.compLen)
		if _, err := cr.f.ReadAt(raw, int64(e.offset)); err != nil {
			return nil, err
		}
		var err error
		out, err = cr.decodeCHD(compTag, raw, int(cr.hunkBytes))
		if err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("rawdisc: unsupported chd hunk type %d", e.compType)
	}

	cr.mu.Lock()
	cr.cacheIdx = idx
	cr.cacheData = out
	cr.mu.Unlock()
	return out, nil
}

func inflateZlib(src []byte, want int) ([]byte, error) {
	zr, err := zlib.NewReader(bytes.NewReader(src))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	out := make([]byte, want)
	n, err := io.ReadFull(zr, out)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, err
	}
	return out[:n], nil
}

func (cr *chdReader) readUnit(unitIdx int64) ([]byte, error) {
	unitsPerHunk := int64(cr.hunkBytes / cr.unitBytes)
	if unitsPerHunk <= 0 {
		return nil, io.EOF
	}
	hunkIdx := unitIdx / unitsPerHunk
	inHunk := (unitIdx % unitsPerHunk) * int64(cr.unitBytes)
	hunk, err := cr.readHunk(hunkIdx)
	if err != nil {
		return nil, err
	}
	if inHunk+int64(cr.unitBytes) > int64(len(hunk)) {
		return nil, io.EOF
	}
	res := make([]byte, cr.unitBytes)
	copy(res, hunk[inHunk:inHunk+int64(cr.unitBytes)])
	return res, nil
}

func (cr *chdReader) locateFrame(dlba int64) (chdTrackMap, int64, bool) {
	for _, tm := range cr.tracks {
		if dlba >= tm.discStart && dlba < tm.discStart+tm.frames {
			return tm, tm.chdFrame + (dlba - tm.discStart), true
		}
	}
	return chdTrackMap{}, 0, false
}

// exposeSector converts MAME's stored CD track layout to the representation
// used by LanDisc. MAME stores CD audio samples in big-endian order.
func (cr *chdReader) exposeSector(tm chdTrackMap, unit []byte, dlba int64) []byte {
	switch tm.kind {
	case "AUDIO":
		for i := 0; i+1 < rawSector; i += 2 {
			unit[i], unit[i+1] = unit[i+1], unit[i]
		}
	case "MODE1", "MODE1/2048":
		out := expandSector(storeUser2048, unit[:2048], dlba, false)
		generateCHDECC(out)
		return out
	case "MODE2", "MODE2/2336", "MODE2_FORM_MIX":
		return expandSector(storeMode2_2336, unit[:2336], dlba, false)
	case "MODE2_FORM1", "MODE2/2048":
		out := expandSector(storeForm1_2048, unit[:2048], dlba, false)
		generateCHDECC(out)
		return out
	case "MODE2_FORM2", "MODE2/2324":
		return expandSector(storeForm2, unit[:2324], dlba, false)
	}
	return unit[:rawSector]
}

func (cr *chdReader) Close() error {
	err := cr.f.Close()
	if cr.parent != nil {
		if perr := cr.parent.Close(); err == nil {
			err = perr
		}
		cr.parent = nil
	}
	return err
}

func (d *Disc) openCHD(path string) error {
	cr, err := openCHDReader(path)
	if err != nil {
		return err
	}
	d.chd = cr
	if cr.isDVD {
		d.Format = fmt.Sprintf("chd-v%d-dvd", cr.version)
	} else {
		d.Format = fmt.Sprintf("chd-v%d-cd", cr.version)
	}
	var leadOut int64
	for _, tm := range cr.tracks {
		idx0 := int64(-1)
		if tm.pregap > 0 {
			idx0 = tm.discStart
		}
		d.Tracks = append(d.Tracks, Track{
			Number: tm.num, Audio: tm.audio, Mode: tm.mode, Control: tm.ctl,
			Start: tm.discStart + tm.pregap, Index0: idx0, Session: 1,
		})
		if end := tm.discStart + tm.frames; end > leadOut {
			leadOut = end
		}
	}
	d.LeadOut = leadOut
	return nil
}

// --- Minimal bitReader and canonical Huffman decoder for CHD v5 hunk map ---

type bitReader struct {
	b   []byte
	pos int
	bit uint
	bad bool
}

func (r *bitReader) read(n uint) uint64 {
	var v uint64
	for i := uint(0); i < n; i++ {
		if r.pos >= len(r.b) {
			r.bad = true
			return v << (n - i)
		}
		v = (v << 1) | uint64((r.b[r.pos]>>(7-r.bit))&1)
		r.bit++
		if r.bit == 8 {
			r.bit = 0
			r.pos++
		}
	}
	return v
}
