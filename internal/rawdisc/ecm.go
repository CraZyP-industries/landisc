package rawdisc

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
)

// Error Code Modeler (.ecm) random-access reader.
//
// Format (public ECM specification):
//   - 4-byte magic: "ECM\x00"
//   - Sequence of chunks until num == 0xFFFFFFFF (end marker):
//       header: varint with 2-bit type (0..3) and 5+7*k bit count-1
//       type 0: count verbatim bytes
//       type 1: count Mode 1 2352B sectors stored as 3B MSF + 2048B user data
//       type 2: count Mode 2 Form 1 2336B sectors stored as 4B subheader + 2048B user data
//       type 3: count Mode 2 Form 2 2336B sectors stored as 4B subheader + 2324B user data
//   - 4-byte trailing whole-stream EDC.
//
// openECM scans only the chunk headers (O(chunks), no full decompression) and
// reconstructs requested 2352-byte sectors on demand with Yellow Book sync,
// MSF header, and EDC.
type ecmChunk struct {
	typ     byte
	inOff   int64 // byte offset of chunk payload in .ecm file
	outOff  int64 // byte offset in reconstructed raw image
	outSize int64 // reconstructed byte length
	count   int64 // number of items (bytes for type 0, sectors for types 1..3)
}

type ecmReader struct {
	f         *os.File
	chunks    []ecmChunk
	totalSize int64
}

func openECMReader(path string) (*ecmReader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	var magic [4]byte
	if _, err := f.ReadAt(magic[:], 0); err != nil {
		f.Close()
		return nil, err
	}
	if string(magic[:]) != "ECM\x00" {
		f.Close()
		return nil, ErrNotRaw
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	fsize := st.Size()

	pos := int64(4)
	var outOff int64
	var chunks []ecmChunk
	var one [1]byte

	for pos < fsize {
		if _, err := f.ReadAt(one[:], pos); err != nil {
			f.Close()
			return nil, err
		}
		pos++
		b := one[0]
		typ := b & 0x03
		num := uint64((b >> 2) & 0x1f)
		bits := uint(5)
		for b&0x80 != 0 {
			if pos >= fsize || bits >= 56 {
				f.Close()
				return nil, fmt.Errorf("rawdisc: truncated ecm header in %s", filepath.Base(path))
			}
			if _, err := f.ReadAt(one[:], pos); err != nil {
				f.Close()
				return nil, err
			}
			pos++
			b = one[0]
			num |= uint64(b&0x7f) << bits
			bits += 7
		}
		if num == 0xffffffff {
			break // End of ECM stream
		}
		count := int64(num + 1)
		var inLen, outLen int64
		switch typ {
		case 0:
			inLen = count
			outLen = count
		case 1:
			inLen = count * (3 + 2048)
			outLen = count * 2352
		case 2:
			inLen = count * (4 + 2048)
			outLen = count * 2336
		case 3:
			inLen = count * (4 + 2324)
			outLen = count * 2336
		}
		if pos+inLen > fsize {
			f.Close()
			return nil, fmt.Errorf("rawdisc: truncated ecm chunk in %s", filepath.Base(path))
		}
		chunks = append(chunks, ecmChunk{
			typ: typ, inOff: pos, outOff: outOff, outSize: outLen, count: count,
		})
		pos += inLen
		outOff += outLen
	}

	if outOff == 0 {
		f.Close()
		return nil, fmt.Errorf("rawdisc: empty ecm %s", filepath.Base(path))
	}
	return &ecmReader{f: f, chunks: chunks, totalSize: outOff}, nil
}

func (e *ecmReader) Close() error { return e.f.Close() }

func (e *ecmReader) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= e.totalSize {
		return 0, io.EOF
	}
	done := 0
	for done < len(p) {
		pos := off + int64(done)
		if pos >= e.totalSize {
			return done, io.EOF
		}
		idx := sort.Search(len(e.chunks), func(i int) bool {
			return e.chunks[i].outOff+e.chunks[i].outSize > pos
		})
		if idx >= len(e.chunks) {
			return done, io.EOF
		}
		ch := e.chunks[idx]
		rel := pos - ch.outOff
		switch ch.typ {
		case 0:
			n := int(min(int64(len(p)-done), ch.outSize-rel))
			rn, err := e.f.ReadAt(p[done:done+n], ch.inOff+rel)
			done += rn
			if err != nil {
				return done, err
			}
		case 1:
			secIdx := rel / 2352
			secIn := int(rel % 2352)
			var rawIn [3 + 2048]byte
			if _, err := e.f.ReadAt(rawIn[:], ch.inOff+secIdx*int64(len(rawIn))); err != nil {
				return done, err
			}
			sec := reconstructECMType1(rawIn[:])
			n := copy(p[done:], sec[secIn:])
			done += n
		case 2:
			secIdx := rel / 2336
			secIn := int(rel % 2336)
			var rawIn [4 + 2048]byte
			if _, err := e.f.ReadAt(rawIn[:], ch.inOff+secIdx*int64(len(rawIn))); err != nil {
				return done, err
			}
			sec := reconstructECMType2(rawIn[:])
			n := copy(p[done:], sec[secIn:])
			done += n
		case 3:
			secIdx := rel / 2336
			secIn := int(rel % 2336)
			var rawIn [4 + 2324]byte
			if _, err := e.f.ReadAt(rawIn[:], ch.inOff+secIdx*int64(len(rawIn))); err != nil {
				return done, err
			}
			sec := reconstructECMType3(rawIn[:])
			n := copy(p[done:], sec[secIn:])
			done += n
		}
	}
	return done, nil
}

func reconstructECMType1(in []byte) [2352]byte {
	var s [2352]byte
	// 12-byte sync pattern: 00 FF*10 00
	for i := 1; i <= 10; i++ {
		s[i] = 0xff
	}
	copy(s[12:15], in[0:3]) // BCD MSF address
	s[15] = 0x01            // Mode 1
	copy(s[16:2064], in[3:2051])
	putLE32(s[2064:2068], EDC(s[:2064]))
	return s
}

func reconstructECMType2(in []byte) [2336]byte {
	var s [2336]byte
	copy(s[0:4], in[0:4])   // subheader
	copy(s[4:8], in[0:4])   // subheader copy
	copy(s[8:2056], in[4:2052])
	putLE32(s[2056:2060], EDC(s[:2056]))
	return s
}

func reconstructECMType3(in []byte) [2336]byte {
	var s [2336]byte
	copy(s[0:4], in[0:4])   // subheader
	copy(s[4:8], in[0:4])   // subheader copy
	copy(s[8:2332], in[4:2328])
	putLE32(s[2332:2336], EDC(s[:2332]))
	return s
}

func (d *Disc) openECM(path string) error {
	er, err := openECMReader(path)
	if err != nil {
		return err
	}
	d.ecm = er
	d.Format = "ecm"
	nSec := er.totalSize / rawSector
	if nSec <= 0 {
		er.Close()
		d.ecm = nil
		return fmt.Errorf("rawdisc: ecm %s smaller than one sector", filepath.Base(path))
	}
	mode := 1
	var hdr [16]byte
	if _, err := er.ReadAt(hdr[:], 0); err == nil && hdr[15] == 2 {
		mode = 2
	}
	d.Tracks = append(d.Tracks, Track{
		Number: 1, Audio: false, Mode: mode, Control: 0x04,
		Start: 0, Index0: -1, Session: 1,
	})
	d.LeadOut = nSec
	return nil
}
