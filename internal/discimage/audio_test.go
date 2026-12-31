package discimage

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/CraZyP-industries/landisc/internal/rawdisc"
)

func TestOpenAudioOnlyImages(t *testing.T) {
	for _, kind := range []string{"cue", "ccd"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			n := 150
			raw := bytes.Repeat([]byte{0x33}, n*2352)
			var path string
			switch kind {
			case "cue":
				os.WriteFile(filepath.Join(dir, "a.bin"), raw, 0o644)
				path = filepath.Join(dir, "a.cue")
				os.WriteFile(path, []byte("FILE \"a.bin\" BINARY\n  TRACK 01 AUDIO\n    INDEX 01 00:00:00\n  TRACK 02 AUDIO\n    INDEX 01 00:01:00\n"), 0o644)
			case "ccd":
				os.WriteFile(filepath.Join(dir, "a.img"), raw, 0o644)
				path = filepath.Join(dir, "a.ccd")
				ccd := "[CloneCD]\nVersion=3\n[Entry 0]\nSession=1\nPoint=0xa2\nADR=0x01\nControl=0x00\nPLBA=150\n" +
					"[Entry 1]\nSession=1\nPoint=0x01\nADR=0x01\nControl=0x00\nPLBA=0\n[TRACK 1]\nMODE=0\n" +
					"[Entry 2]\nSession=1\nPoint=0x02\nADR=0x01\nControl=0x00\nPLBA=75\n[TRACK 2]\nMODE=0\n"
				os.WriteFile(path, []byte(ccd), 0o644)
			}
			im, err := Open(path)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer im.Close()
			if !im.AudioOnly() {
				t.Fatalf("not audio-only: %s", im.Format())
			}
			if _, _, err := im.ExtractPC(t.TempDir(), Options{}); err != nil {
				t.Fatalf("ExtractPC: %v", err)
			}
			iso := filepath.Join(t.TempDir(), "disc.iso")
			if _, err := im.WriteCookedISO(iso); err != nil {
				t.Fatal(err)
			}
			st, _ := os.Stat(iso)
			if st.Size() != int64(n*2048) {
				t.Fatalf("cooked size %d", st.Size())
			}
			d, err := rawdisc.Open(path, int64(n))
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			if len(d.Tracks) != 2 || !d.Tracks[1].Audio || d.Tracks[1].Start != 75 || d.Base() != 0 {
				t.Fatalf("tracks %+v base %d", d.Tracks, d.Base())
			}
			if _, audio, ok := d.RawSector(100); !ok || !audio {
				t.Fatal("sector 100 not audio")
			}
			if format, _, _, err := Probe(path); err != nil {
				t.Fatalf("Probe: %v", err)
			} else {
				fmt.Println(format)
			}
		})
	}
}
