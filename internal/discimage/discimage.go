// Package discimage opens disc images of every supported container (.iso,
// .img, .toast, .bin, .cue) and file system (ISO 9660, Joliet, Rock Ridge,
// UDF, HFS, HFS+), and writes the PC and Mac slot views.
package discimage

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/CraZyP-industries/landisc/internal/appledouble"
	"github.com/CraZyP-industries/landisc/internal/cue"
	"github.com/CraZyP-industries/landisc/internal/dmg"
	"github.com/CraZyP-industries/landisc/internal/hfs"
	"github.com/CraZyP-industries/landisc/internal/iso9660"
	"github.com/CraZyP-industries/landisc/internal/rawdisc"
	"github.com/CraZyP-industries/landisc/internal/udf"
)

// ErrUnknownFormat means no supported file system was found.
var ErrUnknownFormat = errors.New("no supported file system found in image")

// rawImage maps 2352-byte raw sectors of a standalone .bin to 2048-byte blocks.
type rawImage struct {
	f      *os.File
	size   int64
	secSz  int64
	dataAt int64
}

func (r *rawImage) ReadAt(p []byte, off int64) (int, error) {
	done := 0
	for done < len(p) {
		pos := off + int64(done)
		lba := pos / 2048
		in := pos % 2048
		buf := make([]byte, 2048-in)
		n, err := r.f.ReadAt(buf, lba*r.secSz+r.dataAt+in)
		if n > 0 {
			copy(p[done:], buf[:n])
			done += n
		}
		if err != nil {
			return done, err
		}
		if n == 0 {
			return done, io.EOF
		}
	}
	return done, nil
}

func sig(r io.ReaderAt, off int64, n int) string {
	b := make([]byte, n)
	if _, err := r.ReadAt(b, off); err != nil {
		return ""
	}
	return string(b)
}

// Image is an opened disc image.
type Image struct {
	Path string

	ra      io.ReaderAt
	closers []io.Closer

	iso     *iso9660.Image
	udf     *udf.Volume
	hfs     *hfs.Volume
	cueR    *cue.Reader
	rd      *rawdisc.Disc
	rawMode string // e.g. "mode2/2352" for raw sectors
	audio   bool   // audio-only CD: no file system, raw sectors served over iSCSI
	audioN  int    // number of audio tracks on an audio-only CD

	label  string
	format string
	isMac  bool
}

// Open opens an image. For .cue sheets the data track is located through the
// sheet; other files are probed for 2048-byte or raw 2352-byte sectors.
func Open(path string) (*Image, error) {
	im := &Image{Path: path}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".ccd", ".mds", ".b6t", ".b5t", ".nrg", ".cdi", ".mdx", ".toc", ".ecm", ".chd":
		// CloneCD, Alcohol 120% and BlindWrite descriptors: read the raw sectors
		// of the companion .img/.mdf/.b6i/.b5i as cooked 2048-byte blocks.
		rd, err := rawdisc.Open(path, 0)
		if err != nil {
			return nil, err
		}
		im.rd = rd
		im.closers = append(im.closers, rd)
		im.ra = &rawCooked{d: rd}
		im.rawMode = rd.Format
		if err := im.probe(); err != nil {
			if im.acceptAudioOnly(rd) {
				return im, nil
			}
			im.Close()
			return nil, err
		}
		return im, nil
	}
	if strings.EqualFold(filepath.Ext(path), ".cue") {
		cr, err := cue.Open(path)
		if err != nil {
			if im.openAudioOnly(path) {
				return im, nil
			}
			return nil, err
		}
		im.cueR = cr
		im.closers = append(im.closers, cr)
		im.ra = cr
		if m := cr.Mode(); m != "mode1/2048" && m != "mode2/2048" {
			im.rawMode = m
		}
	} else if dmg.IsDMG(path) {
		dr, err := dmg.Open(path)
		if err != nil {
			return nil, err
		}
		im.closers = append(im.closers, dr)
		im.ra = dr
	} else {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		im.closers = append(im.closers, f)
		st, _ := f.Stat()
		im.ra = f
		// Raw 2352-byte sectors? Look for a known signature at sector 16.
		if !known(f) {
			for _, off := range []int64{16, 24} {
				r := &rawImage{f: f, secSz: 2352, dataAt: off}
				if st != nil {
					r.size = st.Size()
				}
				if known(r) {
					im.ra = r
					if off == 16 {
						im.rawMode = "mode1/2352"
					} else {
						im.rawMode = "mode2/2352"
					}
					break
				}
			}
		}
	}
	if err := im.probe(); err != nil {
		im.Close()
		return nil, err
	}
	return im, nil
}

