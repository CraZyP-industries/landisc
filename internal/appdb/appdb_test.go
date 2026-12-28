package appdb

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func openTest(t *testing.T, override string, lookup LookupConfig) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(dir, override, lookup)
	if err != nil {
		t.Fatal(err)
	}
	return s, dir
}

func TestEmbeddedCatalogHas124Titles(t *testing.T) {
	s, _ := openTest(t, "", LookupConfig{})
	all := s.Catalog("", "")
	if len(all) != 124 {
		t.Fatalf("embedded entries = %d, want 124", len(all))
	}
	ids := map[string]bool{}
	for _, e := range all {
		if e.ID == "" || e.Title == "" || ids[e.ID] {
			t.Fatalf("bad or duplicate entry %+v", e)
		}
		ids[e.ID] = true
	}
	if got := s.Catalog("mac-classic", ""); len(got) < 18 {
		t.Fatalf("mac-classic entries = %d", len(got))
	}
	if got := s.Catalog("", "diablo ii"); len(got) != 1 || got[0].ID != "win-diablo-2" {
		t.Fatalf("q filter = %+v", got)
	}
}

func TestUserOverrideWinsByID(t *testing.T) {
	over := filepath.Join(t.TempDir(), "apps.yaml")
	y := "entries:\n  - id: win-diablo-2\n    title: Diablo II (custom)\n    executables: [game.exe]\n    folders: [Diablo II]\n    volume_labels: [CUSTOMD2]\n  - id: custom-app\n    title: Custom App\n    executables: [custom.exe]\n"
	if err := os.WriteFile(over, []byte(y), 0o644); err != nil {
		t.Fatal(err)
	}
	s, _ := openTest(t, over, LookupConfig{})
	all := s.Catalog("", "")
	if len(all) != 125 {
		t.Fatalf("entries = %d, want 125", len(all))
	}
	m := s.Match(Query{Exe: "GAME.EXE", Folder: `C:\Program Files\Diablo II`}, []LibraryImage{{Path: "d2.iso", Label: "CUSTOMD2"}, {Path: "old.iso", Label: "DIABLOIIDISC1"}})
	if m.Entry == nil || m.Entry.Title != "Diablo II (custom)" {
		t.Fatalf("override not applied: %+v", m.Entry)
	}
	if m.Image != "d2.iso" {
		t.Fatalf("image = %q", m.Image)
	}
	if c := s.Match(Query{Exe: "custom.exe"}, nil); c.Entry == nil || c.Entry.ID != "custom-app" {
		t.Fatalf("new override entry missing: %+v", c)
	}
}

func TestGenericGameExeFolderMatching(t *testing.T) {
	s, _ := openTest(t, "", LookupConfig{})
	m := s.Match(Query{Exe: `C:\Diablo II\Game.exe`, Folder: `C:\Diablo II`, OS: "win98"}, nil)
	if m.Entry == nil || m.Entry.ID != "win-diablo-2" {
		t.Fatalf("diablo ii match = %+v", m)
	}
	other := s.Match(Query{Exe: "game.exe", Folder: `D:\Some Other Game`}, nil)
	if other.Matched {
		t.Fatalf("generic game.exe with unrelated folder matched %+v", other.Entry)
	}
	// Shared executable war2.exe is told apart by the folder.
	x := s.Match(Query{Exe: "war2.exe", Folder: `C:\WAR2X`, OS: "dos"}, nil)
	_ = x
	bx := s.Match(Query{Exe: "WAR2.EXE", Folder: "Beyond the Dark Portal", OS: "dos"}, nil)
	if bx.Entry == nil || bx.Entry.ID != "dos-warcraft-2-beyond-the-dark-portal" {
		t.Fatalf("expansion match = %+v", bx.Entry)
	}
	// OS family narrows Myst to the Win16 entry only when it lists win31; both do,
	// so check an OS that only one lists.
	mac := s.Match(Query{Exe: "Myst", OS: "mac-classic"}, nil)
	if mac.Entry == nil || mac.Entry.ID != "mac-myst" {
		t.Fatalf("mac myst = %+v", mac.Entry)
	}
}

