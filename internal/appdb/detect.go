package appdb

import (
	"path"
	"regexp"
	"strings"
)

// DetectItem is one installed program a client wants checked for a disc requirement.
type DetectItem struct {
	Name           string   `json:"name,omitempty"`
	Exe            string   `json:"exe,omitempty"`
	Folder         string   `json:"folder,omitempty"`
	Files          []string `json:"files,omitempty"`
	ConfigSnippets []string `json:"config_snippets,omitempty"`
}

// DetectRequest is the body of POST /api/v1/apps/detect.
type DetectRequest struct {
	OS     string       `json:"os,omitempty"`
	Client string       `json:"client,omitempty"`
	Items  []DetectItem `json:"items"`
}

// SuggestedRule is a ready-to-save per-client rule for PUT /api/v1/apps/clients/<id>/rules.
type SuggestedRule struct {
	Exe    string `json:"exe"`
	Folder string `json:"folder,omitempty"`
	OS     string `json:"os,omitempty"`
	Image  string `json:"image"`
	Slot   string `json:"slot"`
}

// DetectResult is the disc-requirement verdict for one item.
type DetectResult struct {
	Name           string         `json:"name,omitempty"`
	Exe            string         `json:"exe,omitempty"`
	Folder         string         `json:"folder,omitempty"`
	RequiresDisc   string         `json:"requires_disc"` // yes | likely | unknown
	Confidence     string         `json:"confidence"`    // catalog | heuristic | library_match | none
	Reasons        []string       `json:"reasons"`
	AppID          string         `json:"app_id,omitempty"`
	Title          string         `json:"title,omitempty"`
	SuggestedImage string         `json:"suggested_image,omitempty"`
	SuggestedRule  *SuggestedRule `json:"suggested_rule,omitempty"`
}

// DetectSummary counts verdicts.
type DetectSummary struct {
	Total   int `json:"total"`
	Yes     int `json:"yes"`
	Likely  int `json:"likely"`
	Unknown int `json:"unknown"`
}

// DetectResponse is returned by POST /api/v1/apps/detect.
type DetectResponse struct {
	Results []DetectResult `json:"results"`
	Summary DetectSummary  `json:"summary"`
}

// protectionFiles maps copy-protection or disc-check file names to a description.
var protectionFiles = map[string]string{
	"secdrv.sys":   "SafeDisc driver SECDRV.SYS",
	"clcd16.dll":   "SafeDisc file CLCD16.DLL",
	"clcd32.dll":   "SafeDisc file CLCD32.DLL",
	"00000001.tmp": "SafeDisc file 00000001.TMP",
	"drvmgt.dll":   "SafeDisc file DRVMGT.DLL",
	"cms16.dll":    "SecuROM file CMS16.DLL",
	"cms32_95.dll": "SecuROM file CMS32_95.DLL",
	"cms32_nt.dll": "SecuROM file CMS32_NT.DLL",
	"laserlock.in": "LaserLock file LASERLOK.IN",
	"cdcheck.dll":  "CD check library CDCHECK.DLL",
	"cdrom.cfg":    "CD path file CDROM.CFG",
	"cd.ini":       "CD path file CD.INI",
	"disc1.id":     "disc marker DISC1.ID",
}

var configMarkers = []struct {
	needle string
	reason string
}{
	{"CDROM=", "config sets CDROM="},
	{"CDPATH=", "config sets CDPATH="},
	{"CDDRIVE=", "config sets CDDRIVE="},
	{"CD_DRIVE=", "config sets CD_DRIVE="},
	{"DISC_PATH=", "config sets DISC_PATH="},
	{"SOURCE_PATH=", "config sets SOURCE_PATH="},
	{"CD_ROOT=", "config sets CD_ROOT="},
	{"MSCDEX", "config mentions MSCDEX"},
	{"SHSUCDX", "config mentions SHSUCDX"},
	{"INSERT CD", "config asks to insert the CD"},
	{"PLEASE INSERT", "config asks to insert a disc"},
}

var cdDrivePath = regexp.MustCompile(`(?i)\b([d-z]):[\\/]`)

var cdWords = regexp.MustCompile(`(?i)\b(cd|cdrom|cd-rom|disc|disk|video|videos|movie|movies|audio|data)\b`)

func protectionReason(files []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, f := range files {
		key := strings.ToLower(baseName(f))
		if desc, ok := protectionFiles[key]; ok && !seen[key] {
			seen[key] = true
			out = append(out, "found "+desc)
		}
	}
	return out
}

