package rawdisc

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// Identification is a catalog number or ISRC recorded on the disc.
type Identification struct {
	Value   string
	Control byte
	Frame   byte // binary frame number where the subchannel record was found
}

type identificationCache struct {
	once           sync.Once
	catalog        Identification
	isrc           map[int]Identification
	catalogFromSub bool
	isrcFromSub    map[int]bool
}

func qCRC(b []byte) uint16 {
	var crc uint16
	for _, x := range b {
		crc ^= uint16(x) << 8
		for i := 0; i < 8; i++ {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return ^crc
}

func bits(b []byte, start, count int) int {
	v := 0
	for i := start; i < start+count; i++ {
		v = v<<1 | int((b[i/8]>>(7-i%8))&1)
	}
	return v
}

func decodeMCN(q []byte) (string, bool) {
	var out [13]byte
	zero := true
	for i := range out {
		v := bits(q[1:10], i*4, 4)
		if v > 9 {
			return "", false
		}
		if v != 0 {
			zero = false
		}
		out[i] = byte('0' + v)
	}
	return string(out[:]), !zero
}

func decodeISRC(q []byte) (string, bool) {
	var out [12]byte
	for i := 0; i < 5; i++ {
		v := bits(q[1:10], i*6, 6)
		switch {
		case v <= 9 && i >= 2:
			out[i] = byte('0' + v)
		case v >= 0x11 && v <= 0x2a:
			out[i] = byte('A' + v - 0x11)
		default:
			return "", false
		}
	}
	for i := 0; i < 7; i++ {
		v := bits(q[1:10], 32+i*4, 4)
		if v > 9 {
			return "", false
		}
		out[5+i] = byte('0' + v)
	}
	return string(out[:]), true
}

func validCatalog(s string) bool {
	if len(s) != 13 || s == "0000000000000" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// Catalog returns the recorded media catalog number, if any.
func (d *Disc) Catalog() Identification {
	d.ids.once.Do(d.loadIdentification)
	return d.ids.catalog
}

// ISRC returns the recorded ISRC of a track, if any.
func (d *Disc) ISRC(track int) Identification {
	d.ids.once.Do(d.loadIdentification)
	return d.ids.isrc[track]
}

func (d *Disc) trackNumber(dlba int64) int {
	n := 1
	if len(d.Tracks) > 0 {
		n = d.Tracks[0].Number
	}
	for _, t := range d.Tracks {
		st := t.Start
		if t.Index0 >= 0 && t.Index0 < st {
			st = t.Index0
		}
		if dlba >= st {
			n = t.Number
		}
	}
	return n
}

func (d *Disc) loadIdentification() {
	d.ids.isrc = map[int]Identification{}
	d.ids.isrcFromSub = map[int]bool{}
	d.loadDeclaredIdentification()

	accept := func(dlba int64, q []byte) {
		adr := q[0] & 15
		if adr != 2 && adr != 3 {
			return
		}
		if qCRC(q[:10]) != uint16(q[10])<<8|uint16(q[11]) {
			return
		}
		frame := int(q[9]>>4)*10 + int(q[9]&15)
		if q[9]>>4 > 9 || q[9]&15 > 9 || frame > 74 {
			frame = 0
		}
		id := Identification{Control: q[0] >> 4, Frame: byte(frame)}
		if adr == 2 {
			if d.ids.catalogFromSub {
				return
			}
			if v, ok := decodeMCN(q); ok {
				id.Value = v
				d.ids.catalog = id
				d.ids.catalogFromSub = true
			}
			return
		}
		t := d.trackNumber(dlba)
		if _, exists := d.ids.isrcFromSub[t]; exists {
			return
		}
		if v, ok := decodeISRC(q); ok {
			id.Value = v
			d.ids.isrc[t] = id
			d.ids.isrcFromSub[t] = true
		}
	}

	const chunk = 512
	scan := func(f *os.File, off, first, count int64, interleaved bool) {
		size := int64(subSize)
		qoff := int64(0)
		if interleaved {
			size = rawSector + subSize
			qoff = rawSector
		}
		if count <= 0 || off < 0 {
			return
		}
		buf := make([]byte, chunk*size)
		for done := int64(0); done < count; done += chunk {
			n := int64(chunk)
			if count-done < n {
				n = count - done
			}
			got, _ := f.ReadAt(buf[:n*size], off+done*size)
			for i := int64(0); (i+1)*size <= int64(got); i++ {
				b := buf[i*size+qoff : (i+1)*size]
				if !interleaved {
					accept(first+done+i, b[12:24])
					continue
				}
				// ADR 2 and 3 both have the 001x pattern in the lower nibble.
				var q [12]byte
				for j := 0; j < 12; j++ {
					for k := 0; k < 8; k++ {
						q[j] |= ((b[j*8+k] >> 6) & 1) << (7 - k)
					}
				}
				accept(first+done+i, q[:])
			}
		}
	}
	end := d.LeadOut
	for _, s := range d.segments {
		if s.start+s.n > end {
			end = s.start + s.n
		}
	}
	if d.sub != nil {
		scan(d.sub, 0, d.subBase, end-d.subBase, false)
		return
	}
	for _, s := range d.segments {
		if !s.hasSub() {
			continue
		}
		switch s.subKind {
		case subLinear96:
			// Linear 96-byte PW subchannel stored inline after each sector.
			mainSz := s.mainSize()
			buf := make([]byte, chunk*s.size)
			for done := int64(0); done < s.n; done += chunk {
				n := int64(chunk)
				if s.n-done < n {
					n = s.n - done
				}
				got, _ := s.f.ReadAt(buf[:n*s.size], s.off+done*s.size)
				for i := int64(0); (i+1)*s.size <= int64(got); i++ {
					b := buf[i*s.size+mainSz : (i+1)*s.size]
					accept(s.start+done+i, b[12:24])
				}
			}
		case subQ16:
			// 16-byte Q subchannel stored inline after each sector.
			mainSz := s.mainSize()
			buf := make([]byte, chunk*s.size)
			for done := int64(0); done < s.n; done += chunk {
				n := int64(chunk)
				if s.n-done < n {
					n = s.n - done
				}
				got, _ := s.f.ReadAt(buf[:n*s.size], s.off+done*s.size)
				for i := int64(0); (i+1)*s.size <= int64(got); i++ {
					b := buf[i*s.size+mainSz : (i+1)*s.size]
					accept(s.start+done+i, b[:12])
				}
			}
		default:
			if s.size == rawSector+subSize {
				scan(s.f, s.off, s.start, s.n, true)
			}
		}
	}
}

// loadDeclaredIdentification reads catalog numbers and ISRCs recorded in a
// CUE sheet or CloneCD control file. Stored subchannel records take priority.
func (d *Disc) loadDeclaredIdentification() {
	if d.b6tMCN != "" && !d.ids.catalogFromSub && validCatalog(d.b6tMCN) {
		d.ids.catalog = Identification{Value: d.b6tMCN}
	}
	ext := strings.ToLower(filepath.Ext(d.Path))
	if ext != ".cue" && ext != ".ccd" {
		return
	}
	f, err := os.Open(d.Path)
	if err != nil {
		return
	}
	defer f.Close()
	track := 0
	catalogDone := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\ufeff"))
		var key, value string
		if ext == ".ccd" {
			if i := strings.IndexByte(line, ';'); i >= 0 {
				line = strings.TrimSpace(line[:i])
			}
			if strings.HasPrefix(line, "[") {
				section := strings.ToUpper(strings.Trim(line, "[]"))
				track = 0
				if strings.HasPrefix(section, "TRACK") {
					track, _ = strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(section, "TRACK")))
					key = ""
				} else if section == "DISC" {
					track = -1
				}
				continue
			}
			var ok bool
			key, value, ok = strings.Cut(line, "=")
			if !ok {
				continue
			}
			key = strings.ToUpper(strings.TrimSpace(key))
			value = strings.TrimSpace(value)
			if key == "CATALOG" && track != -1 {
				continue
			}
		} else {
			fl := strings.Fields(line)
			if len(fl) < 2 {
				continue
			}
			key = strings.ToUpper(fl[0])
			value = strings.Trim(fl[1], "\"")
			if key == "TRACK" {
				track, _ = strconv.Atoi(fl[1])
				continue
			}
		}
		switch key {
		case "CATALOG":
			if !catalogDone && validCatalog(value) {
				d.ids.catalog = Identification{Value: value}
				catalogDone = true
			}
		case "ISRC":
			value = strings.ToUpper(value)
			if track > 0 && validISRC(value) {
				d.ids.isrc[track] = Identification{Value: value, Control: d.trackControl(track)}
			}
		}
	}
}

func validISRC(s string) bool {
	if len(s) != 12 {
		return false
	}
	for i := 0; i < 12; i++ {
		c := s[i]
		digit := c >= '0' && c <= '9'
		upper := c >= 'A' && c <= 'Z'
		if i < 2 && !upper || i >= 2 && i < 5 && !upper && !digit || i >= 5 && !digit {
			return false
		}
	}
	return true
}

func (d *Disc) trackControl(n int) byte {
	for _, t := range d.Tracks {
		if t.Number == n {
			return t.Control
		}
	}
	return 0
}