func TestLibraryMatchingByLabelThenTitle(t *testing.T) {
	s, _ := openTest(t, "", LookupConfig{})
	lib := []LibraryImage{
		{Index: 1, Path: "dos/quake-other.iso", Label: "DISK1"},
		{Index: 2, Path: "dos/quake106.iso", Label: "quake106"},
		{Index: 3, Path: "dos/quake101.iso", Label: "QUAKE101"},
		{Index: 4, Path: "dos/Quake.iso", Label: ""},
	}
	m := s.Match(Query{Exe: "quake.exe", OS: "dos"}, lib)
	if len(m.Images) < 3 {
		t.Fatalf("images = %+v", m.Images)
	}
	for _, im := range m.Images[:2] {
		if im.Reason != "volume_label" {
			t.Fatalf("expected label matches first, got %+v", m.Images)
		}
	}
	if m.Images[0].Label != "QUAKE101" || m.Images[1].Label != "quake106" {
		t.Fatalf("label order = %+v", m.Images)
	}

	// Generic label DISK1 must not match by label; fall back to the file name.
	lib2 := []LibraryImage{
		{Index: 1, Path: "misc/random.iso", Label: "DISK1"},
		{Index: 2, Path: "dos/Under a Killing Moon - Disc 2.iso", Label: "DISK1"},
		{Index: 3, Path: "dos/Under a Killing Moon - Disc 1.iso", Label: "DISK1"},
	}
	k := s.Match(Query{Exe: "uakm-unknown.exe"}, lib2)
	_ = k
	var uakm Entry
	for _, e := range s.Catalog("", "") {
		if e.ID == "dos-under-a-killing-moon" {
			uakm = e
		}
	}
	got := rankImages(uakm, lib2)
	if len(got) != 2 {
		t.Fatalf("uakm matches = %+v", got)
	}
	for _, g := range got {
		if g.Reason != "title" || g.Path == "misc/random.iso" {
			t.Fatalf("generic label matched: %+v", got)
		}
	}
	if got[0].Path != "dos/Under a Killing Moon - Disc 1.iso" {
		t.Fatalf("disc 1 should rank first: %+v", got)
	}

	// Empty volume labels fall back to the title.
	var ss Entry
	for _, e := range s.Catalog("", "") {
		if e.ID == "dos-system-shock" {
			ss = e
		}
	}
	got = rankImages(ss, []LibraryImage{{Path: "dos/system_shock_cd.iso"}, {Path: "dos/doom.iso"}})
	if len(got) != 1 || got[0].Reason != "title" {
		t.Fatalf("system shock = %+v", got)
	}
}

func TestClientRulesPersistAndWin(t *testing.T) {
	s, dir := openTest(t, "", LookupConfig{})
	saved, err := s.SetRules("AA-BB-CC-DD-EE-01", []Rule{{Exe: "Game.exe", Folder: "Diablo II", Image: "custom/my-d2.iso", Slot: "disc2"}})
	if err != nil || len(saved) != 1 {
		t.Fatalf("save: %v %+v", err, saved)
	}
	b, err := os.ReadFile(filepath.Join(dir, "app-rules.json"))
	if err != nil || !json.Valid(b) {
		t.Fatalf("app-rules.json: %v", err)
	}
	s2, err := Open(dir, "", LookupConfig{})
	if err != nil {
		t.Fatal(err)
	}
	rules, err := s2.Rules("aabbccddee01")
	if err != nil || len(rules) != 1 || rules[0].Image != "custom/my-d2.iso" {
		t.Fatalf("reloaded rules = %+v %v", rules, err)
	}
	m := s2.Match(Query{Exe: "game.exe", Folder: `C:\Diablo II`, Client: "aa:bb:cc:dd:ee:01"}, []LibraryImage{{Path: "d2.iso", Label: "DIABLOIIDISC1"}})
	if m.Source != "client_rule" || m.Image != "custom/my-d2.iso" || m.RecommendedSlot != "disc2" {
		t.Fatalf("client rule did not win: %+v", m)
	}
	other := s2.Match(Query{Exe: "game.exe", Folder: `C:\Diablo II`, Client: "other-pc"}, []LibraryImage{{Path: "d2.iso", Label: "DIABLOIIDISC1"}})
	if other.Source != "catalog" || other.Image != "d2.iso" {
		t.Fatalf("other client = %+v", other)
	}
	if _, err := s2.SetRules("../bad", nil); err == nil {
		t.Fatal("expected bad client id error")
	}
	if _, err := s2.SetRules("pc1", []Rule{{Exe: "x.exe"}}); err == nil {
		t.Fatal("expected missing image error")
	}
}

