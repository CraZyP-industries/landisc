package web

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CraZyP-industries/landisc/internal/iso9660"
	"github.com/CraZyP-industries/landisc/internal/library"
	"github.com/CraZyP-industries/landisc/internal/slots"
)

func formatsEnv(t *testing.T) (*httptest.Server, *slots.Manager) {
	t.Helper()
	root := t.TempDir()
	libdir := filepath.Join(root, "library")
	for _, d := range []string{"dos", "apple2", "c64"} {
		if err := os.MkdirAll(filepath.Join(libdir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := iso9660.BuildISO(filepath.Join(libdir, "dos", "doom.iso"), []iso9660.BuildFile{{Path: "README.TXT", Data: []byte("doom")}}, iso9660.BuildOptions{}); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(libdir, "apple2", "game.nib"), make([]byte, 232960), 0o644)
	os.WriteFile(filepath.Join(libdir, "apple2", "game.woz"), append([]byte("WOZ2\xff\n\r\n"), make([]byte, 1000)...), 0o644)
	os.WriteFile(filepath.Join(libdir, "c64", "disk.nib"), append([]byte("MNIB-1541-RAW"), make([]byte, 1000)...), 0o644)
	lib := library.New(libdir)
	if err := lib.Rescan(); err != nil {
		t.Fatal(err)
	}
	mgr, err := slots.New(lib, slots.Options{DataDir: filepath.Join(root, "data"), SlotNames: []string{"disc1"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{Mgr: mgr}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, mgr
}

func getJSON(t *testing.T, url string, v any) int {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		t.Fatalf("%s: %v", url, err)
	}
	return resp.StatusCode
}

func TestFormatsEndpoint(t *testing.T) {
	ts, _ := formatsEnv(t)
	var all struct {
		Count      int                  `json:"count"`
		Extensions int                  `json:"extensions"`
		Formats    []library.FormatInfo `json:"formats"`
	}
	if code := getJSON(t, ts.URL+"/api/v1/formats", &all); code != 200 {
		t.Fatalf("status %d", code)
	}
	if all.Count != len(all.Formats) || all.Extensions != len(library.SupportedExtensions()) || all.Count < all.Extensions {
		t.Fatalf("counts: %+v", all)
	}
	names := map[string]bool{}
	for _, f := range all.Formats {
		names[f.Name] = true
		if !f.Capabilities.FileShare {
			t.Errorf("%s: file_share false", f.Name)
		}
	}
	for _, n := range []string{"apple2-nib", "apple2-woz", "apple2-2mg", "c64-nib", "c64-g64", "iso9660", "hxc-hfe", "supercard-pro"} {
		if !names[n] {
			t.Errorf("format %s missing from /api/v1/formats", n)
		}
	}
	var flux struct {
		Formats []library.FormatInfo `json:"formats"`
	}
	getJSON(t, ts.URL+"/api/v1/formats?media_kind=floppy_flux", &flux)
	if len(flux.Formats) == 0 {
		t.Fatal("no flux formats")
	}
	for _, f := range flux.Formats {
		if f.MediaKind != library.MediaFloppyFlux {
			t.Errorf("flux filter returned %s", f.MediaKind)
		}
	}
	var a2 struct {
		Formats []library.FormatInfo `json:"formats"`
	}
	getJSON(t, ts.URL+"/api/v1/formats?platform=apple2", &a2)
	if len(a2.Formats) < 8 {
		t.Errorf("apple2 formats = %d", len(a2.Formats))
	}
}

func TestLibraryFilters(t *testing.T) {
	ts, _ := formatsEnv(t)
	paths := func(q string) []string {
		var imgs []library.Image
		getJSON(t, ts.URL+"/api/v1/library"+q, &imgs)
		var out []string
		for _, im := range imgs {
			out = append(out, im.Path)
		}
		return out
	}
	if got := paths(""); len(got) != 4 {
		t.Fatalf("all = %v", got)
	}
	if got := paths("?media_kind=optical"); len(got) != 1 || got[0] != "dos/doom.iso" {
		t.Errorf("optical = %v", got)
	}
	if got := paths("?media_kind=floppy_nibble"); len(got) != 3 {
		t.Errorf("nibble = %v", got)
	}
	if got := paths("?platform=apple2"); len(got) != 2 {
		t.Errorf("apple2 = %v", got)
	}
	if got := paths("?platform=c64&media_kind=floppy_nibble"); len(got) != 1 || got[0] != "c64/disk.nib" {
		t.Errorf("c64 nibble = %v", got)
	}
	if got := paths("?platform=dos"); len(got) != 1 || got[0] != "dos/doom.iso" {
		t.Errorf("legacy folder platform filter = %v", got)
	}
	// Existing JSON fields are still present.
	resp, _ := http.Get(ts.URL + "/api/v1/images")
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	for _, k := range []string{`"index"`, `"path"`, `"format":"iso9660"`, `"media_kind":"optical"`, `"format_id"`, `"capabilities"`, `"optical_slot":true`} {
		if !strings.Contains(string(b), k) {
			t.Errorf("library JSON missing %s: %s", k, b)
		}
	}
}

func TestSlotRejectsNonOptical(t *testing.T) {
	ts, mgr := formatsEnv(t)
	if _, err := mgr.Load("disc1", "dos/doom.iso", "test"); err != nil {
		t.Fatal(err)
	}
	for _, img := range []string{"apple2/game.nib", "apple2/game.woz", "c64/disk.nib"} {
		st, err := mgr.Load("disc1", img, "test")
		if err == nil || !strings.Contains(err.Error(), "not an optical disc") {
			t.Errorf("%s: err = %v", img, err)
		}
		if st.Image != "dos/doom.iso" {
			t.Errorf("%s: slot changed to %s", img, st.Image)
		}
	}
	resp, err := http.Post(ts.URL+"/api/v1/slots/disc1/load", "application/json", strings.NewReader(`{"image":"apple2/game.nib"}`))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 400 || !strings.Contains(string(b), "not_optical") {
		t.Errorf("api load nib: %d %s", resp.StatusCode, b)
	}
	// Legacy swap page only offers optical images.
	resp, _ = http.Get(ts.URL + "/swap?slot=disc1")
	b, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(b), "dos/doom.iso") || strings.Contains(string(b), ".nib") {
		t.Errorf("swap page: %s", b)
	}
}
