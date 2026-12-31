// Package library scans the read-only image library and indexes disc images.
package library

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/CraZyP-industries/landisc/internal/cue"
	"github.com/CraZyP-industries/landisc/internal/discimage"
	"github.com/CraZyP-industries/landisc/internal/rawdisc"
)

// Image is one indexed disc image.
type Image struct {
	Index    int       `json:"index"` // 1-based library number
	Path     string    `json:"path"`  // library-relative, slash separated
	Size     int64     `json:"size"`
	ModTime  time.Time `json:"mtime"`
	Format   string    `json:"format"`
	Label    string    `json:"label"`
	Platform string    `json:"platform,omitempty"`
	Mac      bool      `json:"mac,omitempty"` // holds an HFS or HFS+ volume

	// Added fields. Format keeps its original probed value for backwards
	// compatibility; FormatID is the canonical format name from the registry.
	MediaKind    string       `json:"media_kind"`
	FormatID     string       `json:"format_id"`
	Platforms    []string     `json:"platforms"`
	Capabilities Capabilities `json:"capabilities"`
}

// HasPlatform reports whether the image matches a platform filter: either its
// legacy Platform (top-level folder or "mac") or one of its registry Platforms.
func (im Image) HasPlatform(p string) bool {
	p = strings.ToLower(strings.TrimSpace(p))
	if p == "" {
		return true
	}
	if im.Platform == p {
		return true
	}
	for _, x := range im.Platforms {
		if x == p {
			return true
		}
	}
	return false
}

// legacyExt are the extensions indexed before the format registry existed.
// Their Format field keeps the probed file-system description.
var legacyExt = map[string]bool{".iso": true, ".img": true, ".toast": true, ".bin": true, ".cue": true, ".dmg": true}

// Library is a thread-safe index of images under a root directory.
type Library struct {
	root string

	mu     sync.RWMutex
	images []Image
}

func New(root string) *Library { return &Library{root: root} }

func (l *Library) Root() string { return l.root }

// imageExt reports whether ext is a recognized image extension.
func imageExt(ext string) bool { return IsImageExtension(ext) }

// Rescan walks the library tree. A .cue sheet is indexed as one image; the
// .bin/.iso files it references are not listed separately. A .bin without a
// cue sheet is indexed on its own.
func (l *Library) Rescan() error {
	var imgs []Image
	root := l.root
	referenced := map[string]bool{}
	companions := map[string]bool{} // descriptor base paths (dir/stem, lower) with .mds/.ccd/.b6t/.b5t
	// First pass: find files referenced by cue sheets and descriptor companions.
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(p))
		if ext == ".mds" || ext == ".ccd" || ext == ".b6t" || ext == ".b5t" {
			companions[strings.ToLower(strings.TrimSuffix(p, filepath.Ext(p)))] = true
		}
		if ext == ".toc" {
			for _, f := range rawdisc.TOCReferencedFiles(p) {
				referenced[f] = true
			}
			return nil
		}
		if ext != ".cue" && ext != ".toc" {
			return nil
		}
		if sh, err := cue.Parse(p); err == nil {
			for _, f := range sh.ReferencedFiles() {
				if abs, err := filepath.Abs(f); err == nil {
					referenced[abs] = true
				}
			}
		}
		return nil
	})
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return err
			}
			return nil
		}
		if d.IsDir() || d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(p))
		if !imageExt(ext) {
			return nil
		}
		if ext != ".cue" {
			if abs, err := filepath.Abs(p); err == nil && referenced[abs] {
				return nil
			}
		}
		if ext == ".mdf" || ext == ".img" || ext == ".b6i" || ext == ".b5i" {
			if companions[strings.ToLower(strings.TrimSuffix(p, filepath.Ext(p)))] {
				return nil
			}
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		img := Image{Path: rel, Size: info.Size(), ModTime: info.ModTime()}
		if ext == ".cue" {
			// size of the referenced files, which is what gets read
			if sh, err := cue.Parse(p); err == nil {
				var total int64
				for _, f := range sh.ReferencedFiles() {
					if fi, err := os.Stat(f); err == nil {
						total += fi.Size()
					}
				}
				if total > 0 {
					img.Size = total
				}
			}
		}
		header := readHeader(p)
		finfo, _ := Detect(p, info.Size(), header)
		probed := false
		if legacyExt[ext] || finfo.MediaKind == MediaOptical {
			if format, label, mac, err := discimage.Probe(p); err == nil {
				img.Format = format
				img.Label = label
				img.Mac = mac
				probed = true
			} else if legacyExt[ext] {
				img.Format = "unknown"
			}
		}
		if ext == ".img" && probed {
			finfo = variant(".img", "optical-img")
		}
		img.MediaKind = finfo.MediaKind
		img.FormatID = finfo.Name
		img.Platforms = append([]string(nil), finfo.Platforms...)
		img.Capabilities = finfo.Capabilities
		img.Capabilities.FileShare = true
		if img.Format == "" {
			img.Format = finfo.Name
		}
		if probed && img.MediaKind != MediaOptical {
			// A legacy extension holding a real optical file system is optical.
			img.MediaKind = MediaOptical
			img.Capabilities.OpticalSlot = true
			img.Capabilities.RawBlock = false
		}
		if img.Mac && !contains(img.Platforms, "classic-mac") && img.MediaKind == MediaOptical {
			img.Platforms = append(img.Platforms, "classic-mac")
		}
		if i := strings.IndexByte(rel, '/'); i > 0 {
			img.Platform = strings.ToLower(rel[:i])
		} else if img.Mac {
			img.Platform = "mac"
		}
		if img.Platform != "" && !contains(img.Platforms, img.Platform) {
			img.Platforms = append([]string{img.Platform}, img.Platforms...)
		}
		if img.Platforms == nil {
			img.Platforms = []string{}
		}
		imgs = append(imgs, img)
		return nil
	})
	if err != nil {
		return err
	}
	sort.Slice(imgs, func(i, j int) bool { return strings.ToLower(imgs[i].Path) < strings.ToLower(imgs[j].Path) })
	for i := range imgs {
		imgs[i].Index = i + 1
	}
	l.mu.Lock()
	l.images = imgs
	l.mu.Unlock()
	return nil
}

