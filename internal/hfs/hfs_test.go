package hfs

import (
	"bytes"
	"encoding/binary"
	"github.com/CraZyP-industries/landisc/internal/hfs/hfstest"
	"testing"
)

func sampleNodes() []hfstest.FixtureNode {
	var app [32]byte
	copy(app[0:], "APPLsyst")
	app[8] = 0x20 // kHasBundle
	var doc [32]byte
	copy(doc[0:], "TEXTttxt")
	var dir [32]byte
	dir[8] = 0x04
	return []hfstest.FixtureNode{
		{Parent: 2, Name: "My App", ID: 16, Data: []byte("data fork of app"), Rsrc: []byte("RESOURCE-FORK-BYTES"), Finder: app},
		{Parent: 2, Name: "Docs", ID: 17, Dir: true, Finder: dir},
		{Parent: 17, Name: "Read/Me", ID: 18, Data: []byte("hello mac"), Finder: doc},
		{Parent: 17, Name: "Cafe", ID: 19, Data: []byte("macroman")},
	}
}

func checkNodes(t *testing.T, v *Volume) {
	t.Helper()
	nodes, err := v.Nodes()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Node{}
	for _, n := range nodes {
		got[n.Path] = n
	}
	for _, p := range []string{"My App", "Docs", "Docs/Read:Me", "Docs/Cafe"} {
		if _, ok := got[p]; !ok {
			t.Errorf("missing %q; have %v", p, keys(got))
		}
	}
	app := got["My App"]
	d, _ := v.ReadData(&app)
	r, err := v.ReadResource(&app)
	if err != nil || string(d) != "data fork of app" || string(r) != "RESOURCE-FORK-BYTES" {
		t.Errorf("app forks: %q %q %v", d, r, err)
	}
	if typ, cr := app.TypeCreator(); typ != "APPL" || cr != "syst" || app.Finder[8] != 0x20 {
		t.Errorf("finder info %q %q %x", typ, cr, app.Finder)
	}
	rm := got["Docs/Read:Me"]
	d, _ = v.ReadData(&rm)
	if string(d) != "hello mac" || rm.RsrcSize != 0 {
		t.Errorf("readme %q rsrc %d", d, rm.RsrcSize)
	}
	if !got["Docs"].IsDir {
		t.Error("Docs not dir")
	}
}

func keys(m map[string]Node) []string {
	var k []string
	for s := range m {
		k = append(k, s)
	}
	return k
}

func TestClassicHFS(t *testing.T) {
	img := hfstest.BuildClassicFixture("Mac Vol", sampleNodes())
	v, err := Open(bytes.NewReader(img))
	if err != nil {
		t.Fatal(err)
	}
	if v.Format() != "hfs" || v.Label() != "Mac Vol" {
		t.Fatalf("format %s label %q", v.Format(), v.Label())
	}
	checkNodes(t, v)
}

func TestHFSPlus(t *testing.T) {
	for _, sig := range []string{"H+", "HX"} {
		img := hfstest.BuildPlusFixture("Plus Vol", sampleNodes(), sig)
		v, err := Open(bytes.NewReader(img))
		if err != nil {
			t.Fatalf("%s: %v", sig, err)
		}
		if v.Label() != "Plus Vol" {
			t.Errorf("label %q", v.Label())
		}
		checkNodes(t, v)
	}
}

func TestApplePartitionMap(t *testing.T) {
	hfs := hfstest.BuildClassicFixture("APM Vol", sampleNodes())
	const bs = 512
	start := 64 // blocks
	img := make([]byte, start*bs+len(hfs))
	copy(img[0:], "ER")
	binary.BigEndian.PutUint16(img[2:], bs)
	e := img[bs:]
	copy(e[0:], "PM")
	binary.BigEndian.PutUint32(e[4:], 2)
	binary.BigEndian.PutUint32(e[8:], uint32(start))
	copy(e[48:], "Apple_HFS")
	copy(img[start*bs:], hfs)
	v, err := Open(bytes.NewReader(img))
	if err != nil {
		t.Fatal(err)
	}
	if v.Label() != "APM Vol" {
		t.Fatalf("label %q", v.Label())
	}
	checkNodes(t, v)
}

func TestNotHFS(t *testing.T) {
	if Detect(bytes.NewReader(make([]byte, 4096))) {
		t.Fatal("zero image detected as HFS")
	}
}
