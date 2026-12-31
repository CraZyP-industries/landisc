package rawdisc

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Nero Burning ROM (.nrg) v1 ("NERO") and v2 ("NER5") reader.
//
// Footer format:
//   - v2: last 12 bytes = "NER5" + uint64 BE offset to chunk table
//   - v1: last 8 bytes  = "NERO" + uint32 BE offset to chunk table
// Chunks (big-endian): 4-byte ID + uint32 BE payload length + payload.
// Supports DAOX/DAOI (Disc-At-Once), ETN2/ETNF (Track-At-Once), and CDTX (CD-TEXT).
func (d *Disc) openNRG(path string) error {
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
	if size < 12 {
		f.Close()
		return ErrNotRaw
	}

	var tail [12]byte
	if _, err := f.ReadAt(tail[:], size-12); err != nil {
		f.Close()
		return err
	}
	var chunkOff int64
	var footerSize int64
	if string(tail[0:4]) == "NER5" {
		chunkOff = int64(binary.BigEndian.Uint64(tail[4:12]))
		footerSize = 12
		d.Format = "nrg-v2"
	} else if string(tail[4:8]) == "NERO" {
		chunkOff = int64(binary.BigEndian.Uint32(tail[8:12]))
		footerSize = 8
		d.Format = "nrg-v1"
	} else {
		f.Close()
		return ErrNotRaw
	}
	if chunkOff < 0 || chunkOff >= size-footerSize {
		f.Close()
		return fmt.Errorf("rawdisc: invalid nrg chunk offset %d in %s", chunkOff, filepath.Base(path))
	}

	metaLen := size - footerSize - chunkOff
	if metaLen > 16<<20 {
		f.Close()
		return fmt.Errorf("rawdisc: nrg metadata too large in %s", filepath.Base(path))
	}
	meta := make([]byte, metaLen)
	if _, err := f.ReadAt(meta, chunkOff); err != nil && err != io.EOF {
		f.Close()
		return err
	}

	type nrgTrack struct {
		num      int
		secSize  int64
		mode     byte
		index0   int64
		index1   int64
		endOff   int64
		startLBA int64
		hasLBA   bool
	}
	var tracks []nrgTrack
	var nextTrackNum = 1

	pos := 0
	for pos+8 <= len(meta) {
		id := string(meta[pos : pos+4])
		clen := int(binary.BigEndian.Uint32(meta[pos+4 : pos+8]))
		pos += 8
		if id == "END!" {
			break
		}
		if clen < 0 || pos+clen > len(meta) {
			break
		}
		chunk := meta[pos : pos+clen]
		pos += clen

		switch id {
		case "DAOX":
			// 22-byte header + 42-byte track entries (64-bit offsets).
			if len(chunk) < 22 {
				continue
			}
			mcn := strings.TrimRight(string(chunk[4:17]), "\x00 ")
			if validCatalog(mcn) {
				d.b6tMCN = mcn
			}
			firstTrk := int(chunk[20])
			if firstTrk <= 0 {
				firstTrk = 1
			}
			for off, i := 22, 0; off+42 <= len(chunk); off, i = off+42, i+1 {
				secSz := int64(binary.BigEndian.Uint16(chunk[off+12 : off+14]))
				mode := chunk[off+14]
				idx0 := int64(binary.BigEndian.Uint64(chunk[off+18 : off+26]))
				idx1 := int64(binary.BigEndian.Uint64(chunk[off+26 : off+34]))
				endO := int64(binary.BigEndian.Uint64(chunk[off+34 : off+42]))
				tracks = append(tracks, nrgTrack{
					num: firstTrk + i, secSize: secSz, mode: mode,
					index0: idx0, index1: idx1, endOff: endO,
				})
			}

		case "DAOI":
			// 22-byte header + 30-byte track entries (32-bit offsets).
			if len(chunk) < 22 {
				continue
			}
			mcn := strings.TrimRight(string(chunk[4:17]), "\x00 ")
			if validCatalog(mcn) {
				d.b6tMCN = mcn
			}
			firstTrk := int(chunk[20])
			if firstTrk <= 0 {
				firstTrk = 1
			}
			for off, i := 22, 0; off+30 <= len(chunk); off, i = off+30, i+1 {
				secSz := int64(binary.BigEndian.Uint16(chunk[off+12 : off+14]))
				mode := chunk[off+14]
				idx0 := int64(binary.BigEndian.Uint32(chunk[off+18 : off+22]))
				idx1 := int64(binary.BigEndian.Uint32(chunk[off+22 : off+26]))
				endO := int64(binary.BigEndian.Uint32(chunk[off+26 : off+30]))
				tracks = append(tracks, nrgTrack{
					num: firstTrk + i, secSize: secSz, mode: mode,
					index0: idx0, index1: idx1, endOff: endO,
				})
			}

		case "ETN2":
			// 32-byte entries: offset(8), size(8), mode(4), startLBA(4), reserved(8).
			for off := 0; off+32 <= len(chunk); off += 32 {
				tOff := int64(binary.BigEndian.Uint64(chunk[off : off+8]))
				tLen := int64(binary.BigEndian.Uint64(chunk[off+8 : off+16]))
				mode := byte(binary.BigEndian.Uint32(chunk[off+16 : off+20]))
				lba := int64(binary.BigEndian.Uint32(chunk[off+20 : off+24]))
				secSz := nrgModeSectorSize(mode)
				tracks = append(tracks, nrgTrack{
					num: nextTrackNum, secSize: secSz, mode: mode,
					index0: tOff, index1: tOff, endOff: tOff + tLen,
					startLBA: lba, hasLBA: true,
				})
				nextTrackNum++
			}

		case "ETNF":
			// 20-byte entries: offset(4), size(4), mode(4), startLBA(4), reserved(4).
			for off := 0; off+20 <= len(chunk); off += 20 {
				tOff := int64(binary.BigEndian.Uint32(chunk[off : off+4]))
				tLen := int64(binary.BigEndian.Uint32(chunk[off+4 : off+8]))
				mode := byte(binary.BigEndian.Uint32(chunk[off+8 : off+12]))
				lba := int64(binary.BigEndian.Uint32(chunk[off+12 : off+16]))
				secSz := nrgModeSectorSize(mode)
				tracks = append(tracks, nrgTrack{
					num: nextTrackNum, secSize: secSz, mode: mode,
					index0: tOff, index1: tOff, endOff: tOff + tLen,
					startLBA: lba, hasLBA: true,
				})
				nextTrackNum++
			}

		case "CDTX":
			if len(chunk) > 0 {
				d.cdText = append([]byte(nil), chunk...)
			}
		}
	}

	if len(tracks) == 0 {
		// Fallback: treat data before chunkOff as a single cooked 2048-byte data track.
		if chunkOff >= 2048 && chunkOff%2048 == 0 {
			tracks = append(tracks, nrgTrack{
				num: 1, secSize: 2048, mode: 0x00,
				index0: 0, index1: 0, endOff: chunkOff,
			})
		} else {
			f.Close()
			return fmt.Errorf("rawdisc: no tracks found in nrg %s", filepath.Base(path))
		}
	}

	d.files = append(d.files, f)
	var curLBA int64
	for _, tr := range tracks {
		if tr.secSize <= 0 {
			tr.secSize = nrgModeSectorSize(tr.mode)
		}
		if tr.hasLBA {
			curLBA = tr.startLBA
		}
		startOff := tr.index0
		if startOff < 0 || startOff > tr.endOff {
			startOff = tr.index1
		}
		totalBytes := tr.endOff - startOff
		if totalBytes <= 0 {
			continue
		}
		nSec := totalBytes / tr.secSize
		if nSec <= 0 {
			continue
		}
		pregapSec := int64(0)
		if tr.index1 > startOff {
			pregapSec = (tr.index1 - startOff) / tr.secSize
		}
		store, subKind, audio, modeNum, ctl := nrgTrackLayout(tr.mode, tr.secSize)
		idx0 := int64(-1)
		if pregapSec > 0 {
			idx0 = curLBA
		}
		d.segments = append(d.segments, segment{
			f: f, off: startOff, n: nSec, start: curLBA,
			size: tr.secSize, audio: audio, store: store, subKind: subKind,
		})
		d.Tracks = append(d.Tracks, Track{
			Number: tr.num, Audio: audio, Mode: modeNum, Control: ctl,
			Start: curLBA + pregapSec, Index0: idx0, Session: 1,
		})
		curLBA += nSec
	}
	d.LeadOut = curLBA
	if len(d.segments) == 0 {
		d.Close()
		return fmt.Errorf("rawdisc: empty nrg %s", filepath.Base(path))
	}
	return nil
}

func nrgModeSectorSize(mode byte) int64 {
	switch mode {
	case 0x00, 0x03: // Mode 1 2048, Mode 2 Form 1 2048
		return 2048
	case 0x02: // Mode 2 2336
		return 2336
	case 0x05, 0x06, 0x07, 0x0f, 0x10, 0x11: // Raw 2352 (Mode 1, Mode 2, Audio)
		return 2352
	default:
		return 2048
	}
}

func nrgTrackLayout(mode byte, secSize int64) (store, subKind byte, audio bool, modeNum int, ctl byte) {
	switch mode {
	case 0x07: // Audio
		audio = true
		modeNum = 0
		ctl = 0x00
	case 0x02, 0x03, 0x06, 0x11: // Mode 2
		modeNum = 2
		ctl = 0x04
	default: // Mode 1
		modeNum = 1
		ctl = 0x04
	}
	switch secSize {
	case 2048:
		if modeNum == 2 {
			store = storeForm1_2048
		} else {
			store = storeUser2048
		}
	case 2336:
		store = storeMode2_2336
	case 2448:
		store = storeRaw
		subKind = subPacked96
	default:
		store = storeRaw
	}
	return
}
