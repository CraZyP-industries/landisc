package rip

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ErrProtected is returned for discs with CSS or AACS encryption.
var ErrProtected = errors.New("disc is encrypted (CSS or AACS); landisc-rip does not read encrypted video discs")

// Options controls a rip.
type Options struct {
	Output     string // output path: .cue for CDs, .iso for DVDs
	Retries    int    // retries per sector after the first read fails
	Subchannel bool   // try to save subchannel data to a .sub file
	Log        io.Writer
}

// Result summarizes a rip.
type Result struct {
	Kind       string // "cd" or "dvd"
	Files      []string
	Sectors    int64
	Unreadable []int64
	Subchannel bool
}

func (o Options) logf(format string, args ...any) {
	if o.Log != nil {
		fmt.Fprintf(o.Log, format+"\n", args...)
	}
}

// currentProfile returns the current MMC profile (0x08 CD-ROM, 0x10 DVD-ROM, 0x40 BD-ROM...).
func currentProfile(d Device) (uint16, error) {
	b, err := d.Exec([]byte{0x46, 0x02, 0, 0, 0, 0, 0, 0, 8, 0}, 8, nil)
	if err != nil {
		return 0, err
	}
	if len(b) < 8 {
		return 0, fmt.Errorf("short GET CONFIGURATION response")
	}
	return binary.BigEndian.Uint16(b[6:8]), nil
}

// CheckEncryption refuses CSS-protected DVDs and AACS-protected Blu-ray discs.
// It returns the profile.
func CheckEncryption(d Device) (uint16, error) {
	prof, err := currentProfile(d)
	if err != nil {
		prof = 0
	}
	switch {
	case prof >= 0x40 && prof <= 0x43:
		return prof, fmt.Errorf("%w: Blu-ray video discs use AACS", ErrProtected)
	case prof >= 0x08 && prof <= 0x0a:
		return prof, nil
	}
	// DVD or unknown profile: READ DVD STRUCTURE, format 0x01 (copyright information).
	b, err := d.Exec([]byte{0xad, 0, 0, 0, 0, 0, 0, 0x01, 0, 8, 0, 0}, 8, nil)
	if err != nil {
		if prof == 0 {
			return prof, nil // likely a CD in a drive that does not answer these commands
		}
		return prof, nil
	}
	if len(b) >= 6 {
		switch b[4] {
		case 0x01:
			return prof, fmt.Errorf("%w: the DVD uses CSS", ErrProtected)
		case 0x02:
			return prof, fmt.Errorf("%w: the disc uses CPRM", ErrProtected)
		}
	}
	return prof, nil
}

func isDVDProfile(p uint16) bool {
	return p >= 0x10 && p <= 0x1f || p >= 0x2b && p <= 0x2c
}

// Rip reads the disc in d and writes the image.
func Rip(d Device, o Options) (*Result, error) {
	if o.Retries < 0 {
		o.Retries = 0
	}
	prof, err := CheckEncryption(d)
	if err != nil {
		return nil, err
	}
	if isDVDProfile(prof) {
		return ripDVD(d, o)
	}
	return ripCD(d, o)
}

func outputBase(p string) string {
	ext := strings.ToLower(filepath.Ext(p))
	switch ext {
	case ".cue", ".bin", ".iso", ".sub":
		return strings.TrimSuffix(p, filepath.Ext(p))
	}
	return p
}

// readCD reads n sectors from lba with READ CD. want is the expected sector
// type (0 any, 1 CD-DA, 2 mode 1, 3 mode 2). sub asks for raw P-W subchannel.
func readCD(d Device, lba int64, n int, want byte, sub bool) ([]byte, error) {
	c := make([]byte, 12)
	c[0] = 0xbe
	c[1] = want << 2
	binary.BigEndian.PutUint32(c[2:6], uint32(int32(lba)))
	c[6], c[7], c[8] = byte(n>>16), byte(n>>8), byte(n)
	c[9] = 0xf8 // sync, all headers, user data, EDC/ECC
	size := sectorSize
	if sub {
		c[10] = 1
		size += subSize
	}
	return d.Exec(c, n*size, nil)
}

