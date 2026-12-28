// Package bootdb keeps the embedded hardware catalog, seen network-boot clients,
// and an optional live lookup for unknown machines.
package bootdb

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

//go:embed hardware-db.yaml
var embeddedCatalog []byte

// Entry is one hardware catalog rule.
type Entry struct {
	ID           string   `yaml:"id" json:"id"`
	Name         string   `yaml:"name" json:"name"`
	Manufacturer string   `yaml:"manufacturer" json:"manufacturer,omitempty"`
	Products     []string `yaml:"products" json:"products,omitempty"`
	Arch         string   `yaml:"arch" json:"arch,omitempty"`
	Platform     string   `yaml:"platform" json:"platform,omitempty"`
	Era          string   `yaml:"era" json:"era,omitempty"`
	OSFamilies   []string `yaml:"os_families" json:"os_families,omitempty"`
	MacEra       string   `yaml:"mac_era" json:"mac_era,omitempty"`
}

type catalogFile struct {
	Entries []Entry `yaml:"entries"`
}

// LookupResult is a cached live identification.
type LookupResult struct {
	Name       string   `json:"name"`
	Era        string   `json:"era,omitempty"`
	OSFamilies []string `json:"os_families,omitempty"`
}

// Client is one seen or pinned network-boot client.
type Client struct {
	MAC              string        `json:"mac"`
	Manufacturer     string        `json:"manufacturer,omitempty"`
	Product          string        `json:"product,omitempty"`
	Arch             string        `json:"arch,omitempty"`
	Platform         string        `json:"platform,omitempty"`
	LastSeen         time.Time     `json:"last_seen,omitzero"`
	MatchedRule      string        `json:"matched_rule,omitempty"`
	Lookup           *LookupResult `json:"lookup,omitempty"`
	Label            string        `json:"label,omitempty"`
	OSFamily         string        `json:"os_family,omitempty"`
	RecommendedImage string        `json:"recommended_image,omitempty"`
	Pinned           bool          `json:"pinned,omitempty"`
}

// Pin is a user override from landisc.yaml or the API.
type Pin struct {
	MAC              string `yaml:"mac" json:"mac"`
	Label            string `yaml:"label" json:"label,omitempty"`
	OSFamily         string `yaml:"os_family" json:"os_family,omitempty"`
	RecommendedImage string `yaml:"recommended_image" json:"recommended_image,omitempty"`
}

// LookupConfig controls optional live identification.
type LookupConfig struct {
	Enabled    bool
	SearxngURL string
	LLMURL     string
	LLMAPIKey  string
	LLMModel   string
	Timeout    time.Duration
}

// Store owns the catalog and clients.json.
type Store struct {
	mu       sync.Mutex
	path     string
	catalog  []Entry
	clients  map[string]*Client
	lookup   LookupConfig
	inflight map[string]bool
	http     *http.Client
}

// LoadCatalog reads the embedded catalog and merges an optional override file.
func LoadCatalog(overridePath string) ([]Entry, error) {
	var base catalogFile
	if err := yaml.Unmarshal(embeddedCatalog, &base); err != nil {
		return nil, fmt.Errorf("embedded hardware catalog: %w", err)
	}
	entries := append([]Entry(nil), base.Entries...)
	if overridePath == "" {
		return entries, nil
	}
	b, err := os.ReadFile(overridePath)
	if err != nil {
		return nil, err
	}
	var over catalogFile
	if err := yaml.Unmarshal(b, &over); err != nil {
		return nil, fmt.Errorf("hardware db %s: %w", overridePath, err)
	}
	index := map[string]int{}
	for i, e := range entries {
		index[e.ID] = i
	}
	for _, e := range over.Entries {
		if i, ok := index[e.ID]; ok && e.ID != "" {
			entries[i] = e
			continue
		}
		index[e.ID] = len(entries)
		entries = append(entries, e)
	}
	return entries, nil
}