func snippetReasons(snippets []string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(r string) {
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	for _, s := range snippets {
		up := strings.ToUpper(s)
		for _, m := range configMarkers {
			if strings.Contains(up, m.needle) {
				add(m.reason)
			}
		}
		if dm := cdDrivePath.FindStringSubmatch(s); dm != nil && cdWords.MatchString(s) {
			add("config points at drive " + strings.ToUpper(dm[1]) + ": with a CD, disc or media path")
		}
	}
	return out
}

// libraryTitleMatch looks for a library image whose label or file name matches a title.
func libraryTitleMatch(title string, lib []LibraryImage) (ImageMatch, bool) {
	title = strings.TrimSpace(title)
	if len(squash(title)) < 3 {
		return ImageMatch{}, false
	}
	ranked := rankImages(Entry{Title: title}, lib)
	for _, m := range ranked {
		if m.Score >= 50 {
			return m, true
		}
	}
	return ImageMatch{}, false
}

func itemTitle(it DetectItem) string {
	if strings.TrimSpace(it.Name) != "" {
		return it.Name
	}
	if parts := folderParts(it.Folder); len(parts) > 0 {
		return baseName(it.Folder)
	}
	exe := baseName(it.Exe)
	return strings.TrimSuffix(exe, path.Ext(exe))
}

// Detect checks installed programs for a disc requirement in three layers:
// catalog or client rule, heuristics on files and config snippets, and a
// cross-match against the live library.
func (s *Store) Detect(req DetectRequest, lib []LibraryImage) DetectResponse {
	resp := DetectResponse{Results: []DetectResult{}}
	for _, it := range req.Items {
		res := DetectResult{Name: it.Name, Exe: it.Exe, Folder: it.Folder, RequiresDisc: "unknown", Confidence: "none", Reasons: []string{}}
		exe := strings.TrimSpace(it.Exe)
		if exe == "" {
			exe = strings.TrimSpace(it.Name)
		}
		folder := it.Folder
		slot := "disc1"

		// Layer A: catalog or client rule.
		var m Match
		if exe != "" {
			m = s.Match(Query{Exe: exe, Folder: folder, OS: req.OS, Client: req.Client}, lib)
		}
		if m.Matched && (m.Source == "catalog" || m.Source == "client_rule") {
			res.RequiresDisc = "yes"
			res.Confidence = "catalog"
			if m.Source == "client_rule" {
				res.Reasons = append(res.Reasons, "saved client rule maps this program to a disc")
				if m.Rule != nil {
					res.SuggestedImage = m.Rule.Image
					if m.Rule.Slot != "" {
						slot = m.Rule.Slot
					}
				}
			}
			if m.Entry != nil {
				res.AppID = m.Entry.ID
				res.Title = m.Entry.Title
				if m.Source == "catalog" {
					res.Reasons = append(res.Reasons, "listed in the disc catalog as "+m.Entry.Title)
				}
			}
			if res.SuggestedImage == "" {
				res.SuggestedImage = m.Image
			}
			if m.RecommendedSlot != "" && m.Source == "catalog" {
				slot = m.RecommendedSlot
			}
		}

		// Layer B: heuristics for programs not confirmed by layer A.
		prot := protectionReason(it.Files)
		cfg := snippetReasons(it.ConfigSnippets)
		if res.RequiresDisc != "yes" && (len(prot) > 0 || len(cfg) > 0) {
			res.RequiresDisc = "likely"
			res.Confidence = "heuristic"
		}
		res.Reasons = append(res.Reasons, prot...)
		res.Reasons = append(res.Reasons, cfg...)

		// Layer C: cross-match against the live library.
		if res.SuggestedImage == "" {
			if hit, ok := libraryTitleMatch(itemTitle(it), lib); ok {
				res.SuggestedImage = hit.Path
				why := "library image " + hit.Path + " matches by title or file name"
				if hit.Reason == "volume_label" {
					why = "library image " + hit.Path + " has a matching volume label"
				}
				res.Reasons = append(res.Reasons, why)
				if res.RequiresDisc == "unknown" {
					res.RequiresDisc = "likely"
					res.Confidence = "library_match"
				}
			}
		} else if res.RequiresDisc == "yes" && len(m.Images) > 0 {
			res.Reasons = append(res.Reasons, "library image "+res.SuggestedImage+" matches this title")
		}

		if res.RequiresDisc == "yes" || res.RequiresDisc == "likely" {
			ruleExe := strings.TrimSpace(it.Exe)
			if ruleExe == "" {
				ruleExe = strings.TrimSpace(it.Name)
			}
			res.SuggestedRule = &SuggestedRule{
				Exe:    ruleExe,
				Folder: strings.TrimSpace(folder),
				OS:     canonOS(req.OS),
				Image:  res.SuggestedImage,
				Slot:   slot,
			}
		}

		switch res.RequiresDisc {
		case "yes":
			resp.Summary.Yes++
		case "likely":
			resp.Summary.Likely++
		default:
			resp.Summary.Unknown++
		}
		resp.Results = append(resp.Results, res)
	}
	resp.Summary.Total = len(resp.Results)
	return resp
}