// openAudioOnly accepts a BIN/CUE whose tracks are all audio. Such a disc has
// no file system; the slot views are empty and the iSCSI drive serves the
// raw audio sectors.
func (im *Image) openAudioOnly(path string) bool {
	rd, err := rawdisc.Open(path, 0)
	if err != nil {
		return false
	}
	im.rd = rd
	im.closers = append(im.closers, rd)
	im.ra = &rawCooked{d: rd}
	im.rawMode = rd.Format
	if im.acceptAudioOnly(rd) {
		return true
	}
	im.Close()
	im.closers = nil
	im.ra = nil
	return false
}

// acceptAudioOnly marks the image as an audio-only CD when every track is audio.
func (im *Image) acceptAudioOnly(rd *rawdisc.Disc) bool {
	if len(rd.Tracks) == 0 || rd.Sectors() <= 0 {
		return false
	}
	for _, t := range rd.Tracks {
		if !t.Audio {
			return false
		}
	}
	im.audio = true
	im.audioN = len(rd.Tracks)
	im.format = fmt.Sprintf("audio cd (%s, %d audio)", rd.Format, im.audioN)
	im.label = "AUDIO CD"
	return true
}

// AudioOnly reports whether the image is an audio CD without a data track.
func (im *Image) AudioOnly() bool { return im.audio }

func known(r io.ReaderAt) bool {
	if sig(r, 16*2048+1, 5) == "CD001" {
		return true
	}
	if udf.Detect(r) || hfs.Detect(r) {
		return true
	}
	return false
}

func (im *Image) probe() error {
	var parts []string
	if i, err := iso9660.OpenReaderAt(im.ra); err == nil {
		im.iso = i
		parts = append(parts, i.Format())
		im.label = i.Label()
	}
	if udf.Detect(im.ra) {
		if u, err := udf.Open(im.ra); err == nil {
			im.udf = u
			parts = append(parts, u.Format())
			if im.iso == nil {
				im.label = u.Label()
			}
		}
	}
	if hfs.Detect(im.ra) {
		if h, err := hfs.Open(im.ra); err == nil {
			im.hfs = h
			im.isMac = true
			if im.iso != nil || im.udf != nil {
				parts = append(parts, h.Format()+"-hybrid")
			} else {
				parts = append(parts, h.Format())
				im.label = h.Label()
			}
		}
	}
	if len(parts) == 0 {
		return ErrUnknownFormat
	}
	im.format = strings.Join(parts, "+")
	if im.cueR != nil {
		im.format = "bin/cue " + im.cueR.Mode() + " " + im.format
		if n := len(im.cueR.Sheet().AudioTracks()); n > 0 {
			im.format += fmt.Sprintf(" +%d audio", n)
		}
	} else if im.rawMode != "" {
		im.format = "bin " + im.rawMode + " " + im.format
	}
	return nil
}

// Close releases the image.
func (im *Image) Close() error {
	if im.iso != nil {
		im.iso.Close()
	}
	var err error
	for _, c := range im.closers {
		if e := c.Close(); e != nil && err == nil {
			err = e
		}
	}
	return err
}

// Label returns the volume label.
func (im *Image) Label() string { return im.label }

