// Package dmg reads Apple UDIF disk images (.dmg), including zlib (UDZO)
// and bzip2 (UDBZ) compressed images, as a random-access disk.
package dmg

import (
	"bytes"
	"compress/bzip2"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
)

const (
	blockZero    = 0x00000000
	blockRaw     = 0x00000001
	blockIgnore  = 0x00000002
	blockADC     = 0x80000004
	blockZlib    = 0x80000005
	blockBzip2   = 0x80000006
	blockLZFSE   = 0x80000007
	blockComment = 0x7ffffffe
	blockLast    = 0xffffffff

	sectorSize = 512
	maxCache   = 8
)

var (
	ErrNotDMG = errors.New("dmg: not a UDIF disk image")
)

// Reader is a decoded UDIF image.
type Reader struct {
	f      *os.File
	chunks []chunk
	size   int64

	mu    sync.Mutex
	cache map[int][]byte
	order []int
}

type chunk struct {
	typ     uint32
	sector  uint64 // start sector in output
	sectors uint64
	dataOff int64
	dataLen int64
}

// IsDMG reports whether path ends with a koly trailer.
func IsDMG(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() < 512 {
		return false
	}
	var magic [4]byte
	if _, err := f.ReadAt(magic[:], st.Size()-512); err != nil {
		return false
	}
	return string(magic[:]) == "koly"
}

// Open opens a UDIF image.
func Open(path string) (*Reader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if st.Size() < 512 {
		f.Close()
		return nil, ErrNotDMG
	}
	koly := make([]byte, 512)
	if _, err := f.ReadAt(koly, st.Size()-512); err != nil || string(koly[0:4]) != "koly" {
		f.Close()
		return nil, ErrNotDMG
	}
	dataForkOff := int64(binary.BigEndian.Uint64(koly[24:32]))
	xmlOff := int64(binary.BigEndian.Uint64(koly[216:224]))
	xmlLen := int64(binary.BigEndian.Uint64(koly[224:232]))
	if xmlLen <= 0 || xmlOff < 0 || xmlOff+xmlLen > st.Size() {
		f.Close()
		return nil, fmt.Errorf("dmg: invalid XML offset")
	}
	xmlBytes := make([]byte, xmlLen)
	if _, err := f.ReadAt(xmlBytes, xmlOff); err != nil {
		f.Close()
		return nil, err
	}
	blkx, err := parseBlkx(xmlBytes)
	if err != nil {
		f.Close()
		return nil, err
	}
	r := &Reader{f: f, cache: map[int][]byte{}}
	var maxEnd int64
	for _, raw := range blkx {
		cs, err := parseMish(raw, dataForkOff)
		if err != nil {
			f.Close()
			return nil, err
		}
		for _, c := range cs {
			end := int64(c.sector+c.sectors) * sectorSize
			if end > maxEnd {
				maxEnd = end
			}
			r.chunks = append(r.chunks, c)
		}
	}
	r.size = maxEnd
	if sec := int64(binary.BigEndian.Uint64(koly[492:500])); sec > 0 && sec*sectorSize > r.size {
		// koly sector count is authoritative when larger
		r.size = sec * sectorSize
	}
	return r, nil
}

func (r *Reader) Close() error { return r.f.Close() }

func (r *Reader) Size() int64 { return r.size }

func (r *Reader) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("dmg: negative offset")
	}
	if off >= r.size {
		return 0, io.EOF
	}
	done := 0
	for done < len(p) {
		pos := off + int64(done)
		if pos >= r.size {
			return done, io.EOF
		}
		idx, c, ok := r.find(pos)
		if !ok {
			// hole: zeros
			n := len(p) - done
			if int64(n) > r.size-pos {
				n = int(r.size - pos)
			}
			for i := 0; i < n; i++ {
				p[done+i] = 0
			}
			done += n
			continue
		}
		data, err := r.chunkData(idx, c)
		if err != nil {
			return done, err
		}
		inner := pos - int64(c.sector)*sectorSize
		if inner >= int64(len(data)) {
			return done, io.ErrUnexpectedEOF
		}
		n := copy(p[done:], data[inner:])
		done += n
	}
	return done, nil
}

func (r *Reader) find(pos int64) (int, chunk, bool) {
	sec := uint64(pos / sectorSize)
	for i, c := range r.chunks {
		if sec >= c.sector && sec < c.sector+c.sectors {
			return i, c, true
		}
	}
	return 0, chunk{}, false
}