// detectMode2 reports whether a data track uses Mode 2 sectors.
func detectMode2(d Device, lba int64) bool {
	s, err := readCD(d, lba, 1, 0, false)
	if err != nil || len(s) < 16 {
		return false
	}
	return hasSync(s) && s[15] == 2
}

func ripCD(d Device, o Options) (*Result, error) {
	toc, err := ReadFullTOC(d)
	if err != nil {
		return nil, fmt.Errorf("read TOC: %w", err)
	}
	for i := range toc.Tracks {
		if !toc.Tracks[i].Audio() {
			toc.Tracks[i].Mode2 = detectMode2(d, toc.Tracks[i].Start)
		}
	}
	base := outputBase(o.Output)
	binPath, cuePath, subPath := base+".bin", base+".cue", base+".sub"
	bin, err := os.Create(binPath)
	if err != nil {
		return nil, err
	}
	defer bin.Close()
	bw := bufio.NewWriter(bin)

	start := toc.Tracks[0].Start
	if start > 0 {
		start = 0
	}
	res := &Result{Kind: "cd", Sectors: toc.LeadOut - start}
	useSub := o.Subchannel
	var sub *os.File
	var sw *bufio.Writer
	if useSub {
		if sub, err = os.Create(subPath); err != nil {
			return nil, err
		}
		defer sub.Close()
		sw = bufio.NewWriter(sub)
	}
	o.logf("CD: %d tracks, %d sectors", len(toc.Tracks), res.Sectors)

	const chunk = 20
	lba := start
	for lba < toc.LeadOut {
		n := int(toc.LeadOut - lba)
		if n > chunk {
			n = chunk
		}
		// Do not mix audio and data in one READ CD when the drive cares about the type.
		tr := toc.TrackAt(lba)
		for i := 1; i < n; i++ {
			if toc.TrackAt(lba+int64(i)).Audio() != tr.Audio() {
				n = i
				break
			}
		}
		want := byte(2)
		if tr.Audio() {
			want = 1
		} else if tr.Mode2 {
			want = 3
		}
		data, err := readChunk(d, lba, n, want, useSub, 0)
		if err != nil && useSub {
			// The drive may not return raw subchannel; continue without it.
			if _, e2 := readChunk(d, lba, n, want, false, 0); e2 == nil {
				o.logf("drive does not return raw subchannel; writing without .sub")
				useSub = false
			}
		}
		if err == nil && len(data) >= n*sectorLen(useSub) {
			for i := 0; i < n; i++ {
				sec, sb := splitSector(data, i, useSub)
				bw.Write(sec)
				if useSub {
					sw.Write(DeinterleaveSub(sb))
				}
			}
			lba += int64(n)
			continue
		}
		// Fall back to single sectors with retries.
		for i := 0; i < n; i++ {
			l := lba + int64(i)
			t := toc.TrackAt(l)
			w := byte(2)
			if t.Audio() {
				w = 1
			} else if t.Mode2 {
				w = 3
			}
			data, err := readChunk(d, l, 1, w, useSub, o.Retries)
			if err == nil && w != 0 && len(data) < sectorLen(useSub) {
				err = io.ErrUnexpectedEOF
			}
			if err != nil && w != 0 {
				// Some drives reject a specific expected sector type.
				if d2, e2 := readChunk(d, l, 1, 0, useSub, o.Retries); e2 == nil {
					data, err = d2, nil
				}
			}
			sec := make([]byte, sectorSize)
			var sb []byte
			if err == nil && len(data) >= sectorSize {
				copy(sec, data[:sectorSize])
				if useSub && len(data) >= sectorSize+subSize {
					sb = data[sectorSize : sectorSize+subSize]
				}
			} else {
				res.Unreadable = append(res.Unreadable, l)
				mode := 1
				if t.Mode2 {
					mode = 2
				}
				if t.Audio() {
					// Audio has no EDC; store silence.
				} else {
					MarkUnreadable(sec, l, mode)
				}
				o.logf("sector %d unreadable: %v", l, err)
			}
			bw.Write(sec)
			if useSub {
				if sb != nil {
					sw.Write(DeinterleaveSub(sb))
				} else {
					sw.Write(SynthSub(toc, l))
				}
			}
		}
		lba += int64(n)
	}
	if err := bw.Flush(); err != nil {
		return nil, err
	}
	res.Files = append(res.Files, binPath)
	cf, err := os.Create(cuePath)
	if err != nil {
		return nil, err
	}
	if err := WriteCUE(cf, toc, filepath.Base(binPath)); err != nil {
		cf.Close()
		return nil, err
	}
	cf.Close()
	res.Files = append(res.Files, cuePath)
	if useSub {
		sw.Flush()
		res.Files = append(res.Files, subPath)
		res.Subchannel = true
	} else if sub != nil {
		sub.Close()
		os.Remove(subPath)
	}
	return res, nil
}

