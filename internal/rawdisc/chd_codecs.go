package rawdisc

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/klauspost/compress/zstd"
	"github.com/mewkiz/flac/frame"
	"github.com/ulikunitz/xz/lzma"
)

type chdTreeNode struct {
	child [2]int32
	sym   int16 // -1 for an internal node
}

// chdTree decodes MAME's canonical Huffman codes, which are assigned from the
// longest code length to the shortest.
type chdTree struct {
	nodes []chdTreeNode
	codes []uint32
}

func newCHDTree(lengths []uint8, maxBits int) (*chdTree, error) {
	var start [33]uint32
	for _, l := range lengths {
		if int(l) > maxBits || l > 32 {
			return nil, errors.New("invalid chd Huffman code length")
		}
		if l > 0 {
			start[l]++
		}
	}
	var cur uint32
	for n := 32; n > 0; n-- {
		sum := cur + start[n]
		if n != 1 && sum&1 != 0 {
			return nil, errors.New("invalid chd Huffman tree")
		}
		start[n] = cur
		cur = sum >> 1
	}
	t := &chdTree{nodes: []chdTreeNode{{sym: -1}}, codes: make([]uint32, len(lengths))}
	for sym, l := range lengths {
		if l == 0 {
			continue
		}
		code := start[l]
		start[l]++
		t.codes[sym] = code
		node := 0
		for b := int(l) - 1; b >= 0; b-- {
			if t.nodes[node].sym >= 0 {
				return nil, errors.New("overlapping chd Huffman codes")
			}
			bit := (code >> b) & 1
			next := t.nodes[node].child[bit]
			if next == 0 {
				next = int32(len(t.nodes))
				t.nodes[node].child[bit] = next
				t.nodes = append(t.nodes, chdTreeNode{sym: -1})
			}
			node = int(next)
		}
		if t.nodes[node].sym >= 0 || t.nodes[node].child != [2]int32{} {
			return nil, errors.New("overlapping chd Huffman codes")
		}
		t.nodes[node].sym = int16(sym)
	}
	return t, nil
}

func (t *chdTree) decode(r *bitReader) uint8 {
	node := 0
	for i := 0; i < 32; i++ {
		bit := r.read(1)
		next := t.nodes[node].child[bit]
		if next == 0 {
			r.bad = true
			return 0
		}
		node = int(next)
		if s := t.nodes[node].sym; s >= 0 {
			return uint8(s)
		}
	}
	r.bad = true
	return 0
}

func (r *bitReader) overflow() bool {
	return r.bad || r.pos > len(r.b) || (r.pos == len(r.b) && r.bit != 0)
}

func readExactData(rd io.Reader, want int) ([]byte, error) {
	out := make([]byte, want)
	if _, err := io.ReadFull(rd, out); err != nil {
		return nil, err
	}
	var extra [1]byte
	n, err := rd.Read(extra[:])
	if n != 0 {
		return nil, errors.New("chd decompressed data exceeds expected size")
	}
	if err != nil && err != io.EOF {
		return nil, err
	}
	return out, nil
}

func inflateDeflate(src []byte, want int) ([]byte, error) {
	fr := flate.NewReader(bytes.NewReader(src))
	defer fr.Close()
	return readExactData(fr, want)
}

func decodeCHDLZMA(src []byte, want int) ([]byte, error) {
	// MAME writes raw LZMA with lc=3, lp=0, pb=2 (property byte 0x5d).
	dict := want
	if dict < 4096 {
		dict = 4096
	}
	var h [13]byte
	h[0] = 0x5d
	binary.LittleEndian.PutUint32(h[1:5], uint32(dict))
	binary.LittleEndian.PutUint64(h[5:13], uint64(want))
	rd, err := (lzma.ReaderConfig{DictCap: dict}).NewReader(io.MultiReader(bytes.NewReader(h[:]), bytes.NewReader(src)))
	if err != nil {
		return nil, err
	}
	out := make([]byte, want)
	if _, err := io.ReadFull(rd, out); err != nil {
		return nil, err
	}
	return out, nil
}

var (
	chdZstdOnce sync.Once
	chdZstd     *zstd.Decoder
	chdZstdErr  error
)

