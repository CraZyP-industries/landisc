package landisc_test

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/CraZyP-industries/landisc/internal/appledouble"
	"github.com/CraZyP-industries/landisc/internal/config"
	"github.com/CraZyP-industries/landisc/internal/hfs/hfstest"
	"github.com/CraZyP-industries/landisc/internal/iso9660"
	"github.com/CraZyP-industries/landisc/internal/library"
	"github.com/CraZyP-industries/landisc/internal/slots"
)

func rawify(iso []byte, mode2 bool) []byte {
	n := len(iso) / 2048
	out := make([]byte, n*2352)
	for i := 0; i < n; i++ {
		s := out[i*2352:]
		for j := 1; j < 11; j++ {
			s[j] = 0xFF
		}
		if mode2 {
			s[15] = 2
			copy(s[24:], iso[i*2048:(i+1)*2048])
		} else {
			s[15] = 1
			copy(s[16:], iso[i*2048:(i+1)*2048])
		}
	}
	return out
}

func macFixture() []hfstest.FixtureNode {
	var app [32]byte
	copy(app[0:], "APPLsyst")
	app[8] = 0x20
	return []hfstest.FixtureNode{
		{Parent: 2, Name: "My App", ID: 16, Data: []byte("mac data"), Rsrc: []byte("mac resource"), Finder: app},
		{Parent: 2, Name: "Read Me", ID: 17, Data: []byte("readme")},
	}
}

// phase2Library adds BIN/CUE, HFS hybrid, HFS+ and a standalone .bin.
func phase2Library(t *testing.T, e *env) {
	t.Helper()
	makeISO(t, filepath.Join(e.lib, "pc", "game.iso"), "GAME", "game-data", iso9660.BuildOptions{})
	iso, _ := os.ReadFile(filepath.Join(e.lib, "pc", "game.iso"))
	raw := rawify(iso, true)
	audio := make([]byte, 75*2352)
	os.WriteFile(filepath.Join(e.lib, "pc", "game.bin"), append(raw, audio...), 0o644)
	frames := len(raw) / 2352
	cue := "FILE \"game.bin\" BINARY\n  TRACK 01 MODE2/2352\n    INDEX 01 00:00:00\n  TRACK 02 AUDIO\n    INDEX 01 " + msf(frames) + "\n"
	os.WriteFile(filepath.Join(e.lib, "pc", "game.cue"), []byte(cue), 0o644)

	makeISO(t, filepath.Join(e.lib, "pc", "solo.iso"), "SOLO", "solo", iso9660.BuildOptions{})
	solo, _ := os.ReadFile(filepath.Join(e.lib, "pc", "solo.iso"))
	os.WriteFile(filepath.Join(e.lib, "pc", "solo.bin"), rawify(solo, false), 0o644)
	os.Remove(filepath.Join(e.lib, "pc", "solo.iso"))

	os.MkdirAll(filepath.Join(e.lib, "mac"), 0o755)
	hybrid := append([]byte(nil), iso...)
	h := hfstest.BuildClassicFixture("Mac Side", macFixture())
	copy(hybrid, h)
	os.WriteFile(filepath.Join(e.lib, "mac", "hybrid.iso"), hybrid, 0o644)
	os.WriteFile(filepath.Join(e.lib, "mac", "plus.img"), hfstest.BuildPlusFixture("Plus Mac", macFixture(), "H+"), 0o644)

	if err := e.libObj.Rescan(); err != nil {
		t.Fatal(err)
	}
}

func msf(f int) string {
	p := func(n int) string { return string(rune('0'+n/10)) + string(rune('0'+n%10)) }
	return p(f/(75*60)) + ":" + p((f/75)%60) + ":" + p(f%75)
}

func findImage(list []library.Image, p string) *library.Image {
	for i := range list {
		if list[i].Path == p {
			return &list[i]
		}
	}
	return nil
}

func TestPhase2LibraryIndex(t *testing.T) {
	e := setup(t)
	phase2Library(t, e)
	list := e.libObj.List()
	cue := findImage(list, "pc/game.cue")
	if cue == nil || !strings.Contains(cue.Format, "bin/cue mode2/2352") || !strings.Contains(cue.Format, "audio") || cue.Label != "GAME" {
		t.Fatalf("cue index: %+v", cue)
	}
	if findImage(list, "pc/game.bin") != nil {
		t.Error("game.bin listed although game.cue references it")
	}
	solo := findImage(list, "pc/solo.bin")
	if solo == nil || !strings.Contains(solo.Format, "mode1/2352") || solo.Label != "SOLO" {
		t.Errorf("standalone bin: %+v", solo)
	}
	hy := findImage(list, "mac/hybrid.iso")
	if hy == nil || !hy.Mac || !strings.Contains(hy.Format, "hfs-hybrid") || hy.Platform != "mac" {
		t.Errorf("hybrid: %+v", hy)
	}
	pl := findImage(list, "mac/plus.img")
	if pl == nil || pl.Format != "hfs+" || pl.Label != "Plus Mac" {
		t.Errorf("plus: %+v", pl)
	}
	// resolving the .bin name of a cue-referenced file still works? not required.
	if _, err := e.mgr.Load("disc1", "pc/game.cue", "test"); err != nil {
		t.Fatal(err)
	}
	if got := e.marker(t, "disc1"); got != "game-data" {
		t.Errorf("cue load marker %q", got)
	}
}

