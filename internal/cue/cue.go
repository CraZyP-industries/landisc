// Package cue parses CUE sheets and exposes the data track of a BIN/CUE (or
// ISO/CUE) disc image as a stream of 2048-byte logical sectors.
//
// Supported track modes: MODE1/2048, MODE1/2352, MODE2/2048, MODE2/2336 and
// MODE2/2352 (Form 1 user data). AUDIO tracks are recognised so mixed-mode
// (data + audio) discs work; only the first data track is used for the file
// system. Multi-FILE sheets are supported: sectors continue into the next FILE
// in sheet order.
package cue

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Track is one TRACK entry of a cue sheet.
type Track struct {
	Number    int    `json:"number"`
	Mode      string `json:"mode"`       // e.g. MODE1/2352, AUDIO
	File      string `json:"file"`       // resolved path of the FILE holding the track
	FileIndex int    `json:"file_index"` // index of that FILE in the sheet
	Index0    int    `json:"index0"`     // INDEX 00 in frames within the file, -1 if absent
	Index1    int    `json:"index1"`     // INDEX 01 in frames within the file, -1 if absent

	sectorSize int
	dataOffset int
	isData     bool
}

// IsData reports whether the track holds data (not audio).
func (t Track) IsData() bool { return t.isData }

// SectorSize returns the raw sector size of the track in its FILE.
func (t Track) SectorSize() int { return t.sectorSize }

// Sheet is a parsed cue sheet.
type Sheet struct {
	Path   string
	Files  []string
	Tracks []Track
}

func splitFields(line string) []string {
	var out []string
	var cur strings.Builder
	inQ := false
	has := false
	for _, r := range line {
		switch {
		case r == '"':
			inQ = !inQ
			has = true
		case (r == ' ' || r == '\t') && !inQ:
			if has {
				out = append(out, cur.String())
				cur.Reset()
				has = false
			}
		default:
			cur.WriteRune(r)
			has = true
		}
	}
	if has {
		out = append(out, cur.String())
	}
	return out
}

func parseMSF(s string) (int, error) {
	parts := strings.Split(s, ":")
	if len(parts) != 3 {
		return 0, fmt.Errorf("bad time %q", s)
	}
	var v [3]int
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return 0, fmt.Errorf("bad time %q", s)
		}
		v[i] = n
	}
	return (v[0]*60+v[1])*75 + v[2], nil
}

func modeInfo(mode string) (sector, offset int, data bool, err error) {
	m := strings.ToUpper(mode)
	switch m {
	case "AUDIO":
		return 2352, 0, false, nil
	case "MODE1/2048":
		return 2048, 0, true, nil
	case "MODE1/2352":
		return 2352, 16, true, nil
	case "MODE2/2048":
		return 2048, 0, true, nil
	case "MODE2/2336":
		return 2336, 8, true, nil
	case "MODE2/2352":
		return 2352, 24, true, nil
	case "CDI/2336":
		return 2336, 8, true, nil
	case "CDI/2352":
		return 2352, 24, true, nil
	}
	return 0, 0, false, fmt.Errorf("unsupported track mode %q", mode)
}

// resolveFile finds the FILE named in a cue sheet, relative to the sheet.
// Names are matched case-insensitively when the exact name is missing, which
// helps with sheets written on case-insensitive systems.
func resolveFile(cuePath, name string) string {
	dir := filepath.Dir(cuePath)
	name = strings.ReplaceAll(name, "\\", "/")
	p := filepath.Join(dir, filepath.FromSlash(name))
	if _, err := os.Stat(p); err == nil {
		return p
	}
	// case-insensitive search in the target directory
	d := filepath.Dir(p)
	base := filepath.Base(p)
	ents, err := os.ReadDir(d)
	if err == nil {
		for _, e := range ents {
			if strings.EqualFold(e.Name(), base) {
				return filepath.Join(d, e.Name())
			}
		}
	}
	// some sheets carry a full path from another machine; try the base name
	if filepath.Dir(filepath.FromSlash(name)) != "." {
		return resolveFile(cuePath, filepath.Base(filepath.FromSlash(name)))
	}
	return p
}

// Parse reads a cue sheet.
func Parse(path string) (*Sheet, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sh := &Sheet{Path: path}
	sc := bufio.NewScanner(io.LimitReader(f, 4<<20))
	curFile := -1
	curTrack := -1
	for sc.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\ufeff"))
		if line == "" {
			continue
		}
		fl := splitFields(line)
		if len(fl) == 0 {
			continue
		}
		switch strings.ToUpper(fl[0]) {
		case "FILE":
			if len(fl) < 2 {
				return nil, errors.New("cue: FILE without a name")
			}
			sh.Files = append(sh.Files, resolveFile(path, fl[1]))
			curFile = len(sh.Files) - 1
		case "TRACK":
			if len(fl) < 3 {
				return nil, errors.New("cue: malformed TRACK line")
			}
			if curFile < 0 {
				return nil, errors.New("cue: TRACK before FILE")
			}
			n, err := strconv.Atoi(fl[1])
			if err != nil {
				return nil, fmt.Errorf("cue: bad track number %q", fl[1])
			}
			ss, off, data, err := modeInfo(fl[2])
			if err != nil {
				return nil, fmt.Errorf("cue: %w", err)
			}
			sh.Tracks = append(sh.Tracks, Track{Number: n, Mode: strings.ToUpper(fl[2]), File: sh.Files[curFile], FileIndex: curFile, Index0: -1, Index1: -1, sectorSize: ss, dataOffset: off, isData: data})
			curTrack = len(sh.Tracks) - 1
		case "INDEX":
			if curTrack < 0 || len(fl) < 3 {
				continue
			}
			fr, err := parseMSF(fl[2])
			if err != nil {
				return nil, fmt.Errorf("cue: %w", err)
			}
			switch fl[1] {
			case "00":
				sh.Tracks[curTrack].Index0 = fr
			case "01":
				sh.Tracks[curTrack].Index1 = fr
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(sh.Tracks) == 0 {
		return nil, errors.New("cue: no tracks")
	}
	return sh, nil
}

// DataTrack returns the first data track.
func (sh *Sheet) DataTrack() (Track, bool) {
	for _, t := range sh.Tracks {
		if t.isData {
			return t, true
		}
	}
	return Track{}, false
}

// AudioTracks returns the audio tracks.
func (sh *Sheet) AudioTracks() []Track {
	var out []Track
	for _, t := range sh.Tracks {
		if !t.isData {
			out = append(out, t)
		}
	}
	return out
}

// ReferencedFiles returns the absolute paths of the FILEs in the sheet.
func (sh *Sheet) ReferencedFiles() []string { return append([]string(nil), sh.Files...) }
