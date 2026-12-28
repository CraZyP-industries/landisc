package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/CraZyP-industries/landisc/internal/appdb"
	"github.com/CraZyP-industries/landisc/internal/iso9660"
	"github.com/CraZyP-industries/landisc/internal/library"
	"github.com/CraZyP-industries/landisc/internal/slots"
)

func appsTestServer(t *testing.T) (*httptest.Server, *slots.Manager, string) {
	t.Helper()
	root := t.TempDir()
	libdir := filepath.Join(root, "library")
	for _, d := range []string{"dos", "win98"} {
		if err := os.MkdirAll(filepath.Join(libdir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	images := []struct{ path, label string }{
		{"dos/quake.iso", "QUAKE106"},
		{"dos/killing-moon.iso", "Under a Killing Moon"},
		{"win98/diablo2-disc1.iso", "DIABLOIIDISC1"},
		{"win98/diablo2-custom.iso", "MYD2"},
	}
	for _, im := range images {
		if err := iso9660.BuildISO(filepath.Join(libdir, filepath.FromSlash(im.path)), []iso9660.BuildFile{{Path: "README.TXT", Data: []byte("x")}}, iso9660.BuildOptions{Label: im.label}); err != nil {
			t.Fatal(err)
		}
	}
	lib := library.New(libdir)
	if err := lib.Rescan(); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(root, "data")
	mgr, err := slots.New(lib, slots.Options{DataDir: data, SlotNames: []string{"disc1", "disc2"}})
	if err != nil {
		t.Fatal(err)
	}
	store, err := appdb.Open(data, "", appdb.LookupConfig{})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer((&Server{Mgr: mgr, Apps: store}).Handler())
	t.Cleanup(ts.Close)
	return ts, mgr, data
}

func getJSON(t *testing.T, url string, v any) int {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		t.Fatalf("decode %s: %v", url, err)
	}
	return resp.StatusCode
}

func sendJSON(t *testing.T, method, url string, body any, v any) int {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, url, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if v != nil {
		if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
			t.Fatalf("decode %s: %v", url, err)
		}
	}
	return resp.StatusCode
}

func TestAppsCatalogEndpoint(t *testing.T) {
	ts, _, _ := appsTestServer(t)
	var all struct {
		Count   int           `json:"count"`
		Entries []appdb.Entry `json:"entries"`
	}
	if code := getJSON(t, ts.URL+"/api/v1/apps/catalog", &all); code != 200 || all.Count != 124 {
		t.Fatalf("catalog code=%d count=%d", code, all.Count)
	}
	var mac struct {
		Entries []appdb.Entry `json:"entries"`
	}
	getJSON(t, ts.URL+"/api/v1/apps/catalog?os=mac-classic", &mac)
	if len(mac.Entries) == 0 || len(mac.Entries) >= 80 {
		t.Fatalf("os filter returned %d", len(mac.Entries))
	}
	for _, e := range mac.Entries {
		found := false
		for _, f := range e.OSFamilies {
			if f == "mac-classic" {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s is not mac-classic", e.ID)
		}
	}
	var q struct {
		Entries []appdb.Entry `json:"entries"`
	}
	getJSON(t, ts.URL+"/api/v1/apps/catalog?q=QUAKE106", &q)
	if len(q.Entries) != 1 || q.Entries[0].ID != "dos-quake" {
		t.Fatalf("q filter = %+v", q.Entries)
	}
}

func TestAppsMatchEndpoint(t *testing.T) {
	ts, _, _ := appsTestServer(t)
	var m appdb.Match
	if code := getJSON(t, ts.URL+"/api/v1/apps/match?exe=QUAKE.EXE&os=dos", &m); code != 200 {
		t.Fatalf("code %d", code)
	}
	if m.Source != "catalog" || m.Entry == nil || m.Entry.ID != "dos-quake" || m.Image != "dos/quake.iso" || m.RecommendedSlot != "disc1" {
		t.Fatalf("quake match = %+v", m)
	}
	if len(m.Images) == 0 || m.Images[0].Reason != "volume_label" {
		t.Fatalf("quake images = %+v", m.Images)
	}
	var d2 appdb.Match
	getJSON(t, ts.URL+"/api/v1/apps/match?exe=Game.exe&folder=C:%5C%5CDiablo%20II&os=win98", &d2)
	if d2.Entry == nil || d2.Entry.ID != "win-diablo-2" || d2.Image != "win98/diablo2-disc1.iso" {
		t.Fatalf("diablo ii match = %+v", d2)
	}
	resp, _ := http.Get(ts.URL + "/api/v1/apps/match")
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("missing exe status %d", resp.StatusCode)
	}
}

func TestAppsClientRulesEndpoint(t *testing.T) {
	ts, _, data := appsTestServer(t)
	body := map[string]any{"rules": []map[string]string{{"exe": "game.exe", "folder": "Diablo II", "image": "win98/diablo2-custom.iso", "slot": "disc2"}}}
	var saved struct {
		Client string       `json:"client"`
		Rules  []appdb.Rule `json:"rules"`
	}
	if code := sendJSON(t, http.MethodPut, ts.URL+"/api/v1/apps/clients/AA-BB-CC-DD-EE-02/rules", body, &saved); code != 200 {
		t.Fatalf("put status %d", code)
	}
	if saved.Client != "aa:bb:cc:dd:ee:02" || len(saved.Rules) != 1 {
		t.Fatalf("saved = %+v", saved)
	}
	if _, err := os.Stat(filepath.Join(data, "app-rules.json")); err != nil {
		t.Fatal("app-rules.json not written")
	}
	var got struct {
		Rules []appdb.Rule `json:"rules"`
	}
	getJSON(t, ts.URL+"/api/v1/apps/clients/aabbccddee02/rules", &got)
	if len(got.Rules) != 1 || got.Rules[0].Image != "win98/diablo2-custom.iso" {
		t.Fatalf("rules = %+v", got.Rules)
	}
	var m appdb.Match
	getJSON(t, ts.URL+"/api/v1/apps/match?exe=game.exe&folder=Diablo%20II&client=aa:bb:cc:dd:ee:02", &m)
	if m.Source != "client_rule" || m.Image != "win98/diablo2-custom.iso" || m.RecommendedSlot != "disc2" {
		t.Fatalf("client rule match = %+v", m)
	}
	if code := sendJSON(t, http.MethodPut, ts.URL+"/api/v1/apps/clients/pc1/rules", map[string]any{"rules": []map[string]string{{"exe": "x.exe"}}}, nil); code != 400 {
		t.Fatalf("invalid rule status %d", code)
	}
}

func TestAppsLaunchMountsSlot(t *testing.T) {
	ts, mgr, _ := appsTestServer(t)
	var out struct {
		Slot  slots.Slot   `json:"slot"`
		Image string       `json:"image"`
		Match *appdb.Match `json:"match"`
	}
	code := sendJSON(t, http.MethodPost, ts.URL+"/api/v1/apps/launch", map[string]string{"exe": "quake.exe", "os": "dos"}, &out)
	if code != 200 || out.Slot.Name != "disc1" || out.Slot.Image != "dos/quake.iso" || out.Slot.State != "ready" {
		t.Fatalf("launch code=%d out=%+v", code, out)
	}
	if out.Match == nil || out.Match.Entry == nil || out.Match.Entry.ID != "dos-quake" {
		t.Fatalf("launch match = %+v", out.Match)
	}
	st, err := mgr.Get("disc1")
	if err != nil || st.Image != "dos/quake.iso" {
		t.Fatalf("disc1 = %+v %v", st, err)
	}

	// Explicit image and slot.
	code = sendJSON(t, http.MethodPost, ts.URL+"/api/v1/apps/launch", map[string]string{"exe": "game.exe", "folder": "Diablo II", "slot": "disc2", "image": "win98/diablo2-custom.iso"}, &out)
	if code != 200 || out.Slot.Name != "disc2" || out.Slot.Image != "win98/diablo2-custom.iso" {
		t.Fatalf("explicit launch code=%d out=%+v", code, out)
	}

	// Client rule chooses the slot when none is given.
	sendJSON(t, http.MethodPut, ts.URL+"/api/v1/apps/clients/pc7/rules", []map[string]string{{"exe": "game.exe", "image": "win98/diablo2-custom.iso", "slot": "disc2"}}, nil)
	code = sendJSON(t, http.MethodPost, ts.URL+"/api/v1/apps/launch", map[string]string{"exe": "game.exe", "client": "pc7"}, &out)
	if code != 200 || out.Slot.Name != "disc2" || out.Match == nil || out.Match.Source != "client_rule" {
		t.Fatalf("rule launch code=%d out=%+v", code, out)
	}

	// Unknown program with no image.
	code = sendJSON(t, http.MethodPost, ts.URL+"/api/v1/apps/launch", map[string]string{"exe": "nosuchprogram.exe"}, nil)
	if code != 404 {
		t.Fatalf("unknown launch status %d", code)
	}
	code = sendJSON(t, http.MethodPost, ts.URL+"/api/v1/apps/launch", map[string]string{"image": "missing.iso"}, nil)
	if code != 404 {
		t.Fatalf("missing image status %d", code)
	}
	code = sendJSON(t, http.MethodPost, ts.URL+"/api/v1/apps/launch", map[string]string{"exe": "quake.exe", "slot": "disc9"}, nil)
	if code != 404 {
		t.Fatalf("missing slot status %d", code)
	}
}

func TestAppsDisabledWithoutStore(t *testing.T) {
	srv := httptest.NewServer((&Server{}).Handler())
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/v1/apps/catalog")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestAppsDetectEndpoint(t *testing.T) {
	ts, _, _ := appsTestServer(t)
	var out appdb.DetectResponse
	body := map[string]any{
		"os": "dos",
		"items": []map[string]any{
			{"name": "Duke Nukem 3D", "exe": `C:\DUKE3D\DUKE3D.EXE`, "folder": `C:\DUKE3D`},
			{"name": "Unlisted Racer", "exe": "RACER.EXE", "files": []string{"SECDRV.SYS"}},
			{"name": "Under a Killing Moon", "exe": "MOON.EXE"},
			{"name": "Plain Notepad", "exe": "NOTEPAD.EXE"},
		},
	}
	if code := sendJSON(t, http.MethodPost, ts.URL+"/api/v1/apps/detect", body, &out); code != 200 {
		t.Fatalf("detect status %d", code)
	}
	if out.Summary.Total != 4 || len(out.Results) != 4 {
		t.Fatalf("summary = %+v", out.Summary)
	}
	if r := out.Results[0]; r.RequiresDisc != "yes" || r.Confidence != "catalog" || r.AppID != "dos-duke-nukem-3d" || r.SuggestedRule == nil {
		t.Fatalf("duke = %+v", r)
	}
	if r := out.Results[1]; r.RequiresDisc != "likely" || r.Confidence != "heuristic" {
		t.Fatalf("safedisc = %+v", r)
	}
	if r := out.Results[2]; r.RequiresDisc != "likely" || r.Confidence != "library_match" || r.SuggestedImage != "dos/killing-moon.iso" {
		t.Fatalf("library = %+v", r)
	}
	if r := out.Results[3]; r.RequiresDisc != "unknown" {
		t.Fatalf("plain = %+v", r)
	}
	if out.Summary.Yes+out.Summary.Likely+out.Summary.Unknown != out.Summary.Total {
		t.Fatalf("summary mismatch %+v", out.Summary)
	}
	if code := sendJSON(t, http.MethodGet, ts.URL+"/api/v1/apps/detect", nil, nil); code != 405 {
		t.Fatalf("GET detect status %d, want 405", code)
	}
}
