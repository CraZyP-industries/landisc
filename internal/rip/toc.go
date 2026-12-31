// Package rip reads a physical CD or DVD from a local drive and writes an
// image that LanDisc serves: BIN/CUE with raw 2352-byte sectors and a .sub
// subchannel file for CDs, or a plain .iso for unencrypted data DVDs.
//
// Sectors the drive cannot read are stored so that LanDisc reproduces the
// read error: data sectors get a deliberately wrong EDC, which is how
// LanDisc recognises unreadable sectors of protected discs.
//
// Discs with CSS or AACS encryption are refused. The tool never decrypts.
package rip

import (
	"encoding/binary"
	"fmt"
	"sort"
)

// Device sends SCSI commands to an optical drive.
type Device interface {
	// Exec runs cdb. dataIn is the expected data length for data-in commands.
	// It returns the transferred data. For data-out commands out is sent.
	Exec(cdb []byte, dataIn int, out []byte) ([]byte, error)
	Close() error
}

// CommandError is a SCSI command that failed with sense data.
type CommandError struct {
	Op         byte
	Key        byte
	ASC, ASCQ  byte
	NoSense    bool
	Underlying error
}

func (e *CommandError) Error() string {
	if e.Underlying != nil {
		return fmt.Sprintf("SCSI command %02Xh failed: %v", e.Op, e.Underlying)
	}
	return fmt.Sprintf("SCSI command %02Xh failed: sense %02X/%02X/%02X", e.Op, e.Key, e.ASC, e.ASCQ)
}

// Track is one track of a CD.
type Track struct {
	Session int
	Number  int
	Control byte // Q control nibble
	Mode2   bool // data track with Mode 2 sectors
	Start   int64
}

// Audio reports whether the track is CD-DA.
func (t Track) Audio() bool { return t.Control&0x4 == 0 }

// TOC is the track layout of a CD.
type TOC struct {
	Tracks   []Track
	LeadOut  int64
	Sessions int
	Raw      []byte // full TOC response, for reference
}

// bcd decodes a BCD byte.
func bcd(b byte) int { return int(b>>4)*10 + int(b&0x0f) }

func msfFrames(m, s, f byte) int64 { return int64(m)*60*75 + int64(s)*75 + int64(f) }

// ParseFullTOC parses a READ TOC/PMA/ATIP format 2 (full TOC) response.
// Addresses in the full TOC are MSF. Returns an error if no tracks are found.
func ParseFullTOC(b []byte) (*TOC, error) {
	if len(b) < 4 {
		return nil, fmt.Errorf("short full TOC response")
	}
	n := int(binary.BigEndian.Uint16(b[0:2])) + 2
	if n > len(b) {
		n = len(b)
	}
	t := &TOC{Sessions: int(b[3]), Raw: append([]byte(nil), b[:n]...)}
	lead := int64(-1)
	for o := 4; o+11 <= n; o += 11 {
		e := b[o : o+11]
		if e[1]>>4 != 1 {
			continue // only ADR 1 entries describe tracks
		}
		sess := int(e[0])
		point := e[3]
		switch {
		case point >= 1 && point <= 99:
			start := msfFrames(byte(bcd(e[8])), byte(bcd(e[9])), byte(bcd(e[10]))) - 150
			t.Tracks = append(t.Tracks, Track{Session: sess, Number: int(point), Control: e[1] & 0x0f, Start: start})
		case point == 0xa2 && (sess == t.Sessions || lead < 0):
			lead = msfFrames(byte(bcd(e[8])), byte(bcd(e[9])), byte(bcd(e[10]))) - 150
		}
	}
	if len(t.Tracks) == 0 {
		return nil, fmt.Errorf("full TOC has no track entries")
	}
	sort.SliceStable(t.Tracks, func(i, j int) bool { return t.Tracks[i].Start < t.Tracks[j].Start })
	if lead < 0 {
		return nil, fmt.Errorf("full TOC has no lead-out")
	}
	t.LeadOut = lead
	if t.Sessions < 1 {
		t.Sessions = 1
	}
	return t, nil
}

// ParseTOC parses a READ TOC/PMA/ATIP format 0 response (MSF or LBA form).
func ParseTOC(b []byte, msf bool) (*TOC, error) {
	if len(b) < 4 {
		return nil, fmt.Errorf("short TOC response")
	}
	n := int(binary.BigEndian.Uint16(b[0:2])) + 2
	if n > len(b) {
		n = len(b)
	}
	t := &TOC{Sessions: 1, Raw: append([]byte(nil), b[:n]...)}
	lead := int64(-1)
	for o := 4; o+8 <= n; o += 8 {
		e := b[o : o+8]
		var addr int64
		if msf {
			addr = msfFrames(e[5], e[6], e[7]) - 150
		} else {
			addr = int64(int32(binary.BigEndian.Uint32(e[4:8])))
		}
		if e[2] == 0xaa {
			lead = addr
			continue
		}
		t.Tracks = append(t.Tracks, Track{Session: 1, Number: int(e[2]), Control: e[1] & 0x0f, Start: addr})
	}
	if len(t.Tracks) == 0 || lead < 0 {
		return nil, fmt.Errorf("TOC has no tracks or lead-out")
	}
	t.LeadOut = lead
	return t, nil
}

// TrackAt returns the track holding disc LBA lba.
func (t *TOC) TrackAt(lba int64) Track {
	cur := t.Tracks[0]
	for _, tr := range t.Tracks {
		if lba >= tr.Start {
			cur = tr
		}
	}
	return cur
}

// ReadFullTOC reads the full TOC, falling back to the formatted TOC.
func ReadFullTOC(d Device) (*TOC, error) {
	// READ TOC/PMA/ATIP, format 2, MSF.
	data, err := d.Exec([]byte{0x43, 0x02, 0x02, 0, 0, 0, 0, 0x10, 0x00, 0}, 4096, nil)
	if err == nil {
		if t, perr := ParseFullTOC(data); perr == nil {
			return t, nil
		}
	}
	data, err2 := d.Exec([]byte{0x43, 0x02, 0x00, 0, 0, 0, 0, 0x10, 0x00, 0}, 4096, nil)
	if err2 != nil {
		if err != nil {
			return nil, err
		}
		return nil, err2
	}
	return ParseTOC(data, true)
}
