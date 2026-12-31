package rawdisc

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func chdFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "chd", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func writeCHDTestFile(t *testing.T, dir, name string, b []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// All fixtures were created with chdman from self-generated data and audio.
func TestCHDv5MAMECodecFixtures(t *testing.T) {
	base := chdFixture(t, "base.iso")
	for _, name := range []string{"dvd-zlib.chd", "dvd-lzma.chd", "dvd-zstd.chd", "dvd-flac.chd", "dvd-huff.chd", "child-dvd.chd"} {
		t.Run(name, func(t *testing.T) {
			want := base
			if name == "child-dvd.chd" {
				want = chdFixture(t, "child.iso")
			}
			d, err := Open(filepath.Join("testdata", "chd", name), 0)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			if d.Sectors() != int64(len(want)/2048) {
				t.Fatalf("sectors=%d", d.Sectors())
			}
			for i := 0; i < len(want)/2048; i++ {
				sec, audio, ok := d.RawSector(int64(i))
				if !ok || audio || !bytes.Equal(sec[16:2064], want[i*2048:(i+1)*2048]) {
					t.Fatalf("DVD sector %d mismatch (ok=%v)", i, ok)
				}
			}
		})
	}

	for _, name := range []string{"cd-cdzl.chd", "cd-cdlz.chd", "cd-cdzs.chd", "cd-cdfl.chd", "child-cd.chd"} {
		t.Run(name, func(t *testing.T) {
			data := chdFixture(t, "data.bin")
			if name == "child-cd.chd" {
				data = chdFixture(t, "data-child.bin")
			}
			audioData := chdFixture(t, "audio.bin")
			d, err := Open(filepath.Join("testdata", "chd", name), 0)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			if len(d.Tracks) != 2 || d.Sectors() != 14 {
				t.Fatalf("tracks=%d sectors=%d", len(d.Tracks), d.Sectors())
			}
			for i := 0; i < 14; i++ {
				want := data
				idx := i
				if i >= 8 {
					want = audioData
					idx = i - 8
				}
				sec, audio, ok := d.RawSector(int64(i))
				if !ok || audio != (i >= 8) || !bytes.Equal(sec, want[idx*rawSector:(idx+1)*rawSector]) {
					t.Fatalf("CD sector %d mismatch (ok=%v audio=%v)", i, ok, audio)
				}
			}
			cr, err := openCHDReader(filepath.Join("testdata", "chd", name))
			if err != nil {
				t.Fatal(err)
			}
			defer cr.Close()
			verifyCHDRawHash(t, cr, filepath.Join("testdata", "chd", name))
		})
	}

	t.Run("cooked-cd", func(t *testing.T) {
		d, err := Open(filepath.Join("testdata", "chd", "cooked-cd.chd"), 0)
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		for i := 0; i < len(base)/2048; i++ {
			sec, _, ok := d.RawSector(int64(i))
			if !ok || !bytes.Equal(sec[16:2064], base[i*2048:(i+1)*2048]) {
				t.Fatalf("cooked CD sector %d mismatch", i)
			}
		}
	})
}

func verifyCHDRawHash(t *testing.T, cr *chdReader, path string) {
	t.Helper()
	h, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha1.New()
	remaining := cr.logicalBytes
	for i := range cr.hunks {
		b, err := cr.readHunk(int64(i))
		if err != nil {
			t.Fatalf("%s hunk %d: %v", filepath.Base(path), i, err)
		}
		n := uint64(len(b))
		if n > remaining {
			n = remaining
		}
		sum.Write(b[:n])
		remaining -= n
	}
	if !bytes.Equal(sum.Sum(nil), h[64:84]) {
		t.Fatalf("%s: decoded data does not match chdman SHA-1", filepath.Base(path))
	}
}

func TestCHDv5ParentDiscovery(t *testing.T) {
	dir := t.TempDir()
	childData := chdFixture(t, "child-dvd.chd")
	child := writeCHDTestFile(t, dir, "child.chd", childData)

	// A file with the original parent's name but different content must not match.
	writeCHDTestFile(t, dir, "dvd-lzma.chd", chdFixture(t, "cooked-cd.chd"))
	if cr, err := openCHDReader(child); err == nil {
		cr.Close()
		t.Fatal("opened child without its parent")
	} else if !strings.Contains(err.Error(), "not found") {
		t.Fatalf("unexpected error: %v", err)
	}
	os.Remove(filepath.Join(dir, "dvd-lzma.chd"))

	parent := writeCHDTestFile(t, dir, "renamed parent.CHD", chdFixture(t, "dvd-lzma.chd"))
	parentData := chdFixture(t, "dvd-lzma.chd")

	// Create a grandchild by changing the references in a copy of the child.
	grandData := append([]byte(nil), childData...)
	copy(grandData[104:124], childData[84:104])
	copy(grandData[84:104], []byte("synthetic-grandchild"))
	grand := writeCHDTestFile(t, dir, "grand.chd", grandData)
	cr, err := openCHDReader(grand)
	if err != nil {
		t.Fatal(err)
	}
	h, err := cr.readHunk(0)
	if err != nil {
		cr.Close()
		t.Fatal(err)
	}
	if !bytes.Equal(h, chdFixture(t, "base.iso")[:4096]) || cr.parent == nil || cr.parent.parent == nil {
		cr.Close()
		t.Fatal("parent chain did not resolve")
	}
	p, pp := cr.parent.f, cr.parent.parent.f
	if err := cr.Close(); err != nil {
		t.Fatal(err)
	}
	for _, f := range []*os.File{p, pp} {
		if _, err := f.Stat(); err == nil {
			t.Fatal("parent file remained open")
		}
	}

	// An uncompressed child refers to its parent wherever the map entry is zero.
	plain := make([]byte, 124+4*4)
	copy(plain, childData[:124])
	clear(plain[16:32])
	binary.BigEndian.PutUint64(plain[40:48], 124)
	binary.BigEndian.PutUint64(plain[48:56], 0)
	copy(plain[84:104], []byte("synthetic-plainchild"))
	plainPath := writeCHDTestFile(t, dir, "plain.chd", plain)
	cr, err = openCHDReader(plainPath)
	if err != nil {
		t.Fatal(err)
	}
	h, err = cr.readHunk(0)
	cr.Close()
	if err != nil || !bytes.Equal(h, chdFixture(t, "base.iso")[:4096]) {
		t.Fatalf("uncompressed child: %v", err)
	}

	cyclic := append([]byte(nil), parentData...)
	copy(cyclic[104:124], childData[84:104])
	if err := os.WriteFile(parent, cyclic, 0o644); err != nil {
		t.Fatal(err)
	}
	if cr, err := openCHDReader(child); err == nil {
		cr.Close()
		t.Fatal("opened a cyclic parent chain")
	} else if !strings.Contains(err.Error(), "cyclic") {
		t.Fatalf("unexpected cycle error: %v", err)
	}
}

func runCHDTestCommand(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
}

func TestCHDv5GeneratedWithCHDMan(t *testing.T) {
	if _, err := exec.LookPath("chdman"); err != nil {
		t.Skip("chdman is not installed; committed synthetic fixtures run separately")
	}
	if _, err := exec.LookPath("genisoimage"); err != nil {
		t.Skip("genisoimage is not installed")
	}
	dir := t.TempDir()
	content := filepath.Join(dir, "content")
	if err := os.Mkdir(content, 0o755); err != nil {
		t.Fatal(err)
	}
	writeCHDTestFile(t, content, "hello.txt", bytes.Repeat([]byte("synthetic CHD test\n"), 200))
	iso := filepath.Join(dir, "generated.iso")
	runCHDTestCommand(t, "genisoimage", "-quiet", "-o", iso, content)
	data, err := os.ReadFile(iso)
	if err != nil {
		t.Fatal(err)
	}

	check := func(t *testing.T, path string, cd bool) {
		t.Helper()
		cr, err := openCHDReader(path)
		if err != nil {
			t.Fatal(err)
		}
		defer cr.Close()
		verifyCHDRawHash(t, cr, path)
		d, err := Open(path, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		for _, sector := range []int{0, 16, 17} {
			sec, _, ok := d.RawSector(int64(sector))
			off := 16
			if !ok || !bytes.Equal(sec[off:off+2048], data[sector*2048:(sector+1)*2048]) {
				t.Fatalf("ISO sector %d mismatch (cd=%v)", sector, cd)
			}
		}
	}

	for _, codec := range []string{"", "zlib", "lzma", "zstd", "flac", "huff"} {
		t.Run("dvd-"+codec, func(t *testing.T) {
			out := filepath.Join(dir, "dvd-"+codec+".chd")
			args := []string{"createdvd", "-f", "-i", iso, "-o", out, "-np", "1"}
			if codec != "" {
				args = append(args, "-c", codec)
			}
			runCHDTestCommand(t, "chdman", args...)
			check(t, out, false)
		})
	}

	audio := chdFixture(t, "audio.bin")
	writeCHDTestFile(t, dir, "audio.bin", audio)
	cue := writeCHDTestFile(t, dir, "audio.cue", []byte("FILE \"audio.bin\" BINARY\n  TRACK 01 AUDIO\n    INDEX 01 00:00:00\n"))
	for _, codec := range []string{"", "cdzl", "cdlz", "cdzs", "cdfl"} {
		t.Run("cd-"+codec, func(t *testing.T) {
			out := filepath.Join(dir, "cd-"+codec+".chd")
			args := []string{"createcd", "-f", "-i", iso, "-o", out, "-np", "1"}
			if codec != "" {
				args = append(args, "-c", codec)
			}
			runCHDTestCommand(t, "chdman", args...)
			check(t, out, true)

			aout := filepath.Join(dir, "audio-"+codec+".chd")
			args = []string{"createcd", "-f", "-i", cue, "-o", aout, "-np", "1"}
			if codec != "" {
				args = append(args, "-c", codec)
			}
			runCHDTestCommand(t, "chdman", args...)
			d, err := Open(aout, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			for i := 0; i < len(audio)/rawSector; i++ {
				sec, isAudio, ok := d.RawSector(int64(i))
				if !ok || !isAudio || !bytes.Equal(sec, audio[i*rawSector:(i+1)*rawSector]) {
					t.Fatalf("audio sector %d mismatch", i)
				}
			}
		})
	}

	changed := append([]byte(nil), data...)
	changed[len(changed)-1] ^= 0xff
	changedPath := writeCHDTestFile(t, dir, "changed.iso", changed)
	for _, kind := range []string{"dvd", "cd"} {
		t.Run("child-"+kind, func(t *testing.T) {
			out := filepath.Join(dir, "child-"+kind+".chd")
			command := "createdvd"
			if kind == "cd" {
				command = "createcd"
			}
			runCHDTestCommand(t, "chdman", command, "-f", "-i", changedPath, "-op", filepath.Join(dir, kind+"-.chd"), "-o", out, "-np", "1")
			check(t, out, kind == "cd")
		})
	}
}
