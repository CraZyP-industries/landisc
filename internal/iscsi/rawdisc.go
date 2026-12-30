package iscsi

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/CraZyP-industries/landisc/internal/rawdisc"
)

// Raw-disc support: when a slot holds a raw 2352-byte image (BIN/CUE,
// CloneCD, Alcohol 120%), the target can answer READ CD, READ CD MSF and
// READ SUB-CHANNEL from the stored raw sectors, report the real track
// layout, and reproduce the read errors of sectors stored with a bad EDC.

type rawState struct {
	mu      sync.Mutex
	entries map[string]*rawEntry // slot name -> entry
}

type rawEntry struct {
	gen    uint64
	source string
	d      *rawdisc.Disc // nil when the image is not a raw disc
	off    bool          // error reproduction turned off for this image
}

// rawDisc returns the raw disc loaded in the current slot, or nil.
func (cn *conn) rawDisc() (*rawEntry, *rawdisc.Disc) {
	sl, ok := cn.current()
	if !ok || !sl.Loaded || sl.SourcePath == "" {
		return nil, nil
	}
	s := cn.s
	s.raw.mu.Lock()
	defer s.raw.mu.Unlock()
	if s.raw.entries == nil {
		s.raw.entries = map[string]*rawEntry{}
	}
	if e, ok := s.raw.entries[sl.Name]; ok && e.gen == sl.Generation && e.source == sl.SourcePath {
		return e, e.d
	}
	if e, ok := s.raw.entries[sl.Name]; ok && e.d != nil {
		e.d.Close()
	}
	e := &rawEntry{gen: sl.Generation, source: sl.SourcePath}
	cooked := int64(cn.mediumBlocks())
	if d, err := rawdisc.Open(sl.SourcePath, cooked); err == nil {
		e.d = d
	}
	e.off = imageErrorsOff(sl.SourcePath) || s.imageListed(sl.Image)
	s.raw.entries[sl.Name] = e
	return e, e.d
}

func (s *Server) imageListed(name string) bool {
	for _, p := range s.ReadErrorsOff {
		if strings.EqualFold(filepath.ToSlash(p), filepath.ToSlash(name)) || strings.EqualFold(filepath.Base(p), filepath.Base(name)) {
			return true
		}
	}
	return false
}

// imageErrorsOff reads an optional sidecar "<image>.landisc" (YAML) with
// reproduce_read_errors: false.
func imageErrorsOff(source string) bool {
	b, err := os.ReadFile(source + ".landisc")
	if err != nil {
		return false
	}
	var sc struct {
		Reproduce *bool `yaml:"reproduce_read_errors"`
	}
	if yaml.Unmarshal(b, &sc) != nil || sc.Reproduce == nil {
		return false
	}
	return !*sc.Reproduce
}

// reproduceErrors reports whether bad-EDC sectors of this raw disc must fail
// READ(10)/READ(12). Default is on.
func (cn *conn) reproduceErrors(e *rawEntry) bool {
	if cn.s.ReproduceReadErrors != nil && !*cn.s.ReproduceReadErrors {
		return false
	}
	return e != nil && !e.off
}

// senseDataLBA is fixed-format sense data with the LBA in the information field.
func senseDataLBA(key, asc, ascq byte, lba uint32) []byte {
	s := senseData(key, asc, ascq)
	s[0] |= 0x80 // valid
	binary.BigEndian.PutUint32(s[3:7], lba)
	return s
}

func msfToLBA(m, s, f byte) int64 {
	return int64(m)*60*75 + int64(s)*75 + int64(f) - 150
}

func bcdByte(b byte) byte { return (b>>4)*10 + b&0x0f }

// trackAt returns the track that holds disc LBA dlba.
func trackAt(d *rawdisc.Disc, dlba int64) rawdisc.Track {
	cur := rawdisc.Track{Number: 1, Control: 4, Mode: 1, Index0: -1}
	if len(d.Tracks) > 0 {
		cur = d.Tracks[0]
	}
	for _, t := range d.Tracks {
		st := t.Start
		if t.Index0 >= 0 && t.Index0 < st {
			st = t.Index0
		}
		if dlba >= st {
			cur = t
		}
	}
	return cur
}

// synthQ builds the 16-byte formatted Q subchannel for cooked LBA lba.
func synthQ(d *rawdisc.Disc, lba int64) []byte {
	dlba := lba + d.Base()
	q := make([]byte, 16)
	if dlba >= d.LeadOut {
		q[0] = 0x41
		q[1] = 0xaa
		q[2] = 0x01
	} else {
		t := trackAt(d, dlba)
		q[0] = t.Control<<4 | 0x01
		q[1] = discNumber(t.Number)
		if dlba < t.Start {
			q[2] = 0x00 // pregap
			rel := t.Start - dlba - 1
			m := framesToMSF(rel)
			q[3], q[4], q[5] = toBCD(m[1]), toBCD(m[2]), toBCD(m[3])
		} else {
			q[2] = 0x01
			m := framesToMSF(dlba - t.Start)
			q[3], q[4], q[5] = toBCD(m[1]), toBCD(m[2]), toBCD(m[3])
		}
	}
	a := lbaToMSF(uint32(dlba))
	q[7], q[8], q[9] = toBCD(a[1]), toBCD(a[2]), toBCD(a[3])
	binary.BigEndian.PutUint16(q[10:12], crc16(q[:10]))
	return q
}

// framesToMSF splits a frame count without the 150-frame lead-in offset.
func framesToMSF(fr int64) [4]byte {
	if fr < 0 {
		fr = 0
	}
	return [4]byte{0, byte(fr / (75 * 60)), byte((fr / 75) % 60), byte(fr % 75)}
}

func toBCD(b byte) byte { return (b/10)<<4 | b%10 }

func crc16(b []byte) uint16 {
	crc := uint16(0)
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

// qSub returns the 16-byte formatted Q subchannel: from the stored
// subchannel when present, otherwise synthesized.
func qSub(d *rawdisc.Disc, lba int64) []byte {
	if sub := d.Subchannel(lba); sub != nil {
		return sub[12:28]
	}
	return synthQ(d, lba)
}

// synthRaw builds a Mode 1 raw sector from 2048 bytes of user data, for
// cooked images that store no raw sectors.
func synthRaw(user []byte, dlba int64) []byte {
	s := make([]byte, 2352)
	s[0] = 0
	for i := 1; i < 11; i++ {
		s[i] = 0xff
	}
	m := lbaToMSF(uint32(dlba))
	s[12], s[13], s[14], s[15] = toBCD(m[1]), toBCD(m[2]), toBCD(m[3]), 1
	copy(s[16:2064], user)
	binary.LittleEndian.PutUint32(s[2064:2068], rawdisc.EDC(s[:2064]))
	return s
}
