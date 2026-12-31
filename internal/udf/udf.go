// Package udf reads UDF (ISO/IEC 13346, OSTA UDF) volumes in userspace, using
// the BSD-3 licensed golift.io/udf reader.
package udf

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"golang.org/x/text/unicode/norm"

	golift "golift.io/udf"
)

// ErrNotUDF means no UDF volume was found.
var ErrNotUDF = errors.New("not a UDF volume")

const sector = 2048

// Detect looks for a UDF Volume Recognition Sequence (BEA01 followed by
// NSR02 or NSR03) starting at sector 16.
func Detect(r io.ReaderAt) bool {
	bea := false
	for lba := int64(16); lba < 16+64; lba++ {
		b := make([]byte, 7)
		if _, err := r.ReadAt(b, lba*sector); err != nil {
			return false
		}
		id := string(b[1:6])
		switch id {
		case "BEA01":
			bea = true
		case "NSR02", "NSR03":
			if bea {
				return true
			}
		case "TEA01":
			return false
		}
		if b[0] == 0 && id == "\x00\x00\x00\x00\x00" {
			return false
		}
	}
	return false
}

// Entry is a file or directory.
type Entry struct {
	Path  string
	IsDir bool
	Size  int64

	f golift.File
}

// Volume is an opened UDF volume.
type Volume struct {
	u     *golift.Udf
	label string
}

// Open opens the UDF volume on a 2048-byte logical sector stream.
func Open(r io.ReaderAt) (*Volume, error) {
	u, err := golift.NewUdfFromReader(r)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotUDF, err)
	}
	v := &Volume{u: u}
	if s, err := u.LogicalVolumeIdentifier(); err == nil {
		v.label = strings.TrimSpace(s)
	}
	if v.label == "" {
		if s, err := u.VolumeIdentifier(); err == nil {
			v.label = strings.TrimSpace(s)
		}
	}
	return v, nil
}

// Label returns the logical volume identifier.
func (v *Volume) Label() string { return v.label }

// Revision returns the UDF revision in BCD, e.g. 0x0102 for UDF 1.02,
// 0x0250 for UDF 2.50, 0x0260 for UDF 2.60, or 0 when omitted.
func (v *Volume) Revision() uint16 {
	return v.u.Revision()
}

// Format returns "udf" with the revision when known, e.g. "udf-2.01" or "udf-2.50".
func (v *Volume) Format() string {
	if rev := v.u.Revision(); rev != 0 {
		return fmt.Sprintf("udf-%x.%02x", rev>>8, rev&0xff)
	}
	return "udf"
}

// MediaHint inspects root directory names and the UDF revision to suggest the
// optical disc family ("bd", "hddvd", "dvd", or "").
func (v *Volume) MediaHint() string {
	children, err := v.u.ReadDir(nil)
	if err == nil {
		var hasBDMV, hasHVDVD, hasVideoTS bool
		for i := range children {
			if !children[i].IsDir() {
				continue
			}
			switch strings.ToUpper(safe(children[i].Name())) {
			case "HVDVD_TS", "ADV_OBJ":
				hasHVDVD = true
			case "BDMV", "CERTIFICATE":
				hasBDMV = true
			case "VIDEO_TS", "AUDIO_TS":
				hasVideoTS = true
			}
		}
		if hasHVDVD {
			return "hddvd"
		}
		if hasBDMV {
			return "bd"
		}
		if hasVideoTS {
			return "dvd"
		}
	}
	if v.u.Revision() >= 0x0250 {
		return "bd"
	}
	return ""
}

func safe(name string) string {
	name = norm.NFC.String(name)
	name = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == 0 || r < 0x20 {
			return '_'
		}
		return r
	}, name)
	if name == "." || name == ".." {
		return ""
	}
	return name
}

// List returns all entries.
func (v *Volume) List() ([]Entry, error) {
	var out []Entry
	var walk func(f *golift.File, prefix string, depth int) error
	walk = func(f *golift.File, prefix string, depth int) error {
		if depth > 64 {
			return errors.New("udf: directory nesting too deep")
		}
		var fe *golift.FileEntry
		if f != nil {
			var err error
			fe, err = f.FileEntry()
			if err != nil {
				return err
			}
		}
		children, err := v.u.ReadDir(fe)
		if err != nil {
			return err
		}
		for i := range children {
			c := children[i]
			name := safe(c.Name())
			if name == "" {
				continue
			}
			p := name
			if prefix != "" {
				p = prefix + "/" + name
			}
			e := Entry{Path: p, IsDir: c.IsDir(), Size: c.Size(), f: c}
			out = append(out, e)
			if c.IsDir() {
				if err := walk(&children[i], p, depth+1); err != nil {
					return err
				}
			}
			if len(out) > 2_000_000 {
				return errors.New("udf: too many entries")
			}
		}
		return nil
	}
	if err := walk(nil, "", 0); err != nil {
		return nil, err
	}
	return out, nil
}

// WriteTo streams an entry's contents to w.
func (v *Volume) WriteTo(e Entry, w io.Writer) (int64, error) {
	rd, err := e.f.NewReader()
	if err != nil {
		return 0, err
	}
	return io.Copy(w, rd)
}
