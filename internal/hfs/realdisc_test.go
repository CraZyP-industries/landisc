package hfs

import (
	"encoding/binary"
	"io"
	"testing"

	"github.com/CraZyP-industries/landisc/internal/hfs/hfstest"
)

type sliceReader []byte

func (s sliceReader) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= int64(len(s)) {
		return 0, io.EOF
	}
	n := copy(p, s[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func TestPrivateHFSDirectoriesHidden(t *testing.T) {
	nodes := []hfstest.FixtureNode{
		{Parent: 2, Name: "Docs", ID: 16, Dir: true},
		{Parent: 16, Name: "Notes.txt", ID: 17, Data: []byte("nested doc\n")},
		{Parent: 2, Name: "ReadMe.txt", ID: 18, Data: []byte("hello\n")},
		{Parent: 2, Name: ".HFS+ Private Directory Data\r", ID: 19, Dir: true},
		{Parent: 19, Name: "hidden-child", ID: 20, Data: []byte("nope")},
		{Parent: 2, Name: "HFS+ Private Data", ID: 21, Dir: true},
	}
	img := hfstest.BuildPlusFixture("RealPlus", nodes, "H+")
	v, err := Open(sliceReader(img))
	if err != nil {
		t.Fatal(err)
	}
	got, err := v.Nodes()
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, n := range got {
		paths = append(paths, n.Path)
		if privateHFSName(n.Path) || n.Path == "hidden-child" {
			t.Errorf("private metadata leaked: %q", n.Path)
		}
	}
	if len(paths) != 3 {
		t.Fatalf("paths = %v, want Docs, Docs/Notes.txt and ReadMe.txt", paths)
	}
}

func TestGPTWrappedHFSPlus(t *testing.T) {
	vol := hfstest.BuildPlusFixture("RealPlus", []hfstest.FixtureNode{
		{Parent: 2, Name: "ReadMe.txt", ID: 16, Data: []byte("hello\n")},
	}, "H+")
	const startLBA = 40
	disk := make([]byte, startLBA*512+len(vol)+512)
	copy(disk[startLBA*512:], vol)
	copy(disk[512:], "EFI PART")
	binary.LittleEndian.PutUint64(disk[512+72:], 2)
	binary.LittleEndian.PutUint32(disk[512+80:], 4)
	binary.LittleEndian.PutUint32(disk[512+84:], 128)
	ent := disk[2*512:]
	ent[0] = 1
	binary.LittleEndian.PutUint64(ent[32:], startLBA)
	v, err := Open(sliceReader(disk))
	if err != nil {
		t.Fatal(err)
	}
	if v.Label() != "RealPlus" || v.Format() != "hfs+" {
		t.Fatalf("label %q format %q", v.Label(), v.Format())
	}
	nodes, err := v.Nodes()
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 || nodes[0].Path != "ReadMe.txt" {
		t.Fatalf("nodes %+v", nodes)
	}
}
