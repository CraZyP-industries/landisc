package rawdisc

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// cdrdao TOC/BIN (.toc) reader.
//
// Parses cdrdao text descriptors:
//   CD_ROM / CD_ROM_XA / CD_DA / CD_I
//   CATALOG "0123456789012"
//   TRACK <AUDIO|MODE1|MODE1_RAW|MODE2|MODE2_RAW|MODE2_FORM1|MODE2_FORM2|MODE2_FORM_MIX> [RW|RW_RAW]
//   PRE_EMPHASIS / COPY / FOUR_CHANNEL_AUDIO
//   PREGAP MM:SS:FF / START [MM:SS:FF] / SILENCE MM:SS:FF
//   FILE|AUDIOFILE|DATAFILE "path.bin" [start] [length]
func (d *Disc) openTOC(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	dir := filepath.Dir(path)
	opened := map[string]*os.File{}
	openRef := func(name string) (*os.File, int64, error) {
		full := name
		if !filepath.IsAbs(full) {
			full = filepath.Join(dir, name)
		}
		if _, err := os.Stat(full); err != nil {
			// Case-insensitive fallback in same directory.
			base := strings.ToLower(filepath.Base(name))
			if ents, rerr := os.ReadDir(dir); rerr == nil {
				for _, e := range ents {
					if strings.ToLower(e.Name()) == base {
						full = filepath.Join(dir, e.Name())
						break
					}
				}
			}
		}
		if ef, ok := opened[full]; ok {
			st, err := ef.Stat()
			if err != nil {
				return nil, 0, err
			}
			return ef, st.Size(), nil
		}
		nf, err := os.Open(full)
		if err != nil {
			return nil, 0, err
		}
		st, err := nf.Stat()
		if err != nil {
			nf.Close()
			return nil, 0, err
		}
		opened[full] = nf
		d.files = append(d.files, nf)
		return nf, st.Size(), nil
	}

	type curTrack struct {
		num     int
		audio   bool
		mode    int
		ctl     byte
		secSize int64
		store   byte
		subKind byte
		start   int64
		index0  int64
		pregap  int64
		hasData bool
	}

	var cur *curTrack
	var curLBA int64
	trackNum := 0

	flush := func() {
		if cur == nil {
			return
		}
		d.Tracks = append(d.Tracks, Track{
			Number: cur.num, Audio: cur.audio, Mode: cur.mode, Control: cur.ctl,
			Start: cur.start, Index0: cur.index0, Session: 1,
		})
		cur = nil
	}

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if i := strings.Index(line, "//"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		if line == "" {
			continue
		}
		fields := splitTOCFields(line)
		if len(fields) == 0 {
			continue
		}
		kw := strings.ToUpper(fields[0])
		switch kw {
		case "CATALOG":
			if len(fields) >= 2 {
				mcn := strings.Trim(fields[1], "\"")
				if validCatalog(mcn) {
					d.b6tMCN = mcn
				}
			}

		case "TRACK":
			flush()
			trackNum++
			if len(fields) < 2 {
				continue
			}
			t := &curTrack{num: trackNum, start: curLBA, index0: -1}
			modeKw := strings.ToUpper(fields[1])
			switch modeKw {
			case "AUDIO":
				t.audio = true
				t.mode = 0
				t.ctl = 0x00
				t.secSize = 2352
				t.store = storeRaw
			case "MODE1":
				t.mode = 1
				t.ctl = 0x04
				t.secSize = 2048
				t.store = storeUser2048
			case "MODE1_RAW":
				t.mode = 1
				t.ctl = 0x04
				t.secSize = 2352
				t.store = storeRaw
			case "MODE2":
				t.mode = 2
				t.ctl = 0x04
				t.secSize = 2336
				t.store = storeMode2_2336
			case "MODE2_RAW", "MODE2_FORM_MIX":
				t.mode = 2
				t.ctl = 0x04
				t.secSize = 2352
				t.store = storeRaw
			case "MODE2_FORM1":
				t.mode = 2
				t.ctl = 0x04
				t.secSize = 2048
				t.store = storeForm1_2048
			case "MODE2_FORM2":
				t.mode = 2
				t.ctl = 0x04
				t.secSize = 2324
				t.store = storeForm2
			default:
				t.mode = 1
				t.ctl = 0x04
				t.secSize = 2352
				t.store = storeRaw
			}
			if len(fields) >= 3 {
				subKw := strings.ToUpper(fields[2])
				if subKw == "RW" || subKw == "RW_RAW" {
					t.secSize += 96
					t.subKind = subPacked96
				}
			}
			cur = t

		case "PRE_EMPHASIS":
			if cur != nil {
				cur.ctl |= 0x01
			}
		case "COPY":
			if cur != nil {
				cur.ctl |= 0x02
			}
		case "FOUR_CHANNEL_AUDIO":
			if cur != nil {
				cur.ctl |= 0x08
			}

		case "PREGAP":
			if cur != nil && len(fields) >= 2 {
				if n, ok := parseTOCTime(fields[1]); ok && n > 0 {
					cur.index0 = curLBA
					curLBA += n
					cur.start = curLBA
				}
			}

		case "START":
			if cur != nil {
				if len(fields) >= 2 {
					if n, ok := parseTOCTime(fields[1]); ok && n > 0 {
						cur.index0 = cur.start
						cur.start = cur.start + n
					}
				} else if cur.hasData {
					cur.index0 = cur.start
					cur.start = curLBA
				}
			}

		case "SILENCE":
			if cur != nil && len(fields) >= 2 {
				if n, ok := parseTOCTime(fields[1]); ok && n > 0 {
					curLBA += n
				}
			}

		case "FILE", "AUDIOFILE", "DATAFILE":
			if cur == nil || len(fields) < 2 {
				continue
			}
			fname := strings.Trim(fields[1], "\"")
			rf, fsize, err := openRef(fname)
			if err != nil {
				d.Close()
				return fmt.Errorf("rawdisc: toc open %s: %w", fname, err)
			}
			var offBytes int64
			var lenSectors int64 = -1
			if kw == "DATAFILE" {
				// DATAFILE "file" [length]
				if len(fields) >= 3 {
					lenSectors = parseTOCLength(fields[2], cur.secSize)
				}
			} else {
				// FILE / AUDIOFILE "file" start [length]
				if len(fields) >= 3 {
					offBytes = parseTOCOffset(fields[2], cur.secSize)
				}
				if len(fields) >= 4 {
					lenSectors = parseTOCLength(fields[3], cur.secSize)
				}
			}
			if lenSectors < 0 {
				if fsize > offBytes {
					lenSectors = (fsize - offBytes) / cur.secSize
				} else {
					lenSectors = 0
				}
			}
			if lenSectors > 0 {
				d.segments = append(d.segments, segment{
					f: rf, off: offBytes, n: lenSectors, start: curLBA,
					size: cur.secSize, audio: cur.audio, store: cur.store, subKind: cur.subKind,
				})
				curLBA += lenSectors
				cur.hasData = true
			}
		}
	}
	flush()
	if err := sc.Err(); err != nil {
		d.Close()
		return err
	}
	if len(d.segments) == 0 {
		d.Close()
		return fmt.Errorf("rawdisc: no tracks in toc %s", filepath.Base(path))
	}
	d.Format = "cdrdao-toc"
	d.LeadOut = curLBA
	return nil
}

