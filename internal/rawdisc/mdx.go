package rawdisc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrMDXUnsupported is returned when an MDX image uses proprietary encryption
// or compression that has no open specification.
var ErrMDXUnsupported = errors.New("rawdisc: encrypted or compressed MDX images are not supported")

// DAEMON Tools MDX (.mdx) reader for unencrypted, uncompressed images.
//
// Header (64 bytes):
//   0x00..0x0F: "MEDIA DESCRIPTOR"
//   0x10..0x11: version (typically 2.0)
//   0x12..0x2B: copyright string (26 bytes)
//   0x30..0x37: uint64 LE offset to embedded MDS-like descriptor footer
//   0x38..0x3B: uint32 LE footer size
//   0x3C..0x3F: flags (bit 0 = compressed/encrypted)
//
// The embedded footer follows the MDS session/track block structure with data
// offsets pointing directly into the .mdx file itself.
func (d *Disc) openMDX(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	size := st.Size()
	if size < 64 {
		f.Close()
		return ErrNotRaw
	}
	var hdr [64]byte
	if _, err := f.ReadAt(hdr[:], 0); err != nil {
		f.Close()
		return err
	}
	if string(hdr[:16]) != "MEDIA DESCRIPTOR" {
		f.Close()
		return ErrNotRaw
	}
	footerOff := int64(binary.LittleEndian.Uint64(hdr[0x30:0x38]))
	footerLen := int64(binary.LittleEndian.Uint32(hdr[0x38:0x3c]))
	flags := binary.LittleEndian.Uint32(hdr[0x3c:0x40])
	if flags != 0 {
		f.Close()
		return ErrMDXUnsupported
	}
	if footerOff < 64 || footerOff >= size {
		f.Close()
		return fmt.Errorf("rawdisc: invalid mdx footer offset in %s", filepath.Base(path))
	}
	if footerLen <= 0 || footerOff+footerLen > size {
		footerLen = size - footerOff
	}
	if footerLen > 16<<20 {
		f.Close()
		return fmt.Errorf("rawdisc: mdx footer too large in %s", filepath.Base(path))
	}
	b := make([]byte, footerLen)
	if _, err := f.ReadAt(b, footerOff); err != nil {
		f.Close()
		return err
	}
	// Embedded descriptor uses the standard MDS header layout (0x58 bytes) when
	// present, or starts directly with session/track blocks.
	if len(b) < 0x58 || string(b[:16]) != "MEDIA DESCRIPTOR" {
		// Uncompressed raw-data fallback when footer is non-standard but data is 2048-byte ISO.
		dataLen := footerOff - 64
		if dataLen >= 2048 && dataLen%2048 == 0 {
			d.Format = "mdx"
			d.files = append(d.files, f)
			nSec := dataLen / 2048
			d.segments = append(d.segments, segment{
				f: f, off: 64, n: nSec, start: 0, size: 2048, store: storeUser2048,
			})
			d.Tracks = append(d.Tracks, Track{Number: 1, Mode: 1, Control: 0x04, Start: 0, Index0: -1, Session: 1})
			d.LeadOut = nSec
			return nil
		}
		f.Close()
		return ErrMDXUnsupported
	}

	dvd := le16(b[0x12:]) >= 0x10
	sessions := le16(b[0x14:])
	sessOff := int(le32(b[0x50:]))
	var blocks []mdsTrack
	leadOut := int64(-1)
	for s := 0; s < sessions && sessOff+0x18 <= len(b); s++ {
		sessNum := int(le16(b[sessOff+0x08:]))
		if sessNum == 0 {
			sessNum = s + 1
		}
		nData := int(b[sessOff+0x0a])
		tbOff := int(le32(b[sessOff+0x14:]))
		for i := 0; i < nData && tbOff+0x50 <= len(b); i++ {
			tb := b[tbOff : tbOff+0x50]
			tr := mdsTrack{
				mode:    int(tb[0x00] & 0x0f),
				subch:   int(tb[0x01]),
				ctl:     int(tb[0x02] & 0x0f),
				point:   int(tb[0x04]),
				secSize: le16(tb[0x10:]),
				plba:    int64(int32(le32(tb[0x24:]))),
				off:     int64(le64(tb[0x28:])),
				session: sessNum,
			}
			extraOff := int(le32(tb[0x0c:]))
			if dvd {
				tr.length = int64(extraOff)
				tr.haveExtra = tr.length > 0
			} else if extraOff > 0 && extraOff+8 <= len(b) {
				tr.pregap = int64(le32(b[extraOff:]))
				tr.length = int64(le32(b[extraOff+4:]))
				tr.haveExtra = true
			}
			if tr.point == 0xa2 {
				lo := int64((int(tb[0x09])*60+int(tb[0x0a]))*75+int(tb[0x0b])) - 150
				if lo > leadOut {
					leadOut = lo
				}
			} else if tr.point >= 1 && tr.point <= 99 {
				blocks = append(blocks, tr)
			}
			tbOff += 0x50
		}
		sessOff += 0x18
	}
	if len(blocks) == 0 {
		f.Close()
		return fmt.Errorf("rawdisc: no tracks in mdx %s", filepath.Base(path))
	}

	d.Format = "mdx"
	d.files = append(d.files, f)
	for i, tr := range blocks {
		if tr.secSize <= 0 {
			tr.secSize = 2048
		}
		nSec := tr.length
		if nSec <= 0 {
			nextOff := footerOff
			if i+1 < len(blocks) && blocks[i+1].off > tr.off {
				nextOff = blocks[i+1].off
			}
			nSec = (nextOff - tr.off) / int64(tr.secSize)
		}
		if nSec <= 0 {
			continue
		}
		audio := tr.mode == 1 || tr.mode == 9
		modeNum := 1
		if audio {
			modeNum = 0
		} else if tr.mode != 2 && tr.mode != 0x0a {
			modeNum = 2
		}
		store := byte(storeRaw)
		subKind := byte(subNone)
		if tr.subch == 8 {
			subKind = subPacked96
		}
		switch tr.secSize {
		case 2048:
			if modeNum == 2 {
				store = storeForm1_2048
			} else {
				store = storeUser2048
			}
		case 2336:
			store = storeMode2_2336
		}
		d.segments = append(d.segments, segment{
			f: f, off: tr.off, n: nSec, start: tr.plba,
			size: int64(tr.secSize), audio: audio, store: store, subKind: subKind,
		})
		idx0 := int64(-1)
		if tr.pregap > 0 {
			idx0 = tr.plba - tr.pregap
		}
		d.Tracks = append(d.Tracks, Track{
			Number: tr.point, Audio: audio, Mode: modeNum, Control: byte(tr.ctl),
			Start: tr.plba, Index0: idx0, Session: tr.session,
		})
		if end := tr.plba + nSec; end > leadOut {
			leadOut = end
		}
	}
	d.LeadOut = leadOut
	return nil
}

func le64(b []byte) uint64 { return binary.LittleEndian.Uint64(b) }
