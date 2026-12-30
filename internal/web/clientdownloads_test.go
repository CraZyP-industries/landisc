package web

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CraZyP-industries/landisc/internal/safediscshim"
)

func clientGet(h http.Handler, method, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w
}

func TestClientDownloadsUnavailable(t *testing.T) {
	dir := t.TempDir()
	// A tampered installer must never be offered.
	if err := os.WriteFile(filepath.Join(dir, safediscshim.InstallerName), []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := (&Server{SafeDiscShimDir: dir, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}).Handler()
	w := clientGet(h, "GET", "/clients/")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "not available") || strings.Contains(w.Body.String(), "/clients/safediscshim/") {
		t.Fatalf("page: %d %s", w.Code, w.Body.String())
	}
	for _, f := range clientFiles {
		if w := clientGet(h, "GET", "/clients/safediscshim/"+f.name); w.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: status %d", f.name, w.Code)
		}
	}
	if w := clientGet(h, "GET", "/clients"); w.Code != http.StatusMovedPermanently {
		t.Errorf("redirect: %d", w.Code)
	}
	if w := clientGet(h, "GET", "/clients/safediscshim/unknown"); w.Code != http.StatusNotFound {
		t.Errorf("unknown file: %d", w.Code)
	}
	if w := clientGet(h, "POST", "/clients/"); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", w.Code)
	}
}

// Set LANDISC_TEST_SAFEDISCSHIM_DIR to a fetched bundle to test the real files.
func TestClientDownloadsRealBundle(t *testing.T) {
	src := os.Getenv("LANDISC_TEST_SAFEDISCSHIM_DIR")
	if src == "" {
		t.Skip("LANDISC_TEST_SAFEDISCSHIM_DIR is not set")
	}
	bundle, err := safediscshim.Load(src)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, data := range bundle {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	h := (&Server{SafeDiscShimDir: dir, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}).Handler()
	page := clientGet(h, "GET", "/clients/")
	for _, f := range clientFiles {
		path := "/clients/safediscshim/" + f.name
		if !strings.Contains(page.Body.String(), path) {
			t.Errorf("page does not link to %s", path)
		}
		w := clientGet(h, "GET", path)
		if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), bundle[f.name]) {
			t.Errorf("%s: status %d or different content", path, w.Code)
		}
	}
	if err := os.Remove(filepath.Join(dir, safediscshim.SourceName)); err != nil {
		t.Fatal(err)
	}
	if w := clientGet(h, "GET", "/clients/safediscshim/"+safediscshim.InstallerName); w.Code != http.StatusServiceUnavailable {
		t.Errorf("installer served without source: %d", w.Code)
	}
}