func decodeCHDZSTD(src []byte, want int) ([]byte, error) {
	chdZstdOnce.Do(func() {
		chdZstd, chdZstdErr = zstd.NewReader(nil,
			zstd.WithDecoderConcurrency(1),
			zstd.WithDecoderMaxMemory(128<<20),
			zstd.WithDecodeAllCapLimit(true))
	})
	if chdZstdErr != nil {
		return nil, chdZstdErr
	}
	out, err := chdZstd.DecodeAll(src, make([]byte, 0, want))
	if err != nil {
		return nil, err
	}
	if len(out) != want {
		return nil, fmt.Errorf("chd zstd decoded %d bytes, expected %d", len(out), want)
	}
	return out, nil
}

func decodeCHDHuffman(src []byte, want int) ([]byte, error) {
	r := &bitReader{b: src}
	var small [24]uint8
	small[0] = uint8(r.read(3))
	start := int(r.read(3)) + 1
	count := uint8(0)
	for i := 1; i < 24; i++ {
		if i >= start && count != 7 {
			count = uint8(r.read(3))
			if count != 7 {
				small[i] = count
			}
		}
	}
	st, err := newCHDTree(small[:], 6)
	if err != nil {
		return nil, err
	}
	var lengths [256]uint8
	var last uint8
	for i := 0; i < len(lengths); {
		v := st.decode(r)
		if v != 0 {
			lengths[i] = v - 1
			last = v - 1
			i++
		} else {
			n := int(r.read(3)) + 2
			if n == 9 {
				n += int(r.read(8)) // 256 - 9 needs 8 bits
			}
			for ; n > 0 && i < len(lengths); n-- {
				lengths[i] = last
				i++
			}
		}
		if r.overflow() {
			return nil, errors.New("invalid chd Huffman codec tree")
		}
	}
	// MAME's data Huffman decoder permits up to 24 bits per code.
	t, err := newCHDTree(lengths[:], 32)
	if err != nil {
		return nil, err
	}
	out := make([]byte, want)
	for i := range out {
		out[i] = t.decode(r)
		if r.overflow() {
			return nil, errors.New("invalid or truncated chd Huffman data")
		}
	}
	return out, nil
}

func decodeCHDFLAC(src []byte, want int, bigEndian bool) ([]byte, int, error) {
	if want%4 != 0 {
		return nil, 0, fmt.Errorf("invalid chd FLAC size %d", want)
	}
	rd := bytes.NewReader(src)
	out := make([]byte, want)
	pos := 0
	for pos < want {
		f, err := frame.Parse(rd)
		if err != nil {
			return nil, 0, fmt.Errorf("chd FLAC: %w", err)
		}
		if len(f.Subframes) != 2 || f.Channels.Count() != 2 {
			return nil, 0, errors.New("chd FLAC frame is not stereo")
		}
		left, right := f.Subframes[0].Samples, f.Subframes[1].Samples
		if len(left) == 0 || len(left) != len(right) || pos+len(left)*4 > want {
			return nil, 0, errors.New("invalid chd FLAC sample count")
		}
		for i := range left {
			for _, sample := range [2]int32{left[i], right[i]} {
				if bigEndian {
					binary.BigEndian.PutUint16(out[pos:], uint16(sample))
				} else {
					binary.LittleEndian.PutUint16(out[pos:], uint16(sample))
				}
				pos += 2
			}
		}
	}
	return out, len(src) - rd.Len(), nil
}

func (cr *chdReader) decodeCHD(codec string, src []byte, want int) ([]byte, error) {
	var out []byte
	var err error
	switch codec {
	case "zlib":
		if cr.version == 4 {
			out, err = inflateZlib(src, want)
			if err == nil && len(out) < want {
				padded := make([]byte, want)
				copy(padded, out)
				out = padded
			}
		} else {
			out, err = inflateDeflate(src, want)
		}
	case "lzma":
		out, err = decodeCHDLZMA(src, want)
	case "zstd":
		out, err = decodeCHDZSTD(src, want)
	case "huff":
		out, err = decodeCHDHuffman(src, want)
	case "flac":
		if len(src) < 1 || (src[0] != 'L' && src[0] != 'B') {
			return nil, errors.New("invalid chd FLAC endianness")
		}
		out, _, err = decodeCHDFLAC(src[1:], want, src[0] == 'B')
	case "cdzl", "cdlz", "cdzs", "cdfl":
		out, err = cr.decodeCHDCD(codec, src)
	default:
		return nil, fmt.Errorf("rawdisc: unsupported chd codec %q", codec)
	}
	if err != nil {
		return nil, fmt.Errorf("rawdisc: chd %s: %w", codec, err)
	}
	return out, nil
}

