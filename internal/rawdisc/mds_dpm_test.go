package rawdisc

import (
	"encoding/binary"
	"testing"
)

func TestParseMDSDPM(t *testing.T) {
	// Build a minimal buffer with a valid DPM block at offset 0x100.
	buf := make([]byte, 0x200)
	dpmOff := 0x100
	binary.LittleEndian.PutUint32(buf[dpmOff:], 1)    // 1 DPM block
	binary.LittleEndian.PutUint32(buf[dpmOff+4:], 8)  // relative offset = 8
	blk := dpmOff + 8
	binary.LittleEndian.PutUint32(buf[blk:], 100)     // start sector = 100
	binary.LittleEndian.PutUint32(buf[blk+4:], 500)   // resolution = 500 sectors
	binary.LittleEndian.PutUint32(buf[blk+8:], 3)     // 3 entries
	binary.LittleEndian.PutUint32(buf[blk+12:], 1234)
	binary.LittleEndian.PutUint32(buf[blk+16:], 0xffffffff) // unmeasured
	binary.LittleEndian.PutUint32(buf[blk+20:], 5678)

	dpm := parseMDSDPM(buf, dpmOff)
	if dpm == nil {
		t.Fatalf("expected non-nil DPM")
	}
	d := &Disc{dpm: dpm}
	if !d.HasDPM() {
		t.Fatalf("HasDPM=false")
	}
	if v, ok := d.DPMValue(100); !ok || v != 1234 {
		t.Fatalf("LBA 100: got %d, %v", v, ok)
	}
	if _, ok := d.DPMValue(600); ok {
		t.Fatalf("LBA 600 should be unmeasured (0xffffffff)")
	}
	if v, ok := d.DPMValue(1100); !ok || v != 5678 {
		t.Fatalf("LBA 1100: got %d, %v", v, ok)
	}
	if _, ok := d.DPMValue(50); ok {
		t.Fatalf("LBA 50 before Start should return false")
	}
}