func TestPhase2MacViewsAndSwap(t *testing.T) {
	e := setup(t)
	phase2Library(t, e)
	m, err := slots.New(e.libObj, slots.Options{DataDir: e.data, SlotNames: config.Default().SlotNames(), MacAppleDouble: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Load("disc1", "mac/hybrid.iso", "test"); err != nil {
		t.Fatal(err)
	}
	pc := filepath.Join(e.data, "slots", "disc1", "pc")
	mac := filepath.Join(e.data, "slots", "disc1", "mac")
	if b, err := os.ReadFile(filepath.Join(pc, "MARKER.TXT")); err != nil || strings.TrimSpace(string(b)) != "game-data" {
		t.Errorf("hybrid pc view: %q %v", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(mac, "My App")); err != nil || string(b) != "mac data" {
		t.Errorf("hybrid mac view: %q %v", b, err)
	}
	sb, err := os.ReadFile(filepath.Join(mac, "._My App"))
	if err != nil {
		t.Fatalf("appledouble sidecar: %v", err)
	}
	fi, rsrc, err := appledouble.Parse(sb)
	if err != nil || string(rsrc) != "mac resource" || string(fi[0:4]) != "APPL" || string(fi[4:8]) != "syst" {
		t.Errorf("sidecar parse: %v %q %q", err, rsrc, fi[:8])
	}
	if binary.BigEndian.Uint32(sb[0:]) != 0x00051607 {
		t.Error("bad appledouble magic")
	}

	// hot-swap to HFS+ image, then to a PC image
	if _, err := m.Load("disc1", "mac/plus.img", "test"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(mac, "My App")); err != nil || string(b) != "mac data" {
		t.Errorf("plus mac view: %q %v", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(pc, "My App")); err != nil || string(b) != "mac data" {
		t.Errorf("plus pc view (data forks): %q %v", b, err)
	}
	if _, err := m.Load("disc1", "dos/doom.iso", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(mac, "MARKER.TXT")); err != nil {
		t.Errorf("mac view not updated on swap to PC disc: %v", err)
	}
	if _, err := os.Stat(filepath.Join(mac, "My App")); err == nil {
		t.Error("old Mac content still present after swap")
	}
	if _, err := m.Eject("disc1", "test"); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"pc", "mac"} {
		if _, err := os.Stat(filepath.Join(e.data, "slots", "disc1", v, "EMPTY.TXT")); err != nil {
			t.Errorf("ejected %s view lacks EMPTY.TXT", v)
		}
	}
}

func TestPhase2WebUI(t *testing.T) {
	d := startDaemon(t)
	for _, p := range []string{"/app/", "/ui/", "/app/app.css", "/app/app.js"} {
		if code, body := d.get(t, p); code != 200 || len(body) < 50 {
			t.Errorf("%s: %d len %d", p, code, len(body))
		}
	}
	_, body := d.get(t, "/app/")
	for _, want := range []string{"<!doctype html>", "Search name or label", "/legacy", "app.js"} {
		if !strings.Contains(body, want) {
			t.Errorf("modern UI missing %q", want)
		}
	}
	if strings.Contains(body, "http://") || strings.Contains(body, "https://") {
		t.Error("modern UI references an external URL")
	}
	// retro UI intact and script-free
	code, legacy := d.get(t, "/legacy")
	if code != 200 || !strings.Contains(legacy, "<TABLE BORDER") || strings.Contains(strings.ToLower(legacy), "<script") {
		t.Errorf("legacy UI changed: %d", code)
	}
	code, legacy = d.get(t, "/")
	if code != 200 || strings.Contains(strings.ToLower(legacy), "<script") {
		t.Errorf("root legacy UI: %d", code)
	}

	// SSE delivers slot changes
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+d.http+"/api/v1/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("events content type %q", ct)
	}
	r, _ := http.NewRequest(http.MethodPut, "http://"+d.http+"/api/v1/slots/disc2", strings.NewReader(`{"image":"dos/doom.iso"}`))
	r.Header.Set("Content-Type", "application/json")
	if res, err := http.DefaultClient.Do(r); err != nil || res.StatusCode != 200 {
		t.Fatalf("load: %v", err)
	}
	sc := bufio.NewScanner(resp.Body)
	got := false
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "data: [") && strings.Contains(line, "dos/doom.iso") {
			var ss []slots.Slot
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ss); err == nil {
				got = true
			}
			break
		}
	}
	if !got {
		t.Error("no slot change event received")
	}
	if code, body := d.get(t, "/mac/disc2/"); code != 200 || !strings.Contains(body, "MARKER.TXT") {
		t.Errorf("mac view listing: %d %s", code, body)
	}
}