// TOCReferencedFiles returns absolute paths of data/audio files referenced by a
// cdrdao .toc descriptor (used by the library scanner to hide companion .bin files).
func TOCReferencedFiles(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	dir := filepath.Dir(path)
	seen := map[string]bool{}
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if i := strings.Index(line, "//"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		fields := splitTOCFields(line)
		if len(fields) < 2 {
			continue
		}
		switch strings.ToUpper(fields[0]) {
		case "FILE", "AUDIOFILE", "DATAFILE":
			name := strings.Trim(fields[1], "\"")
			full := name
			if !filepath.IsAbs(full) {
				full = filepath.Join(dir, name)
			}
			if abs, err := filepath.Abs(full); err == nil && !seen[abs] {
				seen[abs] = true
				out = append(out, abs)
			}
		}
	}
	return out
}

func splitTOCFields(s string) []string {
	var out []string
	var cur strings.Builder
	inQuote := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '"' {
			inQuote = !inQuote
			cur.WriteByte(c)
		} else if !inQuote && (c == ' ' || c == '	') {
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		} else {
			cur.WriteByte(c)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func parseTOCTime(s string) (int64, bool) {
	parts := strings.Split(s, ":")
	if len(parts) != 3 {
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n, true
		}
		return 0, false
	}
	m, err1 := strconv.Atoi(parts[0])
	sec, err2 := strconv.Atoi(parts[1])
	fr, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return 0, false
	}
	return int64((m*60+sec)*75 + fr), true
}

func parseTOCOffset(s string, secSize int64) int64 {
	if strings.HasPrefix(s, "#") {
		if n, err := strconv.ParseInt(s[1:], 10, 64); err == nil && n >= 0 {
			return n
		}
	}
	if n, ok := parseTOCTime(s); ok && n >= 0 {
		return n * secSize
	}
	return 0
}

func parseTOCLength(s string, secSize int64) int64 {
	if strings.HasPrefix(s, "#") {
		if n, err := strconv.ParseInt(s[1:], 10, 64); err == nil && n >= 0 {
			return n / secSize
		}
	}
	if n, ok := parseTOCTime(s); ok && n >= 0 {
		return n
	}
	return -1
}
