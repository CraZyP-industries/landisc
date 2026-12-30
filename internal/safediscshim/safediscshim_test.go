package safediscshim

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestFetchAndLoad(t *testing.T) {
	good := map[string][]byte{
		"/installer": []byte("installer"),
		"/source":    []byte("source"),
	}
	for _, tc := range []struct {
		name    string
		mode    string
		wantErr string
	}{
		{"success", "", ""},
		{"unavailable", "unavailable", "could not download SafeDiscShim"},
		{"installer hash mismatch", "installer", "SHA-256 mismatch"},
		{"source hash mismatch", "source", "SHA-256 mismatch"},
		{"oversized", "oversized", "larger than expected"},
		{"network error", "network", "could not download SafeDiscShim"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				switch {
				case tc.mode == "unavailable":
					http.Error(w, "unavailable", http.StatusServiceUnavailable)
				case tc.mode == "installer" && r.URL.Path == "/installer",
					tc.mode == "source" && r.URL.Path == "/source":
					w.Write([]byte("tampered"))
				case tc.mode == "oversized":
					w.Write(bytes.Repeat([]byte("x"), 100))
				default:
					w.Write(good[r.URL.Path])
				}
			}))
			defer ts.Close()
			list := []asset{
				{InstallerName, ts.URL + "/installer", digest(good["/installer"]), 64},
				{SourceName, ts.URL + "/source", digest(good["/source"]), 64},
			}
			if tc.mode == "network" {
				ts.Close()
			}
			dir := filepath.Join(t.TempDir(), "bundle")
			err := fetch(context.Background(), dir, list, ts.Client(), 1)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want %q", err, tc.wantErr)
				}
				if _, err := os.Stat(filepath.Join(dir, InstallerName)); !os.IsNotExist(err) {
					t.Fatalf("installer saved after failure: %v", err)
				}
				if _, err := load(dir, list); err == nil {
					t.Fatal("failed bundle was loadable")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			bundle, err := load(dir, list)
			if err != nil {
				t.Fatal(err)
			}
			if len(bundle) != 4 || !bytes.Equal(bundle[InstallerName], good["/installer"]) {
				t.Fatalf("unexpected bundle with %d files", len(bundle))
			}
			before := calls.Load()
			if err := fetch(context.Background(), dir, list, ts.Client(), 1); err != nil {
				t.Fatal(err)
			}
			if calls.Load() != before {
				t.Fatal("existing verified bundle was downloaded again")
			}
			for _, name := range []string{SourceName, LicenseName, NoticeName, InstallerName} {
				p := filepath.Join(dir, name)
				if err := os.Rename(p, p+".saved"); err != nil {
					t.Fatal(err)
				}
				if _, err := load(dir, list); err == nil {
					t.Fatalf("bundle without %s was loadable", name)
				}
				if err := os.WriteFile(p, []byte("changed"), 0o644); err != nil {
					t.Fatal(err)
				}
				if _, err := load(dir, list); err == nil {
					t.Fatalf("bundle with changed %s was loadable", name)
				}
				if err := os.Rename(p+".saved", p); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestClientPinsMatch(t *testing.T) {
	b, err := os.ReadFile("../../clients/win32/safedisc_core.h")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{InstallerName, InstallerSHA, "/clients/safediscshim/", "2448502"} {
		if !bytes.Contains(b, []byte(want)) {
			t.Errorf("Windows client pin does not contain %q", want)
		}
	}
	if !bytes.Contains(License, []byte("Copyright © 2024 RibShark")) ||
		!bytes.Contains(License, []byte("Additional permission under GNU GPL version 3 section 7")) {
		t.Error("upstream license is missing its copyright or additional permission")
	}
}
