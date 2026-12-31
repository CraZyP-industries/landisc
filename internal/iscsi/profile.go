package iscsi

import (
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/CraZyP-industries/landisc/internal/discimage"
)

// SCSI MMC-5/MMC-6 optical read-only profile numbers.
const (
	ProfileNone  uint16 = 0x0000
	ProfileCD    uint16 = 0x0008 // CD-ROM
	ProfileDVD   uint16 = 0x0010 // DVD-ROM
	ProfileBD    uint16 = 0x0040 // BD-ROM
	ProfileHDDVD uint16 = 0x0050 // HD DVD-ROM
)

// Optical capacity thresholds in 2048-byte logical blocks.
const (
	// A 99-minute CD holds about 445,500 sectors; anything bigger is DVD or higher.
	cdMaxBlocks = 450_000
	// Standard single-layer DVD-5 holds 2,295,104 sectors (~4.70 GB).
	dvdSLMaxBlocks = 2_295_104
	// Standard dual-layer DVD-9 holds 4,173,824 sectors (~8.54 GB).
	dvdDLMaxBlocks = 4_173_824
	// Single-layer HD DVD-ROM holds ~15 GB (~7,324,219 sectors).
	hddvdSLMaxBlocks = 7_324_219
	// Single-layer BD-25 holds 12,219,392 sectors (~25.0 GB).
	bdSLMaxBlocks = 12_219_392
	// Dual-layer BD-50 holds 24,438,784 sectors (~50.0 GB).
	bdDLMaxBlocks = 24_438_784
	// Triple-layer BD-XL 100 GB holds ~48,878,592 sectors.
	bdTLMaxBlocks = 48_878_592
)

// ParseProfile converts a config profile name to an MMC profile code.
// Returns (ProfileNone, true) for "" or "auto", and (0, false) if unrecognized.
func ParseProfile(s string) (uint16, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "auto":
		return ProfileNone, true
	case "cd", "cdrom", "cd-rom":
		return ProfileCD, true
	case "dvd", "dvdrom", "dvd-rom":
		return ProfileDVD, true
	case "bd", "bdrom", "bd-rom", "bluray", "blu-ray":
		return ProfileBD, true
	case "hddvd", "hd-dvd", "hddvd-rom", "hd-dvd-rom":
		return ProfileHDDVD, true
	default:
		return ProfileNone, false
	}
}

type profileCacheEntry struct {
	gen     uint64
	isoPath string
	profile uint16
}

type profileState struct {
	mu    sync.Mutex
	cache map[string]profileCacheEntry
}

func sidecarProfile(sourcePath string) uint16 {
	if sourcePath == "" {
		return ProfileNone
	}
	b, err := os.ReadFile(sourcePath + ".landisc")
	if err != nil {
		return ProfileNone
	}
	var sc struct {
		Profile string `yaml:"profile"`
	}
	if yaml.Unmarshal(b, &sc) != nil || sc.Profile == "" {
		return ProfileNone
	}
	if p, ok := ParseProfile(sc.Profile); ok {
		return p
	}
	return ProfileNone
}

func (s *Server) overrideProfile(sl Slot) uint16 {
	// 1. Per-image config overrides (exact library path or basename).
	if len(s.ProfileOverrides) > 0 && sl.Image != "" {
		imgSlash := filepath.ToSlash(sl.Image)
		imgBase := filepath.Base(imgSlash)
		for k, v := range s.ProfileOverrides {
			ks := filepath.ToSlash(k)
			if strings.EqualFold(ks, imgSlash) || strings.EqualFold(filepath.Base(ks), imgBase) {
				if p, ok := ParseProfile(v); ok && p != ProfileNone {
					return p
				}
			}
		}
	}
	// 2. Per-image "<image>.landisc" sidecar.
	if p := sidecarProfile(sl.SourcePath); p != ProfileNone {
		return p
	}
	// 3. Global server profile override.
	if s.Profile != "" {
		if p, ok := ParseProfile(s.Profile); ok && p != ProfileNone {
			return p
		}
	}
	return ProfileNone
}

func detectProfileForSlot(sl Slot, blocks uint64) uint16 {
	// Filesystem markers distinguish HD DVD, BD, and DVD even on smaller images.
	switch discimage.MediaHintFromISO(sl.ISOPath) {
	case "hddvd":
		return ProfileHDDVD
	case "bd":
		return ProfileBD
	case "dvd":
		return ProfileDVD
	}
	switch {
	case blocks <= cdMaxBlocks:
		return ProfileCD
	case blocks <= dvdDLMaxBlocks:
		return ProfileDVD
	default:
		return ProfileBD
	}
}

// activeProfile returns the MMC profile for the currently loaded medium,
// or ProfileNone when the drive is empty.
func (cn *conn) activeProfile() uint16 {
	if !cn.mediumReady() {
		return ProfileNone
	}
	sl, ok := cn.current()
	if !ok {
		return ProfileNone
	}
	if p := cn.s.overrideProfile(sl); p != ProfileNone {
		return p
	}

	cn.s.profiles.mu.Lock()
	if cn.s.profiles.cache != nil {
		if e, ok := cn.s.profiles.cache[sl.Name]; ok && e.gen == sl.Generation && e.isoPath == sl.ISOPath {
			cn.s.profiles.mu.Unlock()
			return e.profile
		}
	}
	cn.s.profiles.mu.Unlock()

	p := detectProfileForSlot(sl, cn.mediumBlocks64())

	cn.s.profiles.mu.Lock()
	if cn.s.profiles.cache == nil {
		cn.s.profiles.cache = map[string]profileCacheEntry{}
	}
	cn.s.profiles.cache[sl.Name] = profileCacheEntry{gen: sl.Generation, isoPath: sl.ISOPath, profile: p}
	cn.s.profiles.mu.Unlock()
	return p
}