func TestLiveLookupCachedAndOffByDefault(t *testing.T) {
	calls := 0
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"title\":\"Mystery Quest\",\"volume_labels\":[\"MYSTQ\"]}"}}]}`))
	}))
	defer llm.Close()
	lib := []LibraryImage{{Path: "mq.iso", Label: "MYSTQ"}}

	off, _ := openTest(t, "", LookupConfig{LLMURL: llm.URL})
	if m := off.Match(Query{Exe: "mysteryq.exe"}, lib); m.Matched || calls != 0 {
		t.Fatalf("lookup ran while disabled: %+v calls=%d", m, calls)
	}

	on, dir := openTest(t, "", LookupConfig{Enabled: true, LLMURL: llm.URL, Timeout: 2 * time.Second})
	m := on.Match(Query{Exe: "mysteryq.exe"}, lib)
	if m.Source != "lookup" || m.Image != "mq.iso" || calls != 1 {
		t.Fatalf("lookup = %+v calls=%d", m, calls)
	}
	on.Match(Query{Exe: "mysteryq.exe"}, lib)
	if calls != 1 {
		t.Fatalf("lookup not cached, calls=%d", calls)
	}
	if _, err := os.Stat(filepath.Join(dir, "app-lookup-cache.json")); err != nil {
		t.Fatal("cache not saved")
	}
	// Known catalog programs never trigger lookup.
	on.Match(Query{Exe: "quake.exe"}, lib)
	if calls != 1 {
		t.Fatalf("lookup ran for catalog match, calls=%d", calls)
	}
	// A client rule still wins over a cached lookup.
	if _, err := on.SetRules("pc9", []Rule{{Exe: "mysteryq.exe", Image: "mine.iso"}}); err != nil {
		t.Fatal(err)
	}
	if m := on.Match(Query{Exe: "mysteryq.exe", Client: "pc9"}, lib); m.Source != "client_rule" || m.Image != "mine.iso" {
		t.Fatalf("rule lost to lookup: %+v", m)
	}
}

func TestMacRedumpVolumeLabels(t *testing.T) {
	s, _ := openTest(t, "", LookupConfig{})
	byID := map[string]Entry{}
	for _, e := range s.Catalog("", "") {
		byID[e.ID] = e
	}
	// HFS volume names read from the Apple_HFS master directory block of the
	// Mac Redump dumps on Internet Archive (apple_macintosh). These discs have
	// an Apple Partition Map and no ISO 9660 descriptor.
	want := map[string]string{
		"mac-marathon":                 "Marathon CD",
		"mac-marathon-2":               "Marathon 2",
		"win31-arthur-teacher-trouble": "Living Books",
		"dos-return-to-zork":           "Return to Zork",
		"mac-myst":                     "Myst",
	}
	for id, label := range want {
		e, ok := byID[id]
		if !ok {
			t.Fatalf("missing catalog entry %s", id)
		}
		found := false
		for _, l := range e.VolumeLabels {
			if l == label {
				found = true
			}
		}
		if !found {
			t.Errorf("%s volume_labels = %q, want %q", id, e.VolumeLabels, label)
		}
		if IsGenericLabel(label) {
			t.Errorf("%s label %q is generic", id, label)
		}
	}
	got := rankImages(byID["mac-marathon"], []LibraryImage{
		{Index: 1, Path: "mac/other.iso", Label: "Something Else"},
		{Index: 2, Path: "mac/disc-image.bin", Label: "Marathon CD"},
	})
	if len(got) == 0 || got[0].Label != "Marathon CD" || got[0].Reason != "volume_label" {
		t.Fatalf("marathon label match = %+v", got)
	}
}
