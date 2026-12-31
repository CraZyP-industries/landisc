package udf

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"
)

const testSector = 2048

// sparseReaderAt maps individual 2048-byte sectors at arbitrary 64-bit LBAs
// so tests can exercise >4 GiB, 25 GB, 50 GB, and 100 GB UDF images in memory.
type sparseReaderAt struct {
	totalSectors int64
	sectors      map[int64][]byte
}

func newSparseUDF(totalSectors int64) *sparseReaderAt {
	return &sparseReaderAt{
		totalSectors: totalSectors,
		sectors:      map[int64][]byte{},
	}
}

func (s *sparseReaderAt) put(lba int64, data []byte) {
	sec := make([]byte, testSector)
	copy(sec, data)
	s.sectors[lba] = sec
}

func (s *sparseReaderAt) ReadAt(p []byte, off int64) (int, error) {
	totalBytes := s.totalSectors * testSector
	if off < 0 || off >= totalBytes {
		return 0, io.EOF
	}
	done := 0
	for done < len(p) {
		pos := off + int64(done)
		if pos >= totalBytes {
			return done, io.EOF
		}
		lba := pos / testSector
		in := int(pos % testSector)
		n := min(len(p)-done, testSector-in)
		if sec, ok := s.sectors[lba]; ok {
			copy(p[done:done+n], sec[in:in+n])
		} else {
			clear(p[done : done+n])
		}
		done += n
	}
	return done, nil
}

func writeTag(buf []byte, tagID uint16, loc uint32) {
	binary.LittleEndian.PutUint16(buf[0:], tagID)
	binary.LittleEndian.PutUint16(buf[2:], 3) // descriptor version
	binary.LittleEndian.PutUint32(buf[12:], loc)
	var sum byte
	for i := 0; i < 16; i++ {
		if i != 4 {
			sum += buf[i]
		}
	}
	buf[4] = sum
}

func putDString(dst []byte, s string) {
	if len(s) == 0 || len(dst) < 2 {
		return
	}
	dst[0] = 8 // 8-bit CS0
	n := copy(dst[1:len(dst)-1], s)
	dst[len(dst)-1] = byte(n + 1)
}

func putLongAD(dst []byte, length, lbn uint32, part uint16) {
	binary.LittleEndian.PutUint32(dst[0:], length)
	binary.LittleEndian.PutUint32(dst[4:], lbn)
	binary.LittleEndian.PutUint16(dst[8:], part)
}

func putShortAD(dst []byte, length, pos uint32) {
	binary.LittleEndian.PutUint32(dst[0:], length)
	binary.LittleEndian.PutUint32(dst[4:], pos)
}

func makeVRS(id string) []byte {
	sec := make([]byte, testSector)
	sec[0] = 0
	copy(sec[1:6], id)
	sec[6] = 1
	return sec
}

func makeFE(tagID uint16, loc uint32, fileType byte, infoLen uint64, icbFlags uint16, ad []byte) []byte {
	sec := make([]byte, testSector)
	writeTag(sec, tagID, loc)
	// ICB Tag at offset 16 (20 bytes)
	sec[16+11] = fileType // 4 = dir, 5 = file, 250 = metadata file, 251 = metadata mirror
	binary.LittleEndian.PutUint16(sec[16+18:], icbFlags)
	if tagID == 266 {
		// Extended File Entry (tag 266)
		binary.LittleEndian.PutUint64(sec[56:], infoLen)
		binary.LittleEndian.PutUint32(sec[212:], uint32(len(ad)))
		copy(sec[216:], ad)
	} else {
		// Standard File Entry (tag 261)
		binary.LittleEndian.PutUint64(sec[56:], infoLen)
		binary.LittleEndian.PutUint32(sec[172:], uint32(len(ad)))
		copy(sec[176:], ad)
	}
	return sec
}

func appendFID(dst []byte, name string, lbn uint32, part uint16, chars byte) []byte {
	identLen := 0
	if name != "" {
		identLen = 1 + len(name)
	}
	recLen := (38 + identLen + 3) &^ 3
	rec := make([]byte, recLen)
	writeTag(rec, 0x101, 0)
	binary.LittleEndian.PutUint16(rec[16:], 1)
	rec[18] = chars
	rec[19] = byte(identLen)
	putLongAD(rec[20:], testSector, lbn, part)
	if identLen > 0 {
		rec[38] = 8
		copy(rec[39:], name)
	}
	return append(dst, rec...)
}

