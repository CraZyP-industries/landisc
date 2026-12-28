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

	"github.com/CraZyP-industries/landisc/internal/bootdb"
	"github.com/CraZyP-industries/landisc/internal/iso9660"
	"github.com/CraZyP-industries/landisc/internal/library"
	"github.com/CraZyP-industries/landisc/internal/slots"
)

func TestBootEndpoints(t *testing.T) {
	root := t.TempDir()
	libdir := filepath.Join(root, "library")
	if err := os.MkdirAll(filepath.Join(libdir, "winxp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := iso9660.BuildISO(filepath.Join(libdir, "winxp", "xp.iso"), []iso9660.BuildFile{{Path: "README.TXT", Data: []byte("xp")}}, iso9660.BuildOptions{}); err != nil {
		t.Fatal(err)
	}
	lib := library.New(libdir)
	if err := lib.Rescan(); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(root, "data")
	mgr, err := slots.New(lib, slots.Options{DataDir: data, SlotNames: []string{"disc1", "install"}, MacAppleDouble: true})
	if err != nil {
		t.Fatal(err)
	}
	store, err := bootdb.Open(data, "", nil, bootdb.LookupConfig{})
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{Mgr: mgr, Boot: store, InstallSlot: "install", IQNPrefix: "iqn.2026-12.productions.crazyp.landisc", ISCSIPort: "3260", HTTPPort: "8080"}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/boot/landisc.ipxe?manufacturer=IBM&product=ThinkPad%20T42&arch=i386&platform=pcbios&mac=aa:bb:cc:dd:ee:ff")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	text := string(body)
	if resp.Header.Get("Content-Type") != "text/plain; charset=utf-8" || !strings.HasPrefix(text, "#!ipxe") {
		t.Fatalf("ipxe response %s %s", resp.Header.Get("Content-Type"), text)
	}
	if !strings.Contains(text, "ThinkPad T40/T41/T42/T43") || !strings.Contains(text, "Recommended:") || !strings.Contains(text, "Back to RetroNAS menu") {
		t.Fatalf("menu missing recommendation:\n%s", text)
	}
	if !strings.Contains(text, "tftp://${next-server}/pxe/ipxe/menu.ipxe") {
		t.Fatalf("default return missing:\n%s", text)
	}

	resp, err = http.Get(ts.URL + "/boot/ipxe-load?slot=install&image=winxp%2Fxp.iso&keep=1")
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	text = string(body)
	if !strings.Contains(text, "sanboot --keep") || !strings.Contains(text, ":install") {
		t.Fatalf("load script:\n%s", text)
	}

	resp, err = http.Get(ts.URL + "/boot/mac")
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), "PowerPC OS 8/9") || !strings.Contains(string(body), "<HTML>") {
		t.Fatalf("mac page:\n%s", body)
	}

	resp, err = http.Get(ts.URL + "/api/v1/boot/hardware")
	if err != nil {
		t.Fatal(err)
	}
	var entries []bootdb.Entry
	if err := json.NewDecoder(resp.Body).Decode(&entries); err != nil || len(entries) < 40 {
		t.Fatalf("hardware %d %v", len(entries), err)
	}
	resp.Body.Close()

	req, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/boot/clients/aabbccddeeff", strings.NewReader(`{"label":"bench","os_family":"winxp"}`))
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var pinned bootdb.Client
	if err := json.NewDecoder(resp.Body).Decode(&pinned); err != nil || pinned.Label != "bench" || pinned.MAC != "aa:bb:cc:dd:ee:ff" {
		t.Fatalf("pin %+v %v", pinned, err)
	}
	resp.Body.Close()

	resp, err = http.Get(ts.URL + "/api/v1/boot/clients")
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), "bench") {
		t.Fatalf("clients %s", body)
	}

	for _, p := range []string{"views/disc1", "views/install", "views/_LANDISC", "views-mac/install"} {
		if _, err := os.Lstat(filepath.Join(data, p)); err != nil {
			t.Fatalf("missing host view %s: %v", p, err)
		}
	}
}