func (r *Reader) chunkData(idx int, c chunk) ([]byte, error) {
	r.mu.Lock()
	if b, ok := r.cache[idx]; ok {
		r.mu.Unlock()
		return b, nil
	}
	r.mu.Unlock()

	outLen := int(c.sectors) * sectorSize
	var out []byte
	switch c.typ {
	case blockZero, blockIgnore:
		out = make([]byte, outLen)
	case blockRaw:
		out = make([]byte, c.dataLen)
		if _, err := r.f.ReadAt(out, c.dataOff); err != nil && err != io.EOF {
			return nil, err
		}
		if len(out) < outLen {
			out = append(out, make([]byte, outLen-len(out))...)
		}
	case blockZlib:
		comp := make([]byte, c.dataLen)
		if _, err := r.f.ReadAt(comp, c.dataOff); err != nil && err != io.EOF {
			return nil, err
		}
		zr, err := zlib.NewReader(bytes.NewReader(comp))
		if err != nil {
			return nil, fmt.Errorf("dmg: zlib: %w", err)
		}
		out, err = io.ReadAll(zr)
		zr.Close()
		if err != nil {
			return nil, fmt.Errorf("dmg: zlib: %w", err)
		}
	case blockBzip2:
		comp := make([]byte, c.dataLen)
		if _, err := r.f.ReadAt(comp, c.dataOff); err != nil && err != io.EOF {
			return nil, err
		}
		decoded, err := io.ReadAll(bzip2.NewReader(bytes.NewReader(comp)))
		if err != nil {
			return nil, fmt.Errorf("dmg: bzip2: %w", err)
		}
		out = decoded
	case blockADC:
		return nil, fmt.Errorf("dmg: unsupported codec ADC (0x%08x)", c.typ)
	case blockLZFSE:
		return nil, fmt.Errorf("dmg: unsupported codec LZFSE (0x%08x)", c.typ)
	default:
		return nil, fmt.Errorf("dmg: unsupported block type 0x%08x", c.typ)
	}

	r.mu.Lock()
	r.cache[idx] = out
	r.order = append(r.order, idx)
	if len(r.order) > maxCache {
		old := r.order[0]
		r.order = r.order[1:]
		delete(r.cache, old)
	}
	r.mu.Unlock()
	return out, nil
}

func parseMish(b []byte, dataForkOff int64) ([]chunk, error) {
	if len(b) < 204 || string(b[0:4]) != "mish" {
		return nil, errors.New("dmg: bad mish block")
	}
	baseSector := binary.BigEndian.Uint64(b[8:16])
	dataOffset := int64(binary.BigEndian.Uint64(b[24:32]))
	count := binary.BigEndian.Uint32(b[200:204])
	if int(count) > (len(b)-204)/40 {
		return nil, errors.New("dmg: truncated mish table")
	}
	var out []chunk
	for i := uint32(0); i < count; i++ {
		e := b[204+i*40 : 204+(i+1)*40]
		typ := binary.BigEndian.Uint32(e[0:4])
		if typ == blockComment || typ == blockLast {
			continue
		}
		sec := binary.BigEndian.Uint64(e[8:16])
		n := binary.BigEndian.Uint64(e[16:24])
		off := int64(binary.BigEndian.Uint64(e[24:32]))
		ln := int64(binary.BigEndian.Uint64(e[32:40]))
		out = append(out, chunk{
			typ:     typ,
			sector:  baseSector + sec,
			sectors: n,
			dataOff: dataForkOff + dataOffset + off,
			dataLen: ln,
		})
	}
	return out, nil
}

// plist parsing: find blkx data entries.
type plist struct {
	Dict dict `xml:"dict"`
}

type dict struct {
	Keys   []string `xml:"key"`
	Dicts  []dict   `xml:"dict"`
	Arrays []array  `xml:"array"`
	Data   []string `xml:"data"`
}

type array struct {
	Dicts []blkxDict `xml:"dict"`
}

type blkxDict struct {
	Keys []string `xml:"key"`
	Data []string `xml:"data"`
}

func parseBlkx(xmlBytes []byte) ([][]byte, error) {
	// Use a token walk so nested structure is reliable.
	dec := xml.NewDecoder(bytes.NewReader(xmlBytes))
	var (
		inBlkx   bool
		arrayDep int
		wantData bool
		out      [][]byte
		lastKey  string
	)
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("dmg: plist: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "array" && inBlkx {
				arrayDep++
			}
			if t.Name.Local == "data" && inBlkx && arrayDep > 0 {
				wantData = true
			}
		case xml.EndElement:
			if t.Name.Local == "array" && inBlkx {
				arrayDep--
				if arrayDep == 0 {
					inBlkx = false
				}
			}
			if t.Name.Local == "data" {
				wantData = false
			}
		case xml.CharData:
			text := strings.TrimSpace(string(t))
			if text == "" {
				continue
			}
			if text == "blkx" && !inBlkx {
				inBlkx = true
				lastKey = text
				continue
			}
			_ = lastKey
			if wantData {
				raw, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(text), ""))
				if err != nil {
					return nil, fmt.Errorf("dmg: base64 blkx: %w", err)
				}
				out = append(out, raw)
				wantData = false
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("dmg: no blkx tables")
	}
	return out, nil
}
