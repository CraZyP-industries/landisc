package iso9660

import (
	"os"
	"path/filepath"
	"testing"
)

func TestVolumeLabelTrimsNULPadding(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "nul.iso")
	if err := BuildISO(p, []BuildFile{{Path: "README.TXT", Data: []byte("iso root")}}, BuildOptions{Label: "REALISO", Joliet: true}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	// hdiutil pads the volume identifier with NULs instead of spaces.
	for lba := 16; lba < 20; lba++ {
		off := lba * 2048
		if string(b[off+1:off+6]) != "CD001" {
			continue
		}
		for i := 40; i < 72; i++ {
			if b[off+i] == ' ' {
				b[off+i] = 0
			}
		}
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	im, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if im.Label() != "REALISO" {
		t.Fatalf("label %q", im.Label())
	}
}