// Format returns a description such as "iso9660+joliet" or "bin/cue mode2/2352 iso9660".
func (im *Image) Format() string { return im.format }

// IsMac reports whether the image holds an HFS or HFS+ volume.
func (im *Image) IsMac() bool { return im.isMac }

// Platform guesses a platform tag: "mac" for HFS volumes.
func (im *Image) Platform() string {
	if im.isMac {
		return "mac"
	}
	return ""
}

// AudioTracks returns the number of audio tracks in a cue sheet.
func (im *Image) AudioTracks() int {
	if im.cueR == nil {
		return 0
	}
	return len(im.cueR.Sheet().AudioTracks())
}

// Options controls extraction.
type Options struct {
	PCNames     string
	Symlinks    string
	AppleDouble bool // write ._* sidecars in the Mac view
}

func safeJoin(root, rel string) (string, bool) {
	t := filepath.Join(root, filepath.FromSlash(rel))
	r, err := filepath.Rel(root, t)
	if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(os.PathSeparator)) {
		return "", false
	}
	return t, true
}

// ExtractPC writes the PC view (data forks, PC names) into dst.
func (im *Image) ExtractPC(dst string, opt Options) (files int, written int64, err error) {
	switch {
	case im.audio:
		return extractAudioTracks(im.rd, dst)
	case im.udf != nil && (im.iso == nil || im.udf.Revision() >= 0x0250):
		return im.extractUDF(dst)
	case im.iso != nil:
		files, written, err = im.iso.Extract(dst, iso9660.ExtractOptions{Pref: iso9660.NamePreference(opt.PCNames), Symlinks: opt.Symlinks})
		if err == nil {
			af, aw, aerr := im.extractCompanionAudio(dst)
			files += af
			written += aw
			err = aerr
		}
		return files, written, err
	case im.udf != nil:
		return im.extractUDF(dst)
	case im.hfs != nil:
		return im.extractHFS(dst, false)
	}
	return 0, 0, ErrUnknownFormat
}

// ExtractMac writes the Mac view into dst: the HFS/HFS+ tree with AppleDouble
// sidecars when the image has an HFS volume, otherwise the same tree as the
// PC view.
func (im *Image) ExtractMac(dst string, opt Options) (files int, written int64, err error) {
	if im.hfs != nil {
		return im.extractHFS(dst, opt.AppleDouble)
	}
	return im.ExtractPC(dst, opt)
}

