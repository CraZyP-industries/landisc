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
//   - CHD v5 (124-byte header): uncompressed, zlib ("zlib"), and CD zlib ("cdzl") hunks
//   - CD CHDs (unitBytes = 2448 = 2352 raw + 96 subchannel) with CHT2/CHTR/CHGD track metadata
//   - DVD CHDs (unitBytes = 2048) with DVD metadata or raw logical byte layout
//   - 4-frame CD track padding per MAME CHD CD specification
const (
	chdMagic   = "MComprHD"
	chdCDFrame = 2448 // 2352 raw sector + 96 subchannel bytes
)

type chdHunkEntry struct {
	compType byte   // 0..3 = compressor index, 4 = uncompressed, 5 = self, 7 = mini/zero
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
}

func openCHDReader(path string) (*chdReader, error) {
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

	if err := cr.readMetadata(metaOff); err != nil {
		f.Close()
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

	data := make([]byte, mapBytes)
	if _, err := cr.f.ReadAt(data, int64(mapOff)+16); err != nil {
		return err
	}
	br := &bitReader{b: data}

	// Read 16-symbol Huffman tree (max 8 bits, 4-bit RLE code lengths).
	var lengths [16]uint8
	for i := 0; i < 16; {
		v := uint8(br.read(4))
		if v == 1 {
			// RLE: next 4 bits = count - 3, followed by 4-bit value
			cnt := int(br.read(4)) + 3
			rep := uint8(br.read(4))
			for j := 0; j < cnt && i < 16; j++ {
				lengths[i] = rep
				i++
			}
		} else {
			lengths[i] = v
			i++
		}
	}
	ht := buildCanonicalHuffman(lengths[:])

	// First pass: decode compression type per hunk.
	cr.hunks = make([]chdHunkEntry, totalHunks)
	var lastComp byte
	var repCount int
	for i := uint64(0); i < totalHunks; i++ {
		if repCount > 0 {
			cr.hunks[i].compType = lastComp
			repCount--
			continue
		}
		sym := ht.decode(br)
		switch sym {
		case 11: // COMP_RLE_SMALL
			cr.hunks[i].compType = lastComp
			repCount = 2 + int(br.read(4))
		case 12: // COMP_RLE_LARGE
			cr.hunks[i].compType = lastComp
			repCount = 2 + 16 + int(br.read(8))
		default:
			cr.hunks[i].compType = byte(sym)
			lastComp = byte(sym)
		}
	}

	// Second pass: read lengths and offsets.
	curOff := firstOff
	var lastSelf uint64
	for i := uint64(0); i < totalHunks; i++ {
		ct := cr.hunks[i].compType
		switch ct {
		case 0, 1, 2, 3: // compressed with compressor[ct]
			clen := uint32(br.read(lenBits))
			cr.hunks[i].offset = curOff
			cr.hunks[i].compLen = clen
			curOff += uint64(clen)
			_ = br.read(16) // raw CRC-16
		case 4: // COMP_NONE (uncompressed)
			cr.hunks[i].offset = curOff
			cr.hunks[i].compLen = cr.hunkBytes
			curOff += uint64(cr.hunkBytes)
			_ = br.read(16) // raw CRC-16
		case 5: // COMP_SELF
			lastSelf = br.read(hunkBits)
			cr.hunks[i].offset = lastSelf
		case 6: // COMP_PARENT
			_ = br.read(parentUnitBits)
			return fmt.Errorf("parent-diff CHD is not supported")
		case 7: // COMP_MINI (8-byte repeated pattern)
			cr.hunks[i].offset = br.read(64)
		case 9: // COMP_SELF_0
			cr.hunks[i].compType = 5
			cr.hunks[i].offset = lastSelf
		case 10: // COMP_SELF_1
			lastSelf++
			cr.hunks[i].compType = 5
			cr.hunks[i].offset = lastSelf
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
		case "FRAMES":
			tm.frames, _ = strconv.ParseInt(v, 10, 64)
		case "PREGAP":
			tm.pregap, _ = strconv.ParseInt(v, 10, 64)
		case "TYPE":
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
		return cr.readHunk(int64(e.offset))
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
		switch compTag {
		case "zlib":
			out, err = inflateZlib(raw, int(cr.hunkBytes))
		case "cdzl":
			out, err = cr.decodeCDZL(raw)
		default:
			return nil, fmt.Errorf("rawdisc: unsupported chd codec %q", compTag)
		}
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

// decodeCDZL decodes a MAME "cdzl" hunk: split base (2352B * frames) and
// subchannel (96B * frames) zlib streams.
func (cr *chdReader) decodeCDZL(src []byte) ([]byte, error) {
	frames := int(cr.hunkBytes / chdCDFrame)
	if frames <= 0 {
		return nil, fmt.Errorf("invalid cdzl hunk size %d", cr.hunkBytes)
	}
	// Header: eccBytes = (frames+7)/8, followed by baseLen (2 bytes if hunkBytes < 65536 else 3 bytes).
	eccBytes := (frames + 7) / 8
	hdrLen := eccBytes + 2
	if cr.hunkBytes >= 65536 {
		hdrLen = eccBytes + 3
	}
	if len(src) < hdrLen {
		return nil, fmt.Errorf("truncated cdzl header")
	}
	var baseLen int
	if cr.hunkBytes < 65536 {
		baseLen = int(binary.BigEndian.Uint16(src[eccBytes : eccBytes+2]))
	} else {
		baseLen = int(src[eccBytes])<<16 | int(src[eccBytes+1])<<8 | int(src[eccBytes+2])
	}
	if hdrLen+baseLen > len(src) {
		return nil, fmt.Errorf("truncated cdzl base stream")
	}
	baseData, err := inflateZlib(src[hdrLen:hdrLen+baseLen], frames*rawSector)
	if err != nil {
		return nil, err
	}
	subData := make([]byte, frames*subSize)
	if hdrLen+baseLen < len(src) {
		if sd, err := inflateZlib(src[hdrLen+baseLen:], frames*subSize); err == nil {
			copy(subData, sd)
		}
	}
	out := make([]byte, cr.hunkBytes)
	for i := 0; i < frames; i++ {
		copy(out[i*chdCDFrame:i*chdCDFrame+rawSector], baseData[i*rawSector:(i+1)*rawSector])
		copy(out[i*chdCDFrame+rawSector:(i+1)*chdCDFrame], subData[i*subSize:(i+1)*subSize])
	}
	return out, nil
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

func (cr *chdReader) Close() error { return cr.f.Close() }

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
}

func (r *bitReader) read(n uint) uint64 {
	var v uint64
	for i := uint(0); i < n; i++ {
		if r.pos >= len(r.b) {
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

type huffTable struct {
	sym [256]uint8
	len [256]uint8
}

func buildCanonicalHuffman(lengths []uint8) *huffTable {
	ht := &huffTable{}
	var code uint32
	for bits := uint8(1); bits <= 8; bits++ {
		for sym, l := range lengths {
			if l == bits {
				shift := 8 - bits
				start := code << shift
				end := (code + 1) << shift
				for i := start; i < end && i < 256; i++ {
					ht.sym[i] = uint8(sym)
					ht.len[i] = bits
				}
				code++
			}
		}
		code <<= 1
	}
	return ht
}

func (ht *huffTable) decode(r *bitReader) uint8 {
	// Peek 8 bits
	savedPos, savedBit := r.pos, r.bit
	idx := r.read(8)
	l := ht.len[idx]
	if l == 0 {
		l = 1
	}
	r.pos, r.bit = savedPos, savedBit
	_ = r.read(uint(l))
	return ht.sym[idx]
}
