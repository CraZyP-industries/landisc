package web

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CraZyP-industries/landisc/internal/bootdb"
	"github.com/CraZyP-industries/landisc/internal/library"
	"github.com/CraZyP-industries/landisc/internal/slots"
)

func TestModernBootClientsUI(t *testing.T) {
	root := t.TempDir()
	lib := library.New(filepath.Join(root, "library"))
	mgr, err := slots.New(lib, slots.Options{DataDir: filepath.Join(root, "data"), SlotNames: []string{"disc1", "install"}})
	if err != nil {
		t.Fatal(err)
	}
	store, err := bootdb.Open(filepath.Join(root, "data"), "", nil, bootdb.LookupConfig{})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer((&Server{Mgr: mgr, Boot: store, InstallSlot: "install"}).Handler())
	defer ts.Close()

	for _, path := range []string{"/app/", "/ui/", "/app/app.js", "/app/app.css"} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("%s status %d", path, resp.StatusCode)
		}
		text := string(body)
		if strings.Contains(text, "https://") || strings.Contains(text, "cdn.") {
			t.Fatalf("%s references an external asset", path)
		}
		if strings.HasSuffix(path, "/") && (!strings.Contains(text, "Boot &amp; Clients") || !strings.Contains(text, "Discs &amp; Library")) {
			t.Fatalf("%s missing tabs", path)
		}
		if strings.HasSuffix(path, "app.js") && (!strings.Contains(text, "/api/v1/boot/clients") || !strings.Contains(text, "/api/v1/boot/hardware")) {
			t.Fatal("app.js missing boot API calls")
		}
	}

	legacy, err := http.Get(ts.URL + "/legacy")
	if err != nil {
		t.Fatal(err)
	}
	lb, _ := io.ReadAll(legacy.Body)
	legacy.Body.Close()
	if legacy.StatusCode != 200 || !strings.Contains(string(lb), "<HTML>") {
		t.Fatalf("legacy UI status %d", legacy.StatusCode)
	}

	req, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/boot/clients/aabbccddeeff", strings.NewReader(`{"label":"bench","os_family":"winxp","recommended_image":""}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var pinned map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&pinned); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || pinned["mac"] != "aa:bb:cc:dd:ee:ff" || pinned["label"] != "bench" || pinned["os_family"] != "winxp" {
		t.Fatalf("pin response %#v status %d", pinned, resp.StatusCode)
	}

	resp, err = http.Get(ts.URL + "/api/v1/boot/clients")
	if err != nil {
		t.Fatal(err)
	}
	var clients []map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&clients); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(clients) != 1 || clients[0]["mac"] != "aa:bb:cc:dd:ee:ff" || clients[0]["label"] != "bench" {
		t.Fatalf("clients %#v", clients)
	}

	resp, err = http.Get(ts.URL + "/api/v1/boot/hardware")
	if err != nil {
		t.Fatal(err)
	}
	var hw []map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&hw); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(hw) < 51 {
		t.Fatalf("hardware entries %d", len(hw))
	}
	for _, key := range []string{"id", "name", "products", "os_families"} {
		if _, ok := hw[0][key]; !ok {
			t.Fatalf("hardware entry missing %s: %#v", key, hw[0])
		}
	}
}
