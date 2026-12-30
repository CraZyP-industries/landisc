package rawdisc

import "sync"

// CD-ROM EDC: CRC-32 with reversed polynomial 0xD8018001 over the sector
// bytes before the EDC field, stored little-endian.
var edcTable = func() (t [256]uint32) {
	for i := range t {
		e := uint32(i)
		for j := 0; j < 8; j++ {
			if e&1 != 0 {
				e = (e >> 1) ^ 0xD8018001
			} else {
				e >>= 1
			}
		}
		t[i] = e
	}
	return t
}()

func EDC(b []byte) uint32 {
	var c uint32
	for _, x := range b {
		c = (c >> 8) ^ edcTable[(c^uint32(x))&0xff]
	}
	return c
}

func le32u(b []byte) uint32 {
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
}

// SectorBad reports whether a stored raw sector has a bad EDC (or a broken
// sync pattern), which is how deliberately unreadable sectors of protected
// discs are stored. Audio sectors have no EDC and are never bad here.
func SectorBad(s []byte, audio bool) bool {
	if audio || len(s) < rawSector {
		return false
	}
	if !syncOK(s[:12]) {
		return true
	}
	switch s[15] {
	case 1: // Mode 1: EDC over bytes 0..2063, stored at 2064
		return EDC(s[:2064]) != le32u(s[2064:2068])
	case 2: // Mode 2
		if s[18]&0x20 != 0 { // Form 2: EDC at 2348 is optional (0 means none)
			stored := le32u(s[2348:2352])
			return stored != 0 && EDC(s[16:2348]) != stored
		}
		// Form 1: EDC over the subheader and user data, stored at 2072
		return EDC(s[16:2072]) != le32u(s[2072:2076])
	}
	return false
}

// scanBad computes the bad-sector map once.
func (d *Disc) scanBad() {
	d.bad = make([]bool, d.cooked)
	for lba := int64(0); lba < d.cooked; lba++ {
		s, audio, ok := d.RawSector(lba)
		if ok && SectorBad(s, audio) {
			d.bad[lba] = true
			d.badCount++
		}
	}
	d.badReady = true
}

var scanMu sync.Mutex

// Bad reports whether cooked LBA lba is stored with a bad EDC.
func (d *Disc) Bad(lba int64) bool {
	scanMu.Lock()
	defer scanMu.Unlock()
	if !d.badReady {
		d.scanBad()
	}
	if lba < 0 || lba >= int64(len(d.bad)) {
		return false
	}
	return d.bad[lba]
}

// BadCount returns how many cooked sectors have a bad EDC.
func (d *Disc) BadCount() int {
	d.Bad(0)
	scanMu.Lock()
	defer scanMu.Unlock()
	return d.badCount
}

// FirstBad returns the first bad cooked LBA in [start, start+n), or -1.
func (d *Disc) FirstBad(start, n int64) int64 {
	for l := start; l < start+n; l++ {
		if d.Bad(l) {
			return l
		}
	}
	return -1
}