// List returns a copy of the index.
func (l *Library) List() []Image {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return append([]Image(nil), l.images...)
}

// Resolve turns a user-supplied image reference into a library image.
// Accepted forms: library-relative path ("dos/doom2.iso"), "#12" or "12" (library
// number), or a bare file name if it is unique.
func (l *Library) Resolve(ref string) (Image, string, error) {
	ref = strings.TrimSpace(ref)
	ref = strings.Trim(ref, "\"")
	if ref == "" {
		return Image{}, "", fmt.Errorf("no image specified")
	}
	imgs := l.List()
	num := strings.TrimPrefix(ref, "#")
	if n, err := strconv.Atoi(num); err == nil && (strings.HasPrefix(ref, "#") || !strings.Contains(ref, ".")) {
		if n < 1 || n > len(imgs) {
			return Image{}, "", fmt.Errorf("library number %d out of range (1-%d)", n, len(imgs))
		}
		img := imgs[n-1]
		return img, filepath.Join(l.root, filepath.FromSlash(img.Path)), nil
	}
	clean := filepath.ToSlash(filepath.Clean(strings.ReplaceAll(ref, "\\", "/")))
	clean = strings.TrimPrefix(clean, "/")
	if clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") {
		return Image{}, "", fmt.Errorf("invalid image path %q", ref)
	}
	for _, img := range imgs {
		if img.Path == clean || strings.EqualFold(img.Path, clean) {
			return img, filepath.Join(l.root, filepath.FromSlash(img.Path)), nil
		}
	}
	// bare filename match
	if !strings.Contains(clean, "/") {
		var match []Image
		for _, img := range imgs {
			if strings.EqualFold(filepath.Base(img.Path), clean) {
				match = append(match, img)
			}
		}
		if len(match) == 1 {
			return match[0], filepath.Join(l.root, filepath.FromSlash(match[0].Path)), nil
		}
		if len(match) > 1 {
			return Image{}, "", fmt.Errorf("image name %q is ambiguous; use the full path or #number", ref)
		}
	}
	return Image{}, "", fmt.Errorf("image %q not found in library", ref)
}

// SafeJoin ensures p is inside root.
func SafeJoin(root, rel string) (string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	p := filepath.Join(absRoot, filepath.FromSlash(rel))
	r, err := filepath.Rel(absRoot, p)
	if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("path escapes root")
	}
	return p, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// readHeader reads at most the first 512 bytes of a file.
func readHeader(p string) []byte {
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	buf := make([]byte, 512)
	n, _ := f.Read(buf)
	return buf[:n]
}
