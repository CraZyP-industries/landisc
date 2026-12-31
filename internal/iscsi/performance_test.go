package iscsi

import (
	"encoding/binary"
	"testing"
)

func perfCDB(dataType byte, start uint32, maxDesc uint16, typ byte) []byte {
	c := make([]byte, 12)
	c[0] = 0xac
	c[1] = dataType
	binary.BigEndian.PutUint32(c[2:6], start)
	binary.BigEndian.PutUint16(c[8:10], maxDesc)
	c[10] = typ
	return c
}

func TestGetPerformanceNominal(t *testing.T) {
	const n = 64
	m := newMMCClient(t, n*2048, 0x5a)
	m.cmd([]byte{0x00, 0, 0, 0, 0, 0}, 0) // clear unit attention

	h, d := m.cmd(perfCDB(0, 0, 1, 0), 24)
	if h[3] != statusGood {
		t.Fatalf("status %x data %x", h[3], d)
	}
	if len(d) != 24 {
		t.Fatalf("length %d: %x", len(d), d)
	}
	if be32(d[0:4]) != 20 || d[4] != 0 {
		t.Fatalf("header %x", d[:8])
	}
	if be32(d[8:12]) != 0 || be32(d[12:16]) != perfCDSpeed || be32(d[16:20]) != n-1 || be32(d[20:24]) != perfCDSpeed {
		t.Fatalf("descriptor %x", d[8:])
	}

	// Maximum Number of Descriptors 0: header only, length unchanged.
	h, d = m.cmd(perfCDB(0, 0, 0, 0), 8)
	if h[3] != statusGood || len(d) != 8 || be32(d[0:4]) != 20 {
		t.Fatalf("header only: status %x data %x", h[3], d)
	}

	// Short expected transfer length truncates the reply.
	h, d = m.cmd(perfCDB(0, 0, 10, 0), 12)
	if h[3] != statusGood || len(d) != 12 {
		t.Fatalf("truncated: status %x len %d", h[3], len(d))
	}

	// Write performance request: header reports the Write bit.
	h, d = m.cmd(perfCDB(0x04, 0, 1, 0), 24)
	if h[3] != statusGood || len(d) != 24 || d[4] != 0x02 {
		t.Fatalf("write: status %x data %x", h[3], d)
	}

	// Entire performance list starting past the end: no descriptors.
	h, d = m.cmd(perfCDB(0x01, n+5, 1, 0), 24)
	if h[3] != statusGood || len(d) != 8 || be32(d[0:4]) != 4 {
		t.Fatalf("past end: status %x data %x", h[3], d)
	}

	// Exceptions only: header with Except set, no descriptors.
	h, d = m.cmd(perfCDB(0x02, 0, 10, 0), 24)
	if h[3] != statusGood || len(d) != 8 || d[4] != 0x01 || be32(d[0:4]) != 4 {
		t.Fatalf("exceptions: status %x data %x", h[3], d)
	}

	// Reserved Except value and unsupported types.
	for _, c := range [][]byte{perfCDB(0x03, 0, 1, 0), perfCDB(0, 0, 1, 1), perfCDB(0, 0, 1, 2), perfCDB(0, 0, 1, 3), perfCDB(0, 0, 1, 4)} {
		h, d = m.cmd(c, 24)
		if k, asc, ascq := checkSense(t, h, d); k != 0x05 || asc != 0x24 || ascq != 0x00 {
			t.Fatalf("cdb %x sense %x/%x/%x", c, k, asc, ascq)
		}
	}

	// The drive keeps working afterwards.
	h, d = m.cmd(read10(0, 1), 2048)
	if h[3] != statusGood || len(d) != 2048 {
		t.Fatalf("read after GET PERFORMANCE: status %x len %d", h[3], len(d))
	}
}

func TestGetPerformanceDVD(t *testing.T) {
	dvd := newMMCClient(t, 500000*2048, 0)
	dvd.cmd([]byte{0x00, 0, 0, 0, 0, 0}, 0)
	h, d := dvd.cmd(perfCDB(0, 0, 1, 0), 24)
	if h[3] != statusGood || len(d) != 24 || be32(d[12:16]) != perfDVDSpeed || be32(d[16:20]) != 499999 {
		t.Fatalf("dvd: status %x data %x", h[3], d)
	}
}
