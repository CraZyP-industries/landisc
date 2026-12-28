package cue

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

type segment struct {
	f     *os.File
	start int64 // byte offset in the file of the first sector used
	n     int64 // number of sectors
}

// Reader presents the data track of a cue sheet as 2048-byte logical sectors.
// It implements io.ReaderAt, so file-system readers can use it directly.
type Reader struct {
	sheet    *Sheet
	track    Track
	segs     []segment
	files    []*os.File
	sectors  int64
	mode2fm2 bool
}

// Open parses the cue sheet at path and opens its data track.
func Open(path string) (*Reader, error) {
	sh, err := Parse(path)
	if err != nil {
		return nil, err
	}
	tr, ok := sh.DataTrack()
	if !ok {
		return nil, errors.New("cue: no data track")
	}
	r := &Reader{sheet: sh, track: tr}
	start := tr.Index1
	if start < 0 {
		start = tr.Index0
	}
	if start < 0 {
		start = 0
	}
	ss := int64(tr.sectorSize)
	for fi := tr.FileIndex; fi < len(sh.Files); fi++ {
		f, err := os.Open(sh.Files[fi])
		if err != nil {
			r.Close()
			return nil, fmt.Errorf("cue: %w", err)
		}
		r.files = append(r.files, f)
		st, err := f.Stat()
		if err != nil {
			r.Close()
			return nil, err
		}
		var off int64
		if fi == tr.FileIndex {
			off = int64(start) * ss
		}
		if off > st.Size() {
			r.Close()
			return nil, errors.New("cue: track INDEX lies past the end of the file")
		}
		n := (st.Size() - off) / ss
		if fi > tr.FileIndex {
			// Stop at the first later FILE whose tracks use another sector size.
			if sz, ok := sh.fileSectorSize(fi); ok && sz != tr.sectorSize {
				break
			}
		}
		r.segs = append(r.segs, segment{f: f, start: off, n: n})
		r.sectors += n
	}
	return r, nil
}

func (sh *Sheet) fileSectorSize(fi int) (int, bool) {
	for _, t := range sh.Tracks {
		if t.FileIndex == fi {
			return t.sectorSize, true
		}
	}
	return 0, false
}

// Sheet returns the parsed cue sheet.
func (r *Reader) Sheet() *Sheet { return r.sheet }

// Track returns the data track in use.
func (r *Reader) Track() Track { return r.track }

// Sectors returns the number of logical sectors available.
func (r *Reader) Sectors() int64 { return r.sectors }

// Mode returns a short label such as "mode2/2352".
func (r *Reader) Mode() string { return strings.ToLower(r.track.Mode) }

// Close closes all opened files.
func (r *Reader) Close() error {
	var err error
	for _, f := range r.files {
		if e := f.Close(); e != nil && err == nil {
			err = e
		}
	}
	r.files = nil
	return err
}

// ReadSector reads logical sector lba (2048 bytes of user data).
func (r *Reader) ReadSector(lba int64) ([]byte, error) {
	if lba < 0 || lba >= r.sectors {
		return nil, io.EOF
	}
	ss := int64(r.track.sectorSize)
	for _, sg := range r.segs {
		if lba >= sg.n {
			lba -= sg.n
			continue
		}
		buf := make([]byte, 2048)
		off := sg.start + lba*ss + int64(r.track.dataOffset)
		n, err := sg.f.ReadAt(buf, off)
		if err != nil && !(err == io.EOF && n == 2048) {
			return nil, err
		}
		return buf, nil
	}
	return nil, io.EOF
}

// ReadAt implements io.ReaderAt over the logical 2048-byte sector stream.
func (r *Reader) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("negative offset")
	}
	done := 0
	for done < len(p) {
		lba := (off + int64(done)) / 2048
		in := (off + int64(done)) % 2048
		sec, err := r.ReadSector(lba)
		if err != nil {
			return done, err
		}
		n := copy(p[done:], sec[in:])
		done += n
	}
	return done, nil
}

// AudioTrack describes where an audio track lives, for optional WAV export.
type AudioTrack struct {
	Number int
	File   string
	Start  int64 // byte offset
	Length int64 // bytes, -1 if unknown
}