// decodeCHDCD decodes separate main-channel and subchannel streams.
func (cr *chdReader) decodeCHDCD(codec string, src []byte) ([]byte, error) {
	frames := int(cr.hunkBytes / chdCDFrame)
	if frames <= 0 || cr.hunkBytes%chdCDFrame != 0 {
		return nil, fmt.Errorf("invalid %s hunk size %d", codec, cr.hunkBytes)
	}
	var baseData, subData []byte
	var err error
	var ecc []byte
	if codec == "cdfl" {
		var used int
		baseData, used, err = decodeCHDFLAC(src, frames*rawSector, true)
		if err != nil {
			return nil, err
		}
		subData, err = inflateDeflate(src[used:], frames*subSize)
		if err != nil {
			return nil, err
		}
	} else {
		eccBytes := (frames + 7) / 8
		lenBytes := 2
		if cr.hunkBytes >= 65536 {
			lenBytes = 3
		}
		hdrLen := eccBytes + lenBytes
		if len(src) < hdrLen {
			return nil, fmt.Errorf("truncated %s header", codec)
		}
		baseLen := 0
		for _, b := range src[eccBytes:hdrLen] {
			baseLen = baseLen<<8 | int(b)
		}
		if hdrLen+baseLen > len(src) {
			return nil, fmt.Errorf("truncated %s base stream", codec)
		}
		baseSrc, subSrc := src[hdrLen:hdrLen+baseLen], src[hdrLen+baseLen:]
		switch codec {
		case "cdlz":
			baseData, err = decodeCHDLZMA(baseSrc, frames*rawSector)
		case "cdzs":
			baseData, err = decodeCHDZSTD(baseSrc, frames*rawSector)
		default:
			baseData, err = inflateDeflate(baseSrc, frames*rawSector)
		}
		if err != nil {
			return nil, err
		}
		if codec == "cdzs" {
			subData, err = decodeCHDZSTD(subSrc, frames*subSize)
		} else {
			subData, err = inflateDeflate(subSrc, frames*subSize)
		}
		if err != nil {
			return nil, err
		}
		ecc = src[:eccBytes]
	}
	out := make([]byte, cr.hunkBytes)
	for i := 0; i < frames; i++ {
		sector := out[i*chdCDFrame : i*chdCDFrame+rawSector]
		copy(sector, baseData[i*rawSector:(i+1)*rawSector])
		copy(out[i*chdCDFrame+rawSector:(i+1)*chdCDFrame], subData[i*subSize:(i+1)*subSize])
		if ecc != nil && ecc[i/8]&(1<<(i%8)) != 0 {
			sector[0], sector[11] = 0, 0
			for j := 1; j < 11; j++ {
				sector[j] = 0xff
			}
			generateCHDECC(sector)
		}
	}
	return out, nil
}

var chdECC = func() (t [2][256]byte) {
	for i := 0; i < 256; i++ {
		j := i << 1
		if i&0x80 != 0 {
			j ^= 0x11d
		}
		t[0][i] = byte(j)
		t[1][byte(i^j)] = byte(i)
	}
	return
}()

// generateCHDECC restores CD-ROM P and Q parity (ECMA-130) removed by compression.
func generateCHDECC(s []byte) {
	block := func(majorCount, minorCount, majorMult, minorInc, dest int) {
		size := majorCount * minorCount
		for major := 0; major < majorCount; major++ {
			index := (major>>1)*majorMult + (major & 1)
			var a, b byte
			for minor := 0; minor < minorCount; minor++ {
				v := s[12+index]
				if s[15] == 2 && index < 4 {
					v = 0
				}
				index += minorInc
				if index >= size {
					index -= size
				}
				a ^= v
				b ^= v
				a = chdECC[0][a]
			}
			a = chdECC[1][chdECC[0][a]^b]
			s[dest+major] = a
			s[dest+major+majorCount] = a ^ b
		}
	}
	block(86, 24, 2, 86, 2076)
	block(52, 43, 86, 88, 2248)
}
