// Package appdb keeps the embedded app and game disc catalog, per-client
// app-to-image rules, and an optional live lookup for unknown programs.
//
// Matching follows three layers:
//  1. The embedded built-in catalog, merged by id with an optional user catalog.
//  2. Per-client app-to-image rules saved in <data_dir>/app-rules.json.
//  3. An optional live lookup (off by default) that reuses the boot lookup settings.
//
// User and client rules always win over built-in and live results.
package appdb

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

//go:embed disc-apps.json
var embeddedCatalog []byte

// ErrBadClient is returned for an empty or unsafe client id.
var ErrBadClient = errors.New("invalid client id")

// Entry is one app or game that wants its disc present.
type Entry struct {
	ID                 string   `yaml:"id" json:"id"`
	Title              string   `yaml:"title" json:"title"`
	OSFamilies         []string `yaml:"os_families" json:"os_families,omitempty"`
	Category           string   `yaml:"category" json:"category,omitempty"`
	Executables        []string `yaml:"executables" json:"executables,omitempty"`
	Folders            []string `yaml:"folders" json:"folders,omitempty"`
	VolumeLabels       []string `yaml:"volume_labels" json:"volume_labels,omitempty"`
	DiscCount          int      `yaml:"disc_count" json:"disc_count,omitempty"`
	DiscCheckType      string   `yaml:"disc_check_type" json:"disc_check_type,omitempty"`
	RequiresDriveCDROM bool     `yaml:"requires_drive_cdrom" json:"requires_drive_cdrom"`
	RequiresCDAudio    bool     `yaml:"requires_cd_audio" json:"requires_cd_audio"`
	Notes              string   `yaml:"notes" json:"notes,omitempty"`
	Sources            []string `yaml:"sources" json:"sources,omitempty"`
}

type catalogFile struct {
	Entries []Entry `yaml:"entries" json:"entries"`
}

// Rule is a per-client app-to-image mapping.
type Rule struct {
	Exe    string `json:"exe"`
	Folder string `json:"folder,omitempty"`
	OS     string `json:"os,omitempty"`
	AppID  string `json:"app_id,omitempty"`
	Image  string `json:"image"`
	Slot   string `json:"slot,omitempty"`
}

// LibraryImage is the subset of a library image used for matching.
type LibraryImage struct {
	Index int    `json:"index"`
	Path  string `json:"path"`
	Label string `json:"label,omitempty"`
}

// ImageMatch is one ranked library image for an app.
type ImageMatch struct {
	LibraryImage
	Score  int    `json:"score"`
	Reason string `json:"reason"` // volume_label | title | rule
}

// Query describes the program a client is about to run.
type Query struct {
	Exe    string
	Folder string
	OS     string
	Client string
}

// Match is the result of resolving a Query.
type Match struct {
	Matched         bool         `json:"matched"`
	Source          string       `json:"source"` // client_rule | catalog | lookup | none
	Entry           *Entry       `json:"entry,omitempty"`
	Rule            *Rule        `json:"rule,omitempty"`
	Candidates      []Entry      `json:"candidates,omitempty"`
	Ambiguous       bool         `json:"ambiguous,omitempty"`
	Images          []ImageMatch `json:"images"`
	Image           string       `json:"image,omitempty"`
	RecommendedSlot string       `json:"recommended_slot"`
}

// LookupConfig controls optional live identification of unknown programs.
type LookupConfig struct {
	Enabled    bool
	SearxngURL string
	LLMURL     string
	LLMAPIKey  string
	LLMModel   string
	Timeout    time.Duration
}

// LookupResult is a cached live identification of a program.
type LookupResult struct {
	Title        string   `json:"title"`
	VolumeLabels []string `json:"volume_labels,omitempty"`
	OSFamilies   []string `json:"os_families,omitempty"`
}

// Store owns the catalog, app-rules.json and the lookup cache.
type Store struct {
	mu      sync.Mutex
	dir     string
	catalog []Entry
	rules   map[string][]Rule
	cache   map[string]*LookupResult
	lookup  LookupConfig
	http    *http.Client
}

