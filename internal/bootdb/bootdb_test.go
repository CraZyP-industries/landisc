package bootdb

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCatalogSizeAndMatch(t *testing.T) {
	entries, err := LoadCatalog("")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) < 40 || len(entries) > 60 {
		t.Fatalf("catalog entries = %d, want 40-60", len(entries))
	}
	s, err := Open(t.TempDir(), "", nil, LookupConfig{})
	if err != nil {
		t.Fatal(err)
	}
	got := s.Match("IBM", "ThinkPad T42")
	if got == nil || got.ID != "thinkpad-t42" && got.ID != "thinkpad-t4x" {
		t.Fatalf("match = %+v", got)
	}
	mac, err := NormalizeMAC("AABBCCDDEEFF")
	if err != nil || mac != "aa:bb:cc:dd:ee:ff" {
		t.Fatalf("mac = %q %v", mac, err)
	}
}

func TestOverrideAndPin(t *testing.T) {
	dir := t.TempDir()
	over := filepath.Join(dir, "hw.yaml")
	if err := os.WriteFile(over, []byte("entries:\n  - id: custom-box\n    name: Custom Box\n    products: [\"CustomBox9000\"]\n    os_families: [linux]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir, over, []Pin{{MAC: "00-11-22-33-44-55", Label: "bench", RecommendedImage: "linux/demo.iso"}}, LookupConfig{})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range s.Catalog() {
		if e.ID == "custom-box" {
			found = true
		}
	}
	if !found {
		t.Fatal("override entry missing")
	}
	c := s.Observe("001122334455", "Nobody", "CustomBox9000", "i386", "pcbios")
	if c.MatchedRule != "custom-box" || !c.Pinned || c.Label != "bench" {
		t.Fatalf("client = %+v", c)
	}
	label := "renamed"
	pinned, err := s.Pin("00:11:22:33:44:55", &label, nil, nil)
	if err != nil || pinned.Label != "renamed" {
		t.Fatalf("pin = %+v %v", pinned, err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "clients.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(b) {
		t.Fatal("clients.json invalid")
	}
}

func TestLiveLookupCachesResult(t *testing.T) {
	searx := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("format") != "json" {
			t.Errorf("format = %q", r.URL.Query().Get("format"))
		}
		io := `{"results":[{"title":"Mystery PC","content":"A 1999 desktop"}]}`
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(io))
	}))
	defer searx.Close()
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("auth = %q", r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"name\":\"Mystery PC\",\"era\":\"1999\",\"os_families\":[\"win98\"]}"}}]}`))
	}))
	defer llm.Close()

	dir := t.TempDir()
	s, err := Open(dir, "", nil, LookupConfig{Enabled: true, SearxngURL: searx.URL, LLMURL: llm.URL, LLMAPIKey: "test-key", LLMModel: "test", Timeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	c := s.Observe("aa:bb:cc:dd:ee:01", "UnknownVendor", "MysteryBox", "i386", "pcbios")
	if c.MatchedRule != "" {
		t.Fatalf("unexpected match %s", c.MatchedRule)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, got := range s.Clients() {
			if got.MAC == "aa:bb:cc:dd:ee:01" && got.Lookup != nil && got.Lookup.Name == "Mystery PC" {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("lookup result was not cached")
}

func TestFallbackFamilies(t *testing.T) {
	got := FallbackFamilies("pcbios", "i386", "Dell")
	if len(got) == 0 || got[0] != "dos" {
		t.Fatalf("fallback = %v", got)
	}
	if !FamilyMatches("winxp", "winxp/xp.iso", "Windows XP", "winxp") {
		t.Fatal("winxp should match")
	}
}
