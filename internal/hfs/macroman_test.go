package hfs

import (
	"bytes"
	"testing"
)

func TestClassicMacRomanName(t *testing.T) {
	img := BuildClassicFixture("Vol", []FixtureNode{{Parent: 2, Name: "Caf\x8e", ID: 16, Data: []byte("x")}})
	v, err := Open(bytes.NewReader(img))
	if err != nil {
		t.Fatal(err)
	}
	nodes, err := v.Nodes()
	if err != nil || len(nodes) != 1 || nodes[0].Path != "Café" {
		t.Fatalf("nodes %+v %v", nodes, err)
	}
}
