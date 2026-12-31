package discimage

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/CraZyP-industries/landisc/internal/rawdisc"
)

const (
	cddaSampleRate   = 44100
	cddaChannels     = 2
	cddaBitsPerSamp  = 16
	cddaSectorBytes  = 2352
	cddaSectorsPerS  = 75
	cdxaForm2Bytes   = 2324
)

// WriteWAVHeader writes a standard 44-byte RIFF/WAVE header for 44.1 kHz
// 16-bit signed little-endian stereo PCM audio of dataBytes length.
func WriteWAVHeader(w io.Writer, dataBytes uint32) error {
	var hdr [44]byte
	copy(hdr[0:4], "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:8], 36+dataBytes)
	copy(hdr[8:12], "WAVE")
	copy(hdr[12:16], "fmt ")
	binary.LittleEndian.PutUint32(hdr[16:20], 16) // PCM fmt chunk size
	binary.LittleEndian.PutUint16(hdr[20:22], 1)  // AudioFormat = 1 (PCM)
	binary.LittleEndian.PutUint16(hdr[22:24], cddaChannels)
	binary.LittleEndian.PutUint32(hdr[24:28], cddaSampleRate)
	binary.LittleEndian.PutUint32(hdr[28:32], cddaSampleRate*cddaChannels*(cddaBitsPerSamp/8))
	binary.LittleEndian.PutUint16(hdr[32:34], cddaChannels*(cddaBitsPerSamp/8))
	binary.LittleEndian.PutUint16(hdr[34:36], cddaBitsPerSamp)
	copy(hdr[36:40], "data")
	binary.LittleEndian.PutUint32(hdr[40:44], dataBytes)
	_, err := w.Write(hdr[:])
	return err
}

// EncodeCDA builds a standard 44-byte Windows RIFF CDDA (.cda) shortcut file
// for an audio track starting at startLBA with length lenSectors (75 sectors/s).
func EncodeCDA(trackNum uint16, discSerial uint32, startLBA, lenSectors uint32) []byte {
	var buf [44]byte
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], 36)
	copy(buf[8:12], "CDDA")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 24)
	binary.LittleEndian.PutUint16(buf[20:22], 1) // CDA version 1
	binary.LittleEndian.PutUint16(buf[22:24], trackNum)
	binary.LittleEndian.PutUint32(buf[24:28], discSerial)
	binary.LittleEndian.PutUint32(buf[28:32], startLBA)   // HSG start
	binary.LittleEndian.PutUint32(buf[32:36], lenSectors) // HSG length
	// Red Book MSF start (LBA + 150 pregap offset)
	sMSF := lbaToRedBookMSF(startLBA + 150)
	lMSF := lbaToRedBookMSF(lenSectors)
	buf[36], buf[37], buf[38], buf[39] = sMSF[2], sMSF[1], sMSF[0], 0
	buf[40], buf[41], buf[42], buf[43] = lMSF[2], lMSF[1], lMSF[0], 0
	return buf[:]
}

func lbaToRedBookMSF(lba uint32) [3]byte {
	m := lba / (60 * 75)
	s := (lba / 75) % 60
	f := lba % 75
	return [3]byte{byte(m), byte(s), byte(f)}
}

// WriteRIFFCDXA wraps White Book (VCD/SVCD) or CD-ROM XA Mode 2 Form 2 raw
// 2352-byte sectors (or 2324-byte payloads) in a RIFF CDXA container so media
// players can open .DAT streams directly over SMB/AFP.
func WriteRIFFCDXA(w io.Writer, sectors [][]byte) (int64, error) {
	var dataSize uint32
	for _, s := range sectors {
		dataSize += uint32(len(s))
	}
	// RIFF CDXA header: "RIFF" + size + "CDXA" + "fmt " (16B) + "data" + dataSize
	var hdr [44]byte
	copy(hdr[0:4], "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:8], 36+dataSize)
	copy(hdr[8:12], "CDXA")
	copy(hdr[12:16], "fmt ")
	binary.LittleEndian.PutUint32(hdr[16:20], 16)
	// XA signature at fmt+6: "CDXA"
	copy(hdr[26:30], "CDXA")
	copy(hdr[36:40], "data")
	binary.LittleEndian.PutUint32(hdr[40:44], dataSize)
	n, err := w.Write(hdr[:])
	written := int64(n)
	if err != nil {
		return written, err
	}
	for _, s := range sectors {
		k, err := w.Write(s)
		written += int64(k)
		if err != nil {
			return written, err
		}
	}
	return written, nil
}

// extractAudioTracks writes TrackNN.wav and TrackNN.cda files for every audio
// track in rd (including Track00_HTOA.wav when Track 1 has an audio pregap at
// Index 0 before Index 1).
func extractAudioTracks(rd *rawdisc.Disc, dst string) (int, int64, error) {
	if rd == nil || len(rd.Tracks) == 0 {
		return 0, 0, nil
	}
	var files int
	var written int64
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return 0, 0, err
	}
	serial := uint32(rd.LeadOut) ^ (uint32(len(rd.Tracks)) << 24)

	for i, tr := range rd.Tracks {
		if !tr.Audio {
			continue
		}
		// HTOA: hidden audio in Track 1 pregap (INDEX 00 .. INDEX 01).
		if tr.Number == 1 && tr.Index0 >= 0 && tr.Index0 < tr.Start {
			n, err := writeTrackWAV(rd, filepath.Join(dst, "Track00_HTOA.wav"), tr.Index0, tr.Start)
			if err != nil {
				return files, written, err
			}
			if n > 0 {
				files++
				written += n
			}
		}
		end := rd.LeadOut
		if i+1 < len(rd.Tracks) {
			next := rd.Tracks[i+1]
			if next.Index0 >= 0 && next.Index0 >= tr.Start {
				end = next.Index0
			} else {
				end = next.Start
			}
		}
		if end <= tr.Start {
			continue
		}
		wavPath := filepath.Join(dst, fmt.Sprintf("Track%02d.wav", tr.Number))
		n, err := writeTrackWAV(rd, wavPath, tr.Start, end)
		if err != nil {
			return files, written, err
		}
		files++
		written += n

		cdaPath := filepath.Join(dst, fmt.Sprintf("Track%02d.cda", tr.Number))
		cda := EncodeCDA(uint16(tr.Number), serial, uint32(tr.Start), uint32(end-tr.Start))
		if err := os.WriteFile(cdaPath, cda, 0o644); err != nil {
			return files, written, err
		}
		files++
		written += int64(len(cda))
	}
	return files, written, nil
}

func writeTrackWAV(rd *rawdisc.Disc, path string, startDLBA, endDLBA int64) (int64, error) {
	if endDLBA <= startDLBA {
		return 0, nil
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	dataBytes := uint32((endDLBA - startDLBA) * cddaSectorBytes)
	if err := WriteWAVHeader(f, dataBytes); err != nil {
		return 0, err
	}
	written := int64(44)
	base := rd.Base()
	for dlba := startDLBA; dlba < endDLBA; dlba++ {
		sec, _, ok := rd.RawSector(dlba - base)
		if !ok || len(sec) < cddaSectorBytes {
			sec = make([]byte, cddaSectorBytes)
		}
		n, err := f.Write(sec[:cddaSectorBytes])
		written += int64(n)
		if err != nil {
			return written, err
		}
	}
	return written, nil
}
