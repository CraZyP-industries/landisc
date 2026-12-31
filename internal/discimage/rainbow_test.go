package discimage

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestRainbowBooksAudioWAVCDA_HTOA_AndRIFFCDXA(t *testing.T) {
	dir := t.TempDir()

	// Red Book CD-DA with HTOA (Track 1 INDEX 00 at 00:00:00, INDEX 01 at 00:01:00) + Track 2 at 00:02:00.
	// Total 225 sectors (3 seconds at 75 sectors/sec).
	raw := make([]byte, 225*2352)
	for i := 0; i < 75; i++ {
		raw[i*2352] = 0x11 // HTOA pattern
	}
	for i := 75; i < 150; i++ {
		raw[i*2352] = 0x22 // Track 1 pattern
	}
	for i := 150; i < 225; i++ {
		raw[i*2352] = 0x33 // Track 2 pattern
	}
	if err := os.WriteFile(filepath.Join(dir, "album.bin"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	cue := "FILE \"album.bin\" BINARY\n" +
		"  TRACK 01 AUDIO\n" +
		"    INDEX 00 00:00:00\n" +
		"    INDEX 01 00:01:00\n" +
		"  TRACK 02 AUDIO\n" +
		"    INDEX 01 00:02:00\n"
	cuePath := filepath.Join(dir, "album.cue")
	if err := os.WriteFile(cuePath, []byte(cue), 0o644); err != nil {
		t.Fatal(err)
	}

	im, err := Open(cuePath)
	if err != nil {
		t.Fatalf("Open audio CUE: %v", err)
	}
	defer im.Close()

	outDir := t.TempDir()
	files, written, err := im.ExtractPC(outDir, Options{})
	if err != nil {
		t.Fatalf("ExtractPC: %v", err)
	}
	// Expect Track00_HTOA.wav + Track01.wav + Track01.cda + Track02.wav + Track02.cda = 5 files
	if files != 5 || written == 0 {
		t.Fatalf("files=%d written=%d, want 5 files", files, written)
	}

	// Verify Track00_HTOA.wav header & payload
	htoa, err := os.ReadFile(filepath.Join(outDir, "Track00_HTOA.wav"))
	if err != nil {
		t.Fatalf("missing Track00_HTOA.wav: %v", err)
	}
	if string(htoa[0:4]) != "RIFF" || string(htoa[8:12]) != "WAVE" || len(htoa) != 44+75*2352 || htoa[44] != 0x11 {
		t.Fatalf("invalid HTOA WAV len=%d first=%x", len(htoa), htoa[44])
	}

	// Verify Track01.cda Windows RIFF CDDA shortcut
	cda, err := os.ReadFile(filepath.Join(outDir, "Track01.cda"))
	if err != nil {
		t.Fatalf("missing Track01.cda: %v", err)
	}
	if len(cda) != 44 || string(cda[0:4]) != "RIFF" || string(cda[8:12]) != "CDDA" || binary.LittleEndian.Uint16(cda[22:24]) != 1 {
		t.Fatalf("invalid Track01.cda: %x", cda)
	}

	// Verify White Book VCD/SVCD Mode 2 Form 2 RIFF CDXA wrapper
	var xa bytes.Buffer
	s1 := bytes.Repeat([]byte{0xab}, cdxaForm2Bytes)
	s2 := bytes.Repeat([]byte{0xcd}, cdxaForm2Bytes)
	n, err := WriteRIFFCDXA(&xa, [][]byte{s1, s2})
	if err != nil {
		t.Fatalf("WriteRIFFCDXA: %v", err)
	}
	b := xa.Bytes()
	if n != int64(44+2*cdxaForm2Bytes) || string(b[0:4]) != "RIFF" || string(b[8:12]) != "CDXA" || b[44] != 0xab || b[44+cdxaForm2Bytes] != 0xcd {
		t.Fatalf("invalid RIFF CDXA len=%d", len(b))
	}
}
