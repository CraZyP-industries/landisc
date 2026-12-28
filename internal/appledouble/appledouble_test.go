package appledouble

import (
	"bytes"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestEncodeLayout(t *testing.T) {
	var fi [32]byte
	copy(fi[:], "TEXTttxt")
	fi[8] = 0x20 // bundle bit high byte? flags are at offset 8
	b := Encode(fi, []byte("rsrc"))
	if got := hex.EncodeToString(b[:26]); got != "00051607000200004d6163204f53205800000000000000000002" {
		// filler is "Mac OS X" (8 bytes) + 8 zero bytes
		t.Fatalf("header %s", got)
	}
	if len(b) != 26+24+32+4 {
		t.Fatalf("length %d", len(b))
	}
	f, r, err := Parse(b)
	if err != nil || f != fi || string(r) != "rsrc" {
		t.Fatalf("round trip: %v %x %q", err, f, r)
	}
	// no resource fork: one entry
	b = Encode(fi, nil)
	if len(b) != 26+12+32 {
		t.Fatalf("single entry length %d", len(b))
	}
}

func TestWriteSidecar(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "App")
	os.WriteFile(p, []byte("data"), 0o644)
	var fi [32]byte
	fi[0] = 'A'
	if err := WriteSidecar(p, fi, []byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "._App"))
	if err != nil {
		t.Fatal(err)
	}
	_, r, err := Parse(b)
	if err != nil || !bytes.Equal(r, []byte{1, 2, 3}) {
		t.Fatalf("sidecar %v %v", r, err)
	}
}