func parseCatalog(b []byte, name string) ([]Entry, error) {
	var f catalogFile
	if strings.HasSuffix(strings.ToLower(name), ".json") || bytes.HasPrefix(bytes.TrimSpace(b), []byte("{")) || bytes.HasPrefix(bytes.TrimSpace(b), []byte("[")) {
		trim := bytes.TrimSpace(b)
		if bytes.HasPrefix(trim, []byte("[")) {
			if err := json.Unmarshal(trim, &f.Entries); err != nil {
				return nil, fmt.Errorf("app catalog %s: %w", name, err)
			}
			return f.Entries, nil
		}
		if err := json.Unmarshal(trim, &f); err != nil {
			return nil, fmt.Errorf("app catalog %s: %w", name, err)
		}
		return f.Entries, nil
	}
	if err := yaml.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("app catalog %s: %w", name, err)
	}
	return f.Entries, nil
}

// LoadCatalog reads the embedded catalog and merges an optional override file by id.
func LoadCatalog(overridePath string) ([]Entry, error) {
	base, err := parseCatalog(embeddedCatalog, "disc-apps.json")
	if err != nil {
		return nil, fmt.Errorf("embedded app catalog: %w", err)
	}
	entries := append([]Entry(nil), base...)
	if overridePath == "" {
		return entries, nil
	}
	b, err := os.ReadFile(overridePath)
	if err != nil {
		return nil, err
	}
	overEntries, err := parseCatalog(b, overridePath)
	if err != nil {
		return nil, err
	}
	index := map[string]int{}
	for i, e := range entries {
		index[e.ID] = i
	}
	for _, e := range overEntries {
		if e.ID == "" {
			continue
		}
		if i, ok := index[e.ID]; ok {
			entries[i] = e
			continue
		}
		index[e.ID] = len(entries)
		entries = append(entries, e)
	}
	return entries, nil
}

// Open loads app-rules.json and the lookup cache from dataDir.
func Open(dataDir, overridePath string, lookup LookupConfig) (*Store, error) {
	catalog, err := LoadCatalog(overridePath)
	if err != nil {
		return nil, err
	}
	if lookup.Timeout <= 0 {
		lookup.Timeout = 8 * time.Second
	}
	s := &Store{
		dir:     dataDir,
		catalog: catalog,
		rules:   map[string][]Rule{},
		cache:   map[string]*LookupResult{},
		lookup:  lookup,
		http:    &http.Client{Timeout: lookup.Timeout},
	}
	if b, err := os.ReadFile(s.rulesPath()); err == nil {
		var file struct {
			Clients map[string][]Rule `json:"clients"`
		}
		if json.Unmarshal(b, &file) == nil && file.Clients != nil {
			s.rules = file.Clients
		}
	}
	if b, err := os.ReadFile(s.cachePath()); err == nil {
		var file struct {
			Lookups map[string]*LookupResult `json:"lookups"`
		}
		if json.Unmarshal(b, &file) == nil && file.Lookups != nil {
			s.cache = file.Lookups
		}
	}
	return s, nil
}

func (s *Store) rulesPath() string { return filepath.Join(s.dir, "app-rules.json") }
func (s *Store) cachePath() string { return filepath.Join(s.dir, "app-lookup-cache.json") }

var clientIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9:._-]{0,127}$`)
var macHex = regexp.MustCompile(`^[0-9a-f]{12}$`)

// NormalizeClient returns a stable client key. MAC addresses become aa:bb:cc:dd:ee:ff.
func NormalizeClient(id string) (string, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" {
		return "", ErrBadClient
	}
	compact := strings.NewReplacer("-", "", ":", "", ".", "").Replace(id)
	if macHex.MatchString(compact) && len(strings.Trim(id, "0123456789abcdefABCDEF:-.")) == 0 {
		parts := make([]string, 0, 6)
		for i := 0; i < 12; i += 2 {
			parts = append(parts, compact[i:i+2])
		}
		return strings.Join(parts, ":"), nil
	}
	if !clientIDRe.MatchString(id) || strings.Contains(id, "..") {
		return "", ErrBadClient
	}
	return id, nil
}

// Catalog returns a copy of catalog entries, optionally filtered by OS family and text.
func (s *Store) Catalog(osFamily, q string) []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	q = strings.ToLower(strings.TrimSpace(q))
	out := []Entry{}
	for _, e := range s.catalog {
		if osFamily != "" && !osMatches(osFamily, e.OSFamilies) {
			continue
		}
		if q != "" {
			hay := strings.ToLower(e.ID + " " + e.Title + " " + strings.Join(e.Executables, " ") + " " + strings.Join(e.VolumeLabels, " "))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, e)
	}
	return out
}

// Rules returns the saved rules for a client.
func (s *Store) Rules(client string) ([]Rule, error) {
	key, err := NormalizeClient(client)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Rule{}, s.rules[key]...), nil
}

// SetRules replaces the saved rules for a client.
func (s *Store) SetRules(client string, rules []Rule) ([]Rule, error) {
	key, err := NormalizeClient(client)
	if err != nil {
		return nil, err
	}
	clean := make([]Rule, 0, len(rules))
	for _, r := range rules {
		r.Exe = strings.TrimSpace(r.Exe)
		r.Image = strings.TrimSpace(r.Image)
		r.Folder = strings.TrimSpace(r.Folder)
		r.OS = strings.ToLower(strings.TrimSpace(r.OS))
		r.Slot = strings.ToLower(strings.TrimSpace(r.Slot))
		if r.Exe == "" && r.AppID == "" {
			return nil, errors.New("each rule needs an exe or app_id")
		}
		if r.Image == "" {
			return nil, fmt.Errorf("rule for %q needs an image", r.Exe)
		}
		clean = append(clean, r)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(clean) == 0 {
		delete(s.rules, key)
	} else {
		s.rules[key] = clean
	}
	if err := writeJSONFile(s.rulesPath(), map[string]any{"clients": s.rules}); err != nil {
		return nil, err
	}
	return append([]Rule{}, clean...), nil
}

func writeJSONFile(p string, v any) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// ---------- matching helpers ----------

var nonAlnum = regexp.MustCompile(`[^a-z0-9]+`)

// squash lowercases s and drops everything but letters and digits.
func squash(s string) string {
	return nonAlnum.ReplaceAllString(strings.ToLower(s), "")
}

// baseName returns the last path element of a DOS, Windows, Mac or slash path.
func baseName(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	p = strings.ReplaceAll(p, ":", "/")
	p = strings.TrimRight(p, "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		p = p[i+1:]
	}
	return p
}

func exeKey(p string) string { return strings.ToLower(baseName(p)) }

// folderParts splits a folder hint into squashed path components.
func folderParts(folder string) []string {
	folder = strings.ReplaceAll(strings.TrimSpace(folder), "\\", "/")
	folder = strings.ReplaceAll(folder, ":", "/")
	var out []string
	for _, p := range strings.Split(folder, "/") {
		if q := squash(p); q != "" {
			out = append(out, q)
		}
	}
	return out
}

var genericExes = map[string]bool{
	"game.exe": true, "main.exe": true, "play.exe": true, "start.exe": true,
	"run.exe": true, "setup.exe": true, "autorun.exe": true, "launcher.exe": true,
	"loader.exe": true, "win.exe": true, "app.exe": true,
}

var genericLabels = map[string]bool{
	"disk": true, "disc": true, "cd": true, "cdrom": true, "install": true,
	"setup": true, "data": true, "volume": true, "untitled": true, "new": true,
	"landisc": true, "isoimage": true,
}

var trailingNum = regexp.MustCompile(`[0-9]+$`)

// IsGenericLabel reports labels such as DISK1, CD2 or INSTALL that do not name a title.
func IsGenericLabel(label string) bool {
	q := squash(label)
	if q == "" {
		return true
	}
	q = trailingNum.ReplaceAllString(q, "")
	return genericLabels[q] || q == ""
}

func canonOS(os string) string {
	os = strings.ToLower(strings.TrimSpace(os))
	os = strings.ReplaceAll(os, " ", "")
	switch os {
	case "msdos", "ms-dos", "freedos", "pcdos":
		return "dos"
	case "win3.1", "win3.11", "windows3.1", "windows3.11", "wfw", "win16":
		return "win31"
	case "windows95", "win9x":
		return "win95"
	case "windows98", "win98se", "winme":
		return "win98"
	case "windowsxp", "xp", "win2000", "win2k", "windows2000":
		return "winxp"
	case "mac", "macos", "classicmac", "macos7", "macos8", "macos9", "mac68k", "macppc", "system7":
		return "mac-classic"
	}
	return os
}

func osMatches(want string, families []string) bool {
	want = canonOS(want)
	if want == "" {
		return true
	}
	for _, f := range families {
		f = canonOS(f)
		if f == want {
			return true
		}
		// Windows 95 and 98 programs usually run on either.
		if (want == "win95" && f == "win98") || (want == "win98" && f == "win95") {
			return true
		}
	}
	return false
}

func osExact(want string, families []string) bool {
	want = canonOS(want)
	for _, f := range families {
		if canonOS(f) == want {
			return true
		}
	}
	return false
}

// folderScore returns 2 for a folder hint match, 1 when no hint applies, 0 for a mismatch.
func folderScore(folder string, e Entry) int {
	parts := folderParts(folder)
	if len(parts) == 0 {
		return 1
	}
	hints := append([]string(nil), e.Folders...)
	hints = append(hints, e.Title)
	for _, h := range hints {
		hq := squash(stripParens(h))
		if len(hq) < 3 {
			continue
		}
		for _, p := range parts {
			if p == hq || (len(p) >= 4 && strings.Contains(p, hq)) || (len(hq) >= 4 && len(p) >= 4 && strings.Contains(hq, p)) {
				return 2
			}
		}
	}
	return 0
}

var parenRe = regexp.MustCompile(`\([^)]*\)`)

func stripParens(s string) string { return strings.TrimSpace(parenRe.ReplaceAllString(s, " ")) }

type scored struct {
	entry Entry
	score int
}

// Match resolves a program to a client rule, catalog entry or live lookup,
// and ranks library images for it.
func (s *Store) Match(q Query, lib []LibraryImage) Match {
	res := Match{Source: "none", Images: []ImageMatch{}, RecommendedSlot: "disc1"}
	exe := exeKey(q.Exe)

	// Layer 2: per-client rules always win.
	if q.Client != "" && exe != "" {
		if rules, err := s.Rules(q.Client); err == nil {
			if r := bestRule(rules, q, exe); r != nil {
				res.Matched = true
				res.Source = "client_rule"
				rr := *r
				res.Rule = &rr
				if r.Slot != "" {
					res.RecommendedSlot = r.Slot
				}
				res.Image = r.Image
				s.mu.Lock()
				if e := findEntry(s.catalog, r.AppID); e != nil {
					res.Entry = e
				} else {
					res.Entry = entryForExe(s.catalog, exe, q)
				}
				s.mu.Unlock()
				res.Images = ruleImages(r.Image, lib)
				return res
			}
		}
	}
	if exe == "" {
		return res
	}

	// Layer 1: built-in catalog plus user override catalog.
	s.mu.Lock()
	cands := matchCatalog(s.catalog, q, exe)
	s.mu.Unlock()
	if len(cands) > 0 {
		best := cands[0].entry
		res.Matched = true
		res.Source = "catalog"
		res.Entry = &best
		for _, c := range cands {
			res.Candidates = append(res.Candidates, c.entry)
		}
		if len(cands) > 1 && cands[1].score == cands[0].score {
			res.Ambiguous = true
		}
		res.Images = rankImages(best, lib)
		if len(res.Images) > 0 {
			res.Image = res.Images[0].Path
		}
		return res
	}

	// Layer 3: optional live lookup.
	if lr := s.liveLookup(q, exe); lr != nil {
		e := Entry{ID: "lookup:" + exe, Title: lr.Title, OSFamilies: lr.OSFamilies, Executables: []string{exe}, VolumeLabels: lr.VolumeLabels, Sources: []string{"live lookup"}}
		res.Matched = true
		res.Source = "lookup"
		res.Entry = &e
		res.Images = rankImages(e, lib)
		if len(res.Images) > 0 {
			res.Image = res.Images[0].Path
		}
	}
	return res
}

func findEntry(catalog []Entry, id string) *Entry {
	if id == "" {
		return nil
	}
	for _, e := range catalog {
		if e.ID == id {
			ee := e
			return &ee
		}
	}
	return nil
}

func entryForExe(catalog []Entry, exe string, q Query) *Entry {
	c := matchCatalog(catalog, q, exe)
	if len(c) == 0 {
		return nil
	}
	e := c[0].entry
	return &e
}

func bestRule(rules []Rule, q Query, exe string) *Rule {
	best := -1
	bestScore := 0
	for i, r := range rules {
		if r.Exe != "" && exeKey(r.Exe) != exe {
			continue
		}
		if r.Exe == "" {
			continue
		}
		score := 1
		if r.OS != "" {
			if q.OS != "" && !osMatches(q.OS, []string{r.OS}) {
				continue
			}
			score++
		}
		if r.Folder != "" {
			parts := folderParts(q.Folder)
			fq := squash(baseName(r.Folder))
			hit := false
			for _, p := range parts {
				if fq != "" && (p == fq || strings.Contains(p, fq)) {
					hit = true
				}
			}
			if !hit {
				continue
			}
			score += 2
		}
		if score > bestScore {
			best, bestScore = i, score
		}
	}
	if best < 0 {
		return nil
	}
	r := rules[best]
	return &r
}

func matchCatalog(catalog []Entry, q Query, exe string) []scored {
	var out []scored
	exeCount := 0
	for _, e := range catalog {
		for _, x := range e.Executables {
			if exeKey(x) == exe {
				exeCount++
				break
			}
		}
	}
	generic := genericExes[exe] || exeCount > 1
	for _, e := range catalog {
		hit := false
		for _, x := range e.Executables {
			if exeKey(x) == exe {
				hit = true
				break
			}
		}
		if !hit {
			continue
		}
		if q.OS != "" && !osMatches(q.OS, e.OSFamilies) {
			continue
		}
		fs := folderScore(q.Folder, e)
		if fs == 0 && (generic || len(folderParts(q.Folder)) > 0 && len(e.Folders) > 0) {
			// A generic program name needs folder context; a folder hint that
			// names another title rules this entry out.
			if generic && len(folderParts(q.Folder)) > 0 {
				continue
			}
			if len(e.Folders) > 0 && len(folderParts(q.Folder)) > 0 {
				continue
			}
		}
		score := 10
		if fs == 2 {
			score += 5
		}
		if q.OS != "" && osExact(q.OS, e.OSFamilies) {
			score += 2
		}
		out = append(out, scored{entry: e, score: score})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].score > out[j].score })
	return out
}

func ruleImages(image string, lib []LibraryImage) []ImageMatch {
	out := []ImageMatch{}
	for _, im := range lib {
		if im.Path == image || strings.EqualFold(im.Path, image) || strings.EqualFold(path.Base(im.Path), image) {
			out = append(out, ImageMatch{LibraryImage: im, Score: 100, Reason: "rule"})
		}
	}
	if len(out) == 0 {
		out = append(out, ImageMatch{LibraryImage: LibraryImage{Path: image}, Score: 100, Reason: "rule"})
	}
	return out
}

var stopWords = map[string]bool{"the": true, "of": true, "and": true, "a": true, "cd": true, "mac": true, "edition": true, "for": true, "to": true, "in": true}

func titleTokens(title string) []string {
	t := strings.ToLower(stripParens(title))
	var out []string
	for _, w := range nonAlnum.Split(t, -1) {
		if w == "" || stopWords[w] {
			continue
		}
		out = append(out, w)
	}
	return out
}

func labelEqual(a, b string) bool {
	if strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) {
		return true
	}
	sa, sb := squash(a), squash(b)
	return sa != "" && sa == sb
}

var discOne = regexp.MustCompile(`(?i)(disc|disk|cd)[ _-]*0?1([^0-9]|$)`)

// rankImages finds library images for an entry: verified volume labels first,
// then sanitized title and file name matching.
func rankImages(e Entry, lib []LibraryImage) []ImageMatch {
	out := []ImageMatch{}
	tokens := titleTokens(e.Title)
	titleSq := squash(stripParens(e.Title))
	for _, im := range lib {
		score := 0
		reason := ""
		for i, l := range e.VolumeLabels {
			if IsGenericLabel(l) || im.Label == "" {
				continue
			}
			if labelEqual(l, im.Label) {
				score = 100 - i
				reason = "volume_label"
				break
			}
		}
		if score == 0 && len(tokens) > 0 {
			stem := strings.TrimSuffix(path.Base(im.Path), path.Ext(im.Path))
			hayWords := map[string]bool{}
			for _, w := range nonAlnum.Split(strings.ToLower(stem+" "+im.Label+" "+path.Dir(im.Path)), -1) {
				hayWords[w] = true
			}
			haySq := squash(stem + " " + im.Label)
			matched := 0
			for _, t := range tokens {
				if hayWords[t] || (len(t) >= 4 && strings.Contains(haySq, t)) {
					matched++
				}
			}
			switch {
			case titleSq != "" && len(titleSq) >= 3 && strings.Contains(haySq, titleSq):
				score = 60
			case matched == len(tokens):
				score = 50
			case len(tokens) >= 2 && matched >= len(tokens)-1 && matched > 0 && float64(matched)/float64(len(tokens)) >= 0.6:
				score = 35
			}
			if score > 0 {
				reason = "title"
			}
		}
		if score == 0 {
			continue
		}
		if discOne.MatchString(im.Label) || discOne.MatchString(path.Base(im.Path)) {
			score += 3
		}
		out = append(out, ImageMatch{LibraryImage: im, Score: score, Reason: reason})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return strings.ToLower(out[i].Path) < strings.ToLower(out[j].Path)
	})
	return out
}

// ---------- live lookup ----------

func lookupKey(q Query, exe string) string {
	return exe + "|" + strings.Join(folderParts(q.Folder), "/") + "|" + canonOS(q.OS)
}

func (s *Store) liveLookup(q Query, exe string) *LookupResult {
	s.mu.Lock()
	enabled := s.lookup.Enabled && s.lookup.LLMURL != ""
	key := lookupKey(q, exe)
	if cached, ok := s.cache[key]; ok {
		s.mu.Unlock()
		return cached
	}
	s.mu.Unlock()
	if !enabled {
		return nil
	}
	name := strings.TrimSuffix(exe, path.Ext(exe))
	query := name
	if parts := folderParts(q.Folder); len(parts) > 0 {
		query = baseName(q.Folder) + " " + name
	}
	snippets := ""
	if s.lookup.SearxngURL != "" {
		snippets = s.search(query)
	}
	res, err := s.askLLM(query, snippets)
	if err != nil || res == nil || res.Title == "" {
		return nil
	}
	s.mu.Lock()
	s.cache[key] = res
	_ = writeJSONFile(s.cachePath(), map[string]any{"lookups": s.cache})
	s.mu.Unlock()
	return res
}

func (s *Store) search(query string) string {
	u, err := url.Parse(s.lookup.SearxngURL)
	if err != nil {
		return ""
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/search"
	v := u.Query()
	v.Set("q", query+" CD-ROM game disc volume label")
	v.Set("format", "json")
	u.RawQuery = v.Encode()
	resp, err := s.http.Get(u.String())
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var parsed struct {
		Results []struct {
			Title   string `json:"title"`
			Content string `json:"content"`
		} `json:"results"`
	}
	if json.Unmarshal(b, &parsed) != nil {
		return ""
	}
	var sb strings.Builder
	for i, r := range parsed.Results {
		if i >= 5 {
			break
		}
		sb.WriteString(r.Title)
		sb.WriteString(": ")
		sb.WriteString(r.Content)
		sb.WriteString("\n")
	}
	return sb.String()
}

func (s *Store) askLLM(query, snippets string) (*LookupResult, error) {
	base := strings.TrimRight(s.lookup.LLMURL, "/")
	model := s.lookup.LLMModel
	if model == "" {
		model = "gemini-flash"
	}
	prompt := "Identify this retro PC or Mac program and the CD it needs. Reply with JSON only: {\"title\":\"\",\"volume_labels\":[],\"os_families\":[]}. Program: " + query
	if snippets != "" {
		prompt += "\nSearch notes:\n" + snippets
	}
	body, _ := json.Marshal(map[string]any{
		"model":    model,
		"messages": []map[string]string{{"role": "user", "content": prompt}},
	})
	req, err := http.NewRequest(http.MethodPost, base+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if s.lookup.LLMAPIKey != "" {
		req.Header.Set("Authorization", "Bearer "+s.lookup.LLMAPIKey)
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(b, &parsed); err != nil {
		return nil, err
	}
	if len(parsed.Choices) == 0 {
		return nil, fmt.Errorf("empty lookup response")
	}
	content := parsed.Choices[0].Message.Content
	start := strings.Index(content, "{")
	end := strings.LastIndex(content, "}")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("lookup response was not JSON")
	}
	var res LookupResult
	if err := json.Unmarshal([]byte(content[start:end+1]), &res); err != nil {
		return nil, err
	}
	return &res, nil
}