// buildSyntheticUDF creates a synthetic UDF volume supporting either:
//   - Physical Type 1 only (UDF 1.02 / 2.01, Tag 261 File Entry)
//   - Physical Type 1 + Metadata Type 2 (UDF 2.50 / 2.60, Tag 266 Extended File Entry)
// If mirrorOnly is true, the primary metadata file LBN is 0xFFFFFFFF so the reader
// must fall back to the Metadata Mirror File.
func buildSyntheticUDF(rev uint16, label, dirName, fileName string, payload []byte, useMeta, mirrorOnly bool, totalSectors, partStart, fileLBN int64) *sparseReaderAt {
	img := newSparseUDF(totalSectors)

	// Volume Recognition Sequence at sectors 16..18
	img.put(16, makeVRS("BEA01"))
	if rev >= 0x0200 {
		img.put(17, makeVRS("NSR03"))
	} else {
		img.put(17, makeVRS("NSR02"))
	}
	img.put(18, makeVRS("TEA01"))

	// AVDP at sector 256 pointing to Main VDS at sector 32 (4 sectors)
	avdp := make([]byte, testSector)
	writeTag(avdp, 2, 256)
	binary.LittleEndian.PutUint32(avdp[16:], 4*testSector)
	binary.LittleEndian.PutUint32(avdp[20:], 32)
	img.put(256, avdp)

	// PVD at sector 32
	pvd := make([]byte, testSector)
	writeTag(pvd, 1, 32)
	putDString(pvd[24:56], label)
	img.put(32, pvd)

	// Partition Descriptor at sector 33
	partLen := uint32(totalSectors - partStart)
	pd := make([]byte, testSector)
	writeTag(pd, 5, 33)
	binary.LittleEndian.PutUint16(pd[22:], 0) // partition number 0
	binary.LittleEndian.PutUint32(pd[188:], uint32(partStart))
	binary.LittleEndian.PutUint32(pd[192:], partLen)
	img.put(33, pd)

	// LVD at sector 34
	lvd := make([]byte, testSector)
	writeTag(lvd, 6, 34)
	putDString(lvd[84:212], label)
	binary.LittleEndian.PutUint32(lvd[212:], testSector) // logical block size
	copy(lvd[217:], "*OSTA UDF Compliant")
	binary.LittleEndian.PutUint16(lvd[240:], rev)

	// Partition maps
	type1 := make([]byte, 6)
	type1[0] = 1
	type1[1] = 6
	binary.LittleEndian.PutUint16(type1[2:], 1) // volSeq
	binary.LittleEndian.PutUint16(type1[4:], 0) // partNum 0

	var pmaps []byte
	var mapCount uint32
	fsdPart := uint16(0)
	if useMeta {
		meta := make([]byte, 64)
		meta[0] = 2
		meta[1] = 64
		copy(meta[5:], "*UDF Metadata Partition")
		binary.LittleEndian.PutUint16(meta[36:], 1) // volSeq
		binary.LittleEndian.PutUint16(meta[38:], 0) // physical partNum 0
		if mirrorOnly {
			binary.LittleEndian.PutUint32(meta[40:], 0xFFFFFFFF) // primary not recorded
			binary.LittleEndian.PutUint32(meta[44:], 2)          // mirror FE at phys LBN 2
		} else {
			binary.LittleEndian.PutUint32(meta[40:], 1) // primary FE at phys LBN 1
			binary.LittleEndian.PutUint32(meta[44:], 2) // mirror FE at phys LBN 2
		}
		binary.LittleEndian.PutUint32(meta[48:], 0xFFFFFFFF) // bitmap
		binary.LittleEndian.PutUint32(meta[52:], 32)
		binary.LittleEndian.PutUint16(meta[56:], 1)
		pmaps = append(type1, meta...)
		mapCount = 2
		fsdPart = 1 // Metadata partition ref = 1
	} else {
		pmaps = type1
		mapCount = 1
	}

	// Logical Volume Contents Use (FSD LongAD) at offset 248
	putLongAD(lvd[248:], testSector, 0, fsdPart)
	binary.LittleEndian.PutUint32(lvd[264:], uint32(len(pmaps)))
	binary.LittleEndian.PutUint32(lvd[268:], mapCount)
	copy(lvd[440:], pmaps)
	img.put(34, lvd)

	// Terminating Descriptor at sector 35
	td := make([]byte, testSector)
	writeTag(td, 8, 35)
	img.put(35, td)

	// Now populate partition blocks.
	// If useMeta, metadata partition runs are stored at physical LBN 10..15 (6 blocks).
	metaBasePhys := int64(0)
	feTag := uint16(261)
	if useMeta {
		metaBasePhys = 10
		feTag = 266
		metaAD := make([]byte, 8)
		putShortAD(metaAD, 6*testSector, uint32(metaBasePhys))
		if !mirrorOnly {
			img.put(partStart+1, makeFE(266, 1, 250, 6*testSector, 0, metaAD))
		}
		img.put(partStart+2, makeFE(266, 2, 251, 6*testSector, 0, metaAD))
	}

	putMeta := func(lbn int64, sec []byte) {
		img.put(partStart+metaBasePhys+lbn, sec)
	}

	// Metadata LBN 0: File Set Descriptor (tag 256) pointing to Root ICB at meta LBN 1
	fsd := make([]byte, testSector)
	writeTag(fsd, 256, 0)
	putLongAD(fsd[400:], testSector, 1, fsdPart)
	putMeta(0, fsd)

	// Metadata LBN 1: Root Directory FE -> dir data at meta LBN 2
	rootDirData := appendFID(nil, "", 1, fsdPart, 0x0A) // parent
	rootDirData = appendFID(rootDirData, dirName, 3, fsdPart, 0x02)
	rootAD := make([]byte, 16)
	putLongAD(rootAD, uint32(len(rootDirData)), 2, fsdPart)
	putMeta(1, makeFE(feTag, 1, 4, uint64(len(rootDirData)), 1, rootAD)) // icbFlags=1 (LongAD)
	putMeta(2, rootDirData)

	// Metadata LBN 3: Subdir FE -> dir data at meta LBN 4
	subDirData := appendFID(nil, "", 1, fsdPart, 0x0A)
	subDirData = appendFID(subDirData, fileName, 5, fsdPart, 0x00)
	subAD := make([]byte, 16)
	putLongAD(subAD, uint32(len(subDirData)), 4, fsdPart)
	putMeta(3, makeFE(feTag, 3, 4, uint64(len(subDirData)), 1, subAD))
	putMeta(4, subDirData)

	// Metadata LBN 5: File FE -> payload stored in Physical partition (ref 0) at fileLBN!
	fileAD := make([]byte, 16)
	putLongAD(fileAD, uint32(len(payload)), uint32(fileLBN), 0)
	putMeta(5, makeFE(feTag, 5, 5, uint64(len(payload)), 1, fileAD))

	// Payload data at physical partition offset partStart + fileLBN
	img.put(partStart+fileLBN, payload)

	return img
}

