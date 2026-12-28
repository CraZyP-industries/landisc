package dmg

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mish(base uint64, runs []chunk) []byte {
	b := make([]byte, 204+40*len(runs))
	copy(b[0:4], "mish")
	binary.BigEndian.PutUint32(b[4:8], 1)
	binary.BigEndian.PutUint64(b[8:16], base)
	binary.BigEndian.PutUint32(b[200:204], uint32(len(runs)))
	for i, r := range runs {
		o := 204 + i*40
		binary.BigEndian.PutUint32(b[o:], r.typ)
		binary.BigEndian.PutUint64(b[o+8:], r.sector)
		binary.BigEndian.PutUint64(b[o+16:], r.sectors)
		binary.BigEndian.PutUint64(b[o+24:], uint64(r.dataOff))
		binary.BigEndian.PutUint64(b[o+32:], uint64(r.dataLen))
	}
	return b
}

func writeUDIF(t *testing.T, path string, payload, table []byte) {
	t.Helper()
	b64 := base64.StdEncoding.EncodeToString(table)
	xml := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>resource-fork</key><dict><key>blkx</key><array><dict><key>Data</key><data>` + b64 + `</data></dict></array></dict></dict></plist>`
	koly := make([]byte, 512)
	copy(koly[0:4], "koly")
	binary.BigEndian.PutUint32(koly[4:8], 4)
	binary.BigEndian.PutUint32(koly[8:12], 512)
	binary.BigEndian.PutUint64(koly[24:32], 0)
	binary.BigEndian.PutUint64(koly[32:40], uint64(len(payload)))
	binary.BigEndian.PutUint64(koly[216:224], uint64(len(payload)))
	binary.BigEndian.PutUint64(koly[224:232], uint64(len(xml)))
	var out bytes.Buffer
	out.Write(payload)
	out.WriteString(xml)
	out.Write(koly)
	if err := os.WriteFile(path, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestUDZORoundTrip(t *testing.T) {
	plain := bytes.Repeat([]byte("LAN DISC DMG SECTOR\n"), 64)
	// pad to whole sectors
	if n := len(plain) % 512; n != 0 {
		plain = append(plain, make([]byte, 512-n)...)
	}
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	w.Write(plain)
	w.Close()
	runs := []chunk{
		{typ: blockZlib, sector: 0, sectors: uint64(len(plain) / 512), dataOff: 0, dataLen: int64(z.Len())},
		{typ: blockLast, sector: uint64(len(plain) / 512)},
	}
	p := filepath.Join(t.TempDir(), "t.dmg")
	writeUDIF(t, p, z.Bytes(), mish(0, runs))
	if !IsDMG(p) {
		t.Fatal("expected UDIF")
	}
	r, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	got := make([]byte, len(plain))
	if _, err := r.ReadAt(got, 0); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatal("decoded bytes differ")
	}
}

func TestUnsupportedCodec(t *testing.T) {
	runs := []chunk{{typ: blockLZFSE, sector: 0, sectors: 1, dataOff: 0, dataLen: 1}, {typ: blockLast, sector: 1}}
	p := filepath.Join(t.TempDir(), "lzfse.dmg")
	writeUDIF(t, p, []byte{0}, mish(0, runs))
	r, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	buf := make([]byte, 512)
	_, err = r.ReadAt(buf, 0)
	if err == nil || !strings.Contains(err.Error(), "LZFSE") {
		t.Fatalf("err = %v", err)
	}
}
