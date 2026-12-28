package iso9660

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExternalImages(t *testing.T) {
	dir := os.Getenv("LANDISC_EXT_ISO_DIR")
	if dir == "" {
		t.Skip("no external images")
	}
	for _, f := range []string{"plain", "joliet", "rr"} {
		im, err := Open(filepath.Join(dir, f+".iso"))
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		out := t.TempDir()
		n, b, err := im.Extract(out, ExtractOptions{})
		t.Logf("%s format=%s label=%q files=%d bytes=%d err=%v", f, im.Format(), im.Label(), n, b, err)
		filepath.Walk(out, func(p string, i os.FileInfo, err error) error {
			r, _ := filepath.Rel(out, p)
			t.Logf("  %s %d", r, i.Size())
			return nil
		})
		im.Close()
	}
}