func TestUDFVersionsAndMetadataPartition(t *testing.T) {
	cases := []struct {
		name       string
		rev        uint16
		wantFmt    string
		dir        string
		file       string
		wantHint   string
		useMeta    bool
		mirrorOnly bool
	}{
		{"udf-1.02-dvd", 0x0102, "udf-1.02", "VIDEO_TS", "VIDEO_TS.IFO", "dvd", false, false},
		{"udf-2.01-dvd", 0x0201, "udf-2.01", "VIDEO_TS", "VTS_01_0.IFO", "dvd", false, false},
		{"udf-2.50-bd", 0x0250, "udf-2.50", "BDMV", "index.bdmv", "bd", true, false},
		{"udf-2.60-bd-mirror", 0x0260, "udf-2.60", "BDMV", "MovieObject.bdmv", "bd", true, true},
		{"udf-2.50-hddvd", 0x0250, "udf-2.50", "HVDVD_TS", "HV000I01.IFO", "hddvd", true, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			payload := []byte("synthetic payload for " + tc.name)
			img := buildSyntheticUDF(tc.rev, "DISC_"+tc.name, tc.dir, tc.file, payload, tc.useMeta, tc.mirrorOnly, 512, 260, 40)

			if !Detect(img) {
				t.Fatalf("Detect returned false")
			}
			v, err := Open(img)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			if got := v.Format(); got != tc.wantFmt {
				t.Fatalf("Format=%q, want %q", got, tc.wantFmt)
			}
			if got := v.Revision(); got != tc.rev {
				t.Fatalf("Revision=%#x, want %#x", got, tc.rev)
			}
			if got := v.MediaHint(); got != tc.wantHint {
				t.Fatalf("MediaHint=%q, want %q", got, tc.wantHint)
			}
			entries, err := v.List()
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			wantPath := tc.dir + "/" + tc.file
			var found *Entry
			for i := range entries {
				if entries[i].Path == wantPath {
					found = &entries[i]
					break
				}
			}
			if found == nil {
				t.Fatalf("entry %q not found in %+v", wantPath, entries)
			}
			var buf bytes.Buffer
			n, err := v.WriteTo(*found, &buf)
			if err != nil {
				t.Fatalf("WriteTo: %v", err)
			}
			if n != int64(len(payload)) || !bytes.Equal(buf.Bytes(), payload) {
				t.Fatalf("payload mismatch: got %q (%d), want %q", buf.Bytes(), n, payload)
			}
		})
	}
}

func TestUDFLargeSparse100GBOffsets(t *testing.T) {
	// 100 GB BD-XL = ~48,828,125 sectors of 2048 bytes (~93.13 GiB).
	// Place file data past the 50 GiB boundary (LBN 26,000,000 -> byte offset ~53.2 GB).
	const (
		totalSectors = int64(50_000_000) // ~102.4 GB
		partStart    = int64(300)
		fileLBN      = int64(26_000_000) // > 50 GB offset, well past 32-bit 4 GiB
	)
	payload := []byte("BD-XL high-LBA payload past 50 GiB")
	img := buildSyntheticUDF(0x0260, "BDXL_100GB", "BDMV", "STREAM.M2TS", payload, true, false, totalSectors, partStart, fileLBN)

	v, err := Open(img)
	if err != nil {
		t.Fatalf("Open 100GB sparse UDF: %v", err)
	}
	entries, err := v.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, e := range entries {
		if e.Path == "BDMV/STREAM.M2TS" {
			var buf bytes.Buffer
			if _, err := v.WriteTo(e, &buf); err != nil {
				t.Fatalf("WriteTo high LBA: %v", err)
			}
			if !bytes.Equal(buf.Bytes(), payload) {
				t.Fatalf("got %q, want %q", buf.Bytes(), payload)
			}
			return
		}
	}
	t.Fatalf("BDMV/STREAM.M2TS not found")
}