func (im *Image) extractUDF(dst string) (int, int64, error) {
	entries, err := im.udf.List()
	if err != nil {
		return 0, 0, err
	}
	root, _ := filepath.Abs(dst)
	var files int
	var written int64
	for _, e := range entries {
		t, ok := safeJoin(root, e.Path)
		if !ok {
			continue
		}
		if e.IsDir {
			if err := os.MkdirAll(t, 0o755); err != nil {
				return files, written, err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(t), 0o755); err != nil {
			return files, written, err
		}
		f, err := os.OpenFile(t, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return files, written, err
		}
		n, err := im.udf.WriteTo(e, f)
		f.Close()
		if err != nil {
			return files, written, fmt.Errorf("extract %s: %w", e.Path, err)
		}
		files++
		written += n
	}
	return files, written, nil
}

func (im *Image) extractHFS(dst string, ad bool) (int, int64, error) {
	nodes, err := im.hfs.Nodes()
	if err != nil {
		return 0, 0, err
	}
	root, _ := filepath.Abs(dst)
	var files int
	var written int64
	for i := range nodes {
		n := &nodes[i]
		t, ok := safeJoin(root, n.Path)
		if !ok || t == root {
			continue
		}
		if n.IsDir {
			if err := os.MkdirAll(t, 0o755); err != nil {
				return files, written, err
			}
			if ad && n.HasFinderInfo() {
				if err := appledouble.WriteSidecar(t, n.Finder, nil); err != nil {
					return files, written, err
				}
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(t), 0o755); err != nil {
			return files, written, err
		}
		data, err := im.hfs.ReadData(n)
		if err != nil {
			return files, written, fmt.Errorf("extract %s: %w", n.Path, err)
		}
		if err := os.WriteFile(t, data, 0o644); err != nil {
			return files, written, err
		}
		files++
		written += int64(len(data))
		if ad && (n.HasResourceFork() || n.HasFinderInfo()) {
			rsrc, err := im.hfs.ReadResource(n)
			if err != nil {
				return files, written, fmt.Errorf("resource fork %s: %w", n.Path, err)
			}
			if err := appledouble.WriteSidecar(t, n.Finder, rsrc); err != nil {
				return files, written, err
			}
			written += int64(len(rsrc))
		}
	}
	return files, written, nil
}

// Probe returns the format, label and Mac flag of an image without extracting.
func Probe(path string) (format, label string, mac bool, err error) {
	im, err := Open(path)
	if err != nil {
		return "unknown", "", false, err
	}
	defer im.Close()
	return im.Format(), im.Label(), im.IsMac(), nil
}

// WriteCookedISO writes the data track as 2048-byte logical sectors.
// BIN/CUE and raw 2352-byte images are cooked; plain ISO images are copied.
func (im *Image) WriteCookedISO(dst string) (int64, error) {
	f, err := os.Create(dst)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	var written int64
	buf := make([]byte, 2048)
	for {
		n, err := im.ra.ReadAt(buf, written)
		if n > 0 {
			// Keep whole sectors only.
			if n < 2048 {
				n -= n % 2048
			}
			if n > 0 {
				if _, werr := f.Write(buf[:n]); werr != nil {
					return written, werr
				}
				written += int64(n)
			}
		}
		if err != nil {
			if err == io.EOF {
				return written, nil
			}
			return written, err
		}
		if n == 0 {
			return written, nil
		}
	}
}

// rawCooked presents the cooked 2048-byte user data of a raw disc.
type rawCooked struct {
	d *rawdisc.Disc
}

func (r *rawCooked) Close() error { return r.d.Close() }

func (r *rawCooked) ReadAt(p []byte, off int64) (int, error) {
	done := 0
	for done < len(p) {
		pos := off + int64(done)
		lba := pos / 2048
		in := pos % 2048
		if lba >= r.d.Sectors() {
			return done, io.EOF
		}
		sec, audio, ok := r.d.RawSector(lba)
		if !ok {
			return done, io.EOF
		}
		at := 16
		if !audio && sec[15] == 2 {
			at = 24
		}
		n := copy(p[done:], sec[at+int(in):at+2048])
		done += n
	}
	return done, nil
}

// MediaHint inspects the opened filesystem(s) to suggest an optical disc family
// ("bd", "hddvd", "dvd", or "").
func (im *Image) MediaHint() string {
	if im.udf != nil {
		if h := im.udf.MediaHint(); h != "" {
			return h
		}
	}
	return ""
}

// MediaHintFromISO opens a cooked 2048-byte ISO file and returns a filesystem
// media hint ("bd", "hddvd", "dvd", or "") without extracting anything.
func MediaHintFromISO(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	if udf.Detect(f) {
		if u, err := udf.Open(f); err == nil {
			if h := u.MediaHint(); h != "" {
				return h
			}
		}
	}
	return ""
}

func (im *Image) extractCompanionAudio(dst string) (int, int64, error) {
	rd := im.rd
	if rd == nil && im.cueR != nil && len(im.cueR.Sheet().AudioTracks()) > 0 {
		opened, err := rawdisc.Open(im.Path, 0)
		if err == nil {
			defer opened.Close()
			rd = opened
		}
	}
	if rd == nil {
		return 0, 0, nil
	}
	hasAudio := false
	for _, tr := range rd.Tracks {
		if tr.Audio {
			hasAudio = true
			break
		}
	}
	if !hasAudio {
		return 0, 0, nil
	}
	return extractAudioTracks(rd, dst)
}