// Open loads clients.json from dataDir.
func Open(dataDir, overridePath string, pins []Pin, lookup LookupConfig) (*Store, error) {
	catalog, err := LoadCatalog(overridePath)
	if err != nil {
		return nil, err
	}
	if lookup.Timeout <= 0 {
		lookup.Timeout = 8 * time.Second
	}
	s := &Store{
		path:     filepath.Join(dataDir, "clients.json"),
		catalog:  catalog,
		clients:  map[string]*Client{},
		lookup:   lookup,
		inflight: map[string]bool{},
		http:     &http.Client{Timeout: lookup.Timeout},
	}
	if b, err := os.ReadFile(s.path); err == nil {
		var file struct {
			Clients map[string]*Client `json:"clients"`
		}
		if json.Unmarshal(b, &file) == nil && file.Clients != nil {
			s.clients = file.Clients
		}
	}
	for _, p := range pins {
		mac, err := NormalizeMAC(p.MAC)
		if err != nil {
			continue
		}
		c := s.clients[mac]
		if c == nil {
			c = &Client{MAC: mac}
			s.clients[mac] = c
		}
		if p.Label != "" {
			c.Label = p.Label
		}
		if p.OSFamily != "" {
			c.OSFamily = p.OSFamily
		}
		if p.RecommendedImage != "" {
			c.RecommendedImage = p.RecommendedImage
		}
		c.Pinned = true
	}
	return s, nil
}

var macHex = regexp.MustCompile(`^[0-9a-f]{12}$`)

// NormalizeMAC returns aa:bb:cc:dd:ee:ff.
func NormalizeMAC(mac string) (string, error) {
	mac = strings.ToLower(strings.TrimSpace(mac))
	mac = strings.ReplaceAll(mac, "-", "")
	mac = strings.ReplaceAll(mac, ":", "")
	mac = strings.ReplaceAll(mac, ".", "")
	if !macHex.MatchString(mac) {
		return "", fmt.Errorf("invalid MAC address")
	}
	parts := make([]string, 0, 6)
	for i := 0; i < 12; i += 2 {
		parts = append(parts, mac[i:i+2])
	}
	return strings.Join(parts, ":"), nil
}

// Catalog returns a copy of catalog entries.
func (s *Store) Catalog() []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Entry(nil), s.catalog...)
}

// Clients returns seen and pinned clients.
func (s *Store) Clients() []Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Client, 0, len(s.clients))
	for _, c := range s.clients {
		out = append(out, *c)
	}
	return out
}

// Match finds the best catalog entry for manufacturer and product.
func (s *Store) Match(manufacturer, product string) *Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return matchLocked(s.catalog, manufacturer, product)
}

func matchLocked(catalog []Entry, manufacturer, product string) *Entry {
	hay := strings.ToLower(strings.TrimSpace(manufacturer + " " + product))
	if hay == "" {
		return nil
	}
	best := -1
	bestLen := 0
	for i, e := range catalog {
		for _, p := range e.Products {
			tok := strings.ToLower(strings.TrimSpace(p))
			if tok == "" || !strings.Contains(hay, tok) {
				continue
			}
			if len(tok) > bestLen {
				best = i
				bestLen = len(tok)
			}
		}
	}
	if best < 0 {
		return nil
	}
	e := catalog[best]
	return &e
}

// Observe records a boot and returns the client snapshot.
func (s *Store) Observe(mac, manufacturer, product, arch, platform string) Client {
	norm, err := NormalizeMAC(mac)
	if err != nil {
		norm = ""
	}
	s.mu.Lock()
	var c *Client
	if norm != "" {
		c = s.clients[norm]
		if c == nil {
			c = &Client{MAC: norm}
			s.clients[norm] = c
		}
	} else {
		c = &Client{}
	}
	if manufacturer != "" {
		c.Manufacturer = manufacturer
	}
	if product != "" {
		c.Product = product
	}
	if arch != "" {
		c.Arch = arch
	}
	if platform != "" {
		c.Platform = platform
	}
	if norm != "" {
		c.LastSeen = time.Now().UTC()
	}
	if m := matchLocked(s.catalog, c.Manufacturer, c.Product); m != nil {
		c.MatchedRule = m.ID
	}
	needLookup := norm != "" && !c.Pinned && c.MatchedRule == "" && c.Lookup == nil && s.lookup.Enabled && s.lookup.LLMURL != "" && !s.inflight[norm]
	if needLookup {
		s.inflight[norm] = true
	}
	snap := *c
	if norm != "" {
		_ = s.saveLocked()
	}
	s.mu.Unlock()
	if needLookup {
		go s.runLookup(norm, snap.Manufacturer, snap.Product)
	}
	return snap
}