func sectorLen(sub bool) int {
	if sub {
		return sectorSize + subSize
	}
	return sectorSize
}

func splitSector(data []byte, i int, sub bool) (sec, sb []byte) {
	o := i * sectorLen(sub)
	sec = data[o : o+sectorSize]
	if sub {
		sb = data[o+sectorSize : o+sectorSize+subSize]
	}
	return sec, sb
}

// readChunk reads with up to retries extra attempts.
func readChunk(d Device, lba int64, n int, want byte, sub bool, retries int) ([]byte, error) {
	var err error
	var data []byte
	for attempt := 0; attempt <= retries; attempt++ {
		data, err = readCD(d, lba, n, want, sub)
		if err == nil && len(data) >= n*sectorLen(sub) {
			return data, nil
		}
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
	}
	return data, err
}

func ripDVD(d Device, o Options) (*Result, error) {
	cap, err := d.Exec([]byte{0x25, 0, 0, 0, 0, 0, 0, 0, 0, 0}, 8, nil)
	if err != nil || len(cap) < 8 {
		return nil, fmt.Errorf("read capacity: %v", err)
	}
	last := int64(binary.BigEndian.Uint32(cap[0:4]))
	bs := binary.BigEndian.Uint32(cap[4:8])
	if bs != 2048 {
		return nil, fmt.Errorf("unexpected DVD block size %d", bs)
	}
	total := last + 1
	base := outputBase(o.Output)
	isoPath := base + ".iso"
	f, err := os.Create(isoPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	bw := bufio.NewWriter(f)
	res := &Result{Kind: "dvd", Sectors: total}
	read := func(lba int64, n int, retries int) ([]byte, error) {
		c := make([]byte, 12)
		c[0] = 0xa8
		binary.BigEndian.PutUint32(c[2:6], uint32(lba))
		binary.BigEndian.PutUint32(c[6:10], uint32(n))
		var data []byte
		var err error
		for a := 0; a <= retries; a++ {
			data, err = d.Exec(c, n*2048, nil)
			if err == nil && len(data) >= n*2048 {
				return data, nil
			}
			if err == nil {
				err = io.ErrUnexpectedEOF
			}
		}
		return data, err
	}
	for lba := int64(0); lba < total; {
		n := int(total - lba)
		if n > 16 {
			n = 16
		}
		data, err := read(lba, n, 0)
		if err == nil {
			bw.Write(data[:n*2048])
			lba += int64(n)
			continue
		}
		for i := 0; i < n; i++ {
			data, err := read(lba+int64(i), 1, o.Retries)
			if err != nil {
				res.Unreadable = append(res.Unreadable, lba+int64(i))
				data = make([]byte, 2048)
				o.logf("sector %d unreadable: %v", lba+int64(i), err)
			}
			bw.Write(data[:2048])
		}
		lba += int64(n)
	}
	if err := bw.Flush(); err != nil {
		return nil, err
	}
	res.Files = []string{isoPath}
	return res, nil
}