// Pin updates user fields for a MAC.
func (s *Store) Pin(mac string, label, osFamily, image *string) (Client, error) {
	norm, err := NormalizeMAC(mac)
	if err != nil {
		return Client{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.clients[norm]
	if c == nil {
		c = &Client{MAC: norm}
		s.clients[norm] = c
	}
	if label != nil {
		c.Label = *label
	}
	if osFamily != nil {
		c.OSFamily = *osFamily
	}
	if image != nil {
		c.RecommendedImage = *image
	}
	c.Pinned = c.Label != "" || c.OSFamily != "" || c.RecommendedImage != ""
	if err := s.saveLocked(); err != nil {
		return Client{}, err
	}
	return *c, nil
}

func (s *Store) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(map[string]any{"clients": s.clients}, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *Store) runLookup(mac, manufacturer, product string) {
	defer func() {
		s.mu.Lock()
		delete(s.inflight, mac)
		s.mu.Unlock()
	}()
	query := strings.TrimSpace(manufacturer + " " + product)
	if query == "" {
		return
	}
	snippets := ""
	if s.lookup.SearxngURL != "" {
		snippets = s.search(query)
	}
	res, err := s.askLLM(query, snippets)
	if err != nil || res == nil || res.Name == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.clients[mac]; c != nil && c.Lookup == nil {
		c.Lookup = res
		_ = s.saveLocked()
	}
}

func (s *Store) search(query string) string {
	u, err := url.Parse(s.lookup.SearxngURL)
	if err != nil {
		return ""
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/search"
	q := u.Query()
	q.Set("q", query+" vintage computer operating system")
	q.Set("format", "json")
	u.RawQuery = q.Encode()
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
	endpoint := base + "/chat/completions"
	model := s.lookup.LLMModel
	if model == "" {
		model = "gemini-flash"
	}
	prompt := "Identify this computer and reply with JSON only: {\"name\":\"\",\"era\":\"\",\"os_families\":[]}. Machine: " + query
	if snippets != "" {
		prompt += "\nSearch notes:\n" + snippets
	}
	body, _ := json.Marshal(map[string]any{
		"model": model,
		"messages": []map[string]string{
			{"role": "user", "content": prompt},
		},
	})
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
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

// FallbackFamilies returns OS family hints from platform and arch.
func FallbackFamilies(platform, arch, manufacturer string) []string {
	platform = strings.ToLower(platform)
	arch = strings.ToLower(arch)
	man := strings.ToLower(manufacturer)
	if strings.Contains(man, "apple") || platform == "mac" {
		if arch == "m68k" || arch == "68k" {
			return []string{"macos7", "macos8"}
		}
		if arch == "ppc" || arch == "powerpc" {
			return []string{"macos9", "macosx"}
		}
		return []string{"macosx"}
	}
	switch {
	case platform == "efi" && (arch == "x86_64" || arch == "amd64"):
		return []string{"win7", "linux"}
	case platform == "efi" && arch == "arm64":
		return []string{"linux"}
	case arch == "x86_64" || arch == "amd64":
		return []string{"winxp", "win7", "linux"}
	default:
		return []string{"dos", "win9x", "win98"}
	}
}

// FamilyMatches reports whether an image path, label, or platform fits a family.
func FamilyMatches(family, path, label, platform string) bool {
	hay := strings.ToLower(path + " " + label + " " + platform)
	family = strings.ToLower(family)
	switch family {
	case "dos":
		return strings.Contains(hay, "dos")
	case "win9x", "win98":
		return strings.Contains(hay, "win9") || strings.Contains(hay, "win98") || strings.Contains(hay, "windows 98") || strings.Contains(hay, "windows 95")
	case "win2k":
		return strings.Contains(hay, "win2k") || strings.Contains(hay, "windows 2000") || strings.Contains(hay, "w2k")
	case "winxp":
		return strings.Contains(hay, "winxp") || strings.Contains(hay, "windows xp") || strings.Contains(hay, "/xp")
	case "win7":
		return strings.Contains(hay, "win7") || strings.Contains(hay, "windows 7")
	case "macos7", "macos8", "macos9":
		return strings.Contains(hay, "macos9") || strings.Contains(hay, "mac os 9") || strings.Contains(hay, "os9") || strings.Contains(hay, "macos8") || platform == "mac" || strings.HasPrefix(strings.ToLower(path), "mac/")
	case "macosx":
		return strings.Contains(hay, "macosx") || strings.Contains(hay, "mac os x") || strings.Contains(hay, "os x")
	case "linux":
		return strings.Contains(hay, "linux")
	default:
		return strings.Contains(hay, family)
	}
}
