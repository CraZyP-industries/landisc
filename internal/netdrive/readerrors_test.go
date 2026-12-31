package netdrive

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CraZyP-industries/landisc/internal/rawdisc"
)

type errorFixture struct {
	srv    *Server
	slots  *testSlots
	cooked []byte
	source string
	iso    string
	port   int
}

func mustWrite(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// newErrorFixture writes a synthetic disc. Sector 5 has a bad EDC and sector
// 8 has a broken sync pattern.
func newErrorFixture(t *testing.T, format string) *errorFixture {
	t.Helper()
	dir := t.TempDir()
	const n = 24
	var raw, cooked []byte
	bcd := func(x int) byte { return byte((x/10)<<4 | x%10) }
	for i := 0; i < n; i++ {
		s := make([]byte, 2352)
		for j := 1; j < 11; j++ {
			s[j] = 0xff
		}
		f := i + 150
		s[12], s[13], s[14], s[15] = bcd(f/(75*60)), bcd((f/75)%60), bcd(f%75), 1
		for j := 16; j < 2064; j++ {
			s[j] = byte(i*7) ^ byte(j)
		}
		binary.LittleEndian.PutUint32(s[2064:2068], rawdisc.EDC(s[:2064]))
		switch i {
		case 5:
			s[300] ^= 0xa5
		case 8:
			s[1] = 0
		}
		raw = append(raw, s...)
		cooked = append(cooked, s[16:2064]...)
	}
	fx := &errorFixture{cooked: cooked, iso: filepath.Join(dir, "disc.iso")}
	image := ""
	switch format {
	case "cue":
		image = "games/g.cue"
		mustWrite(t, filepath.Join(dir, "games/g.bin"), raw)
		mustWrite(t, filepath.Join(dir, image), []byte("FILE \"g.bin\" BINARY\n  TRACK 01 MODE1/2352\n    INDEX 01 00:00:00\n"))
	case "ccd":
		image = "games/g.ccd"
		mustWrite(t, filepath.Join(dir, "games/g.img"), raw)
		mustWrite(t, filepath.Join(dir, image), []byte("[CloneCD]\nVersion=3\n"))
	case "bin":
		image = "games/g.bin"
		mustWrite(t, filepath.Join(dir, image), raw)
	case "mds":
		image = "games/g.mds"
		mustWrite(t, filepath.Join(dir, image), errorTestMDS(n))
		mustWrite(t, filepath.Join(dir, "games/g.mdf"), raw)
	case "iso":
		image = "games/g.iso"
		mustWrite(t, filepath.Join(dir, image), cooked)
	default:
		t.Fatalf("unknown format %s", format)
	}
	fx.source = filepath.Join(dir, filepath.FromSlash(image))
	mustWrite(t, fx.iso, cooked)
	fx.slots = &testSlots{slots: []Slot{{Name: "disc1", Path: fx.iso, Generation: 1, Loaded: true, SourcePath: fx.source, Image: image}}}
	fx.srv = &Server{LibraryRoot: dir, Slots: fx.slots.list, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		sessions: map[uint16]*session{}, connects: map[string]*connectCache{}, nextID: 32768}
	t.Cleanup(fx.srv.closeAll)
	return fx
}

type errMDSSpec struct {
	point, mode, ctl, subch int
	secSize                 int
	pregap, length          int64
	plba, off               int64
	session                 int
}

// buildErrMDS writes a minimal MDS descriptor for the given sessions.
func buildErrMDS(sessions [][]errMDSSpec, medium int) []byte {
	// header, sessions, then per session its blocks, then extra blocks, then filename.
	nBlocks := 0
	for _, s := range sessions {
		nBlocks += len(s)
	}
	sessOff := 0x58
	dbOff := sessOff + len(sessions)*0x18
	extraOff := dbOff + nBlocks*0x50
	fnOff := extraOff + nBlocks*8
	nameOff := fnOff + 16
	b := make([]byte, nameOff+6)
	copy(b, "MEDIA DESCRIPTOR")
	binary.LittleEndian.PutUint16(b[0x12:], uint16(medium))
	binary.LittleEndian.PutUint16(b[0x14:], uint16(len(sessions)))
	binary.LittleEndian.PutUint32(b[0x50:], uint32(sessOff))
	bi := 0
	for si, s := range sessions {
		so := sessOff + si*0x18
		binary.LittleEndian.PutUint16(b[so+0x08:], uint16(si+1))
		b[so+0x0a] = byte(len(s))
		binary.LittleEndian.PutUint32(b[so+0x14:], uint32(dbOff+bi*0x50))
		for _, e := range s {
			o := dbOff + bi*0x50
			b[o] = byte(e.mode)
			b[o+1] = byte(e.subch)
			b[o+2] = byte(e.ctl)
			b[o+4] = byte(e.point)
			if e.point == 0xa2 {
				lo := e.length + 150
				b[o+9], b[o+10], b[o+11] = byte(lo/(75*60)), byte((lo/75)%60), byte(lo%75)
			}
			x := extraOff + bi*8
			binary.LittleEndian.PutUint32(b[o+0x0c:], uint32(x))
			binary.LittleEndian.PutUint16(b[o+0x10:], uint16(e.secSize))
			binary.LittleEndian.PutUint32(b[o+0x24:], uint32(int32(e.plba)))
			binary.LittleEndian.PutUint64(b[o+0x28:], uint64(e.off))
			binary.LittleEndian.PutUint32(b[o+0x34:], uint32(fnOff))
			binary.LittleEndian.PutUint32(b[x:], uint32(e.pregap))
			binary.LittleEndian.PutUint32(b[x+4:], uint32(e.length))
			bi++
		}
	}
	binary.LittleEndian.PutUint32(b[fnOff:], uint32(nameOff))
	copy(b[nameOff:], "*.mdf")
	return b
}

// errorTestMDS builds a minimal Alcohol descriptor with one raw Mode 1 track.
func errorTestMDS(n int) []byte {
	return buildErrMDS([][]errMDSSpec{{
		{point: 0xa0, ctl: 0x14}, {point: 0xa1, ctl: 0x14}, {point: 0xa2, ctl: 0x14, length: int64(n)},
		{point: 1, mode: 0xaa, ctl: 0x14, secSize: 2352, length: int64(n)},
	}}, 0)
}

type errorClient struct {
	fx      *errorFixture
	from    *net.UDPAddr
	version uint16
	id      uint16
	seq     uint16
}

func decodeReplies(t *testing.T, pkts [][]byte) []reply {
	t.Helper()
	if len(pkts) == 0 {
		t.Fatal("no reply")
	}
	var out []reply
	for _, p := range pkts {
		h, err := parseHeader(p)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, reply{h: h, body: p[headerLen(h.Version):], raw: p})
	}
	return out
}

func (fx *errorFixture) connect(t *testing.T, version, clientType uint16, name string) *errorClient {
	t.Helper()
	fx.port++
	from := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 40000 + fx.port}
	r := decodeReplies(t, fx.srv.handle(from, buildConnect(version, 0, clientType, 512, name)))[0]
	if r.h.Result != resultOK {
		t.Fatalf("connect %s: %s", name, r.body)
	}
	return &errorClient{fx: fx, from: from, version: version, id: r.h.Session, seq: 1}
}

func (c *errorClient) send(t *testing.T, op uint8, lba uint32, count uint16, extra []byte) []reply {
	t.Helper()
	p := buildCmd(c.version, c.id, c.seq, op, lba, count, extra)
	c.seq++
	return decodeReplies(t, c.fx.srv.handle(c.from, p))
}

func (c *errorClient) check(t *testing.T, lba uint32, count uint16, wantErr bool) {
	t.Helper()
	r := c.send(t, opRead, lba, count, nil)
	got := r[0]
	if wantErr {
		if len(r) != 1 || got.h.Result != resultFail || !strings.HasPrefix(string(got.body), "read error: unreadable sector") {
			t.Fatalf("read %d+%d: want read error, got result %d, %d packets", lba, count, got.h.Result, len(r))
		}
		return
	}
	want := c.fx.cooked[int(lba)*512 : int(lba+uint32(count))*512]
	if got.h.Result != resultOK || !bytes.Equal(got.body, want) {
		t.Fatalf("read %d+%d: result %d or data mismatch", lba, count, got.h.Result)
	}
}

func TestBadSectorReadErrors(t *testing.T) {
	on := true
	for _, format := range []string{"cue", "ccd", "bin", "mds", "iso"} {
		for _, version := range []uint16{1, 2, 3} {
			t.Run(fmt.Sprintf("%s/v%d", format, version), func(t *testing.T) {
				fx := newErrorFixture(t, format)
				if version == 2 {
					fx.srv.ReproduceReadErrors = &on
				}
				clientType := uint16(clientOptical)
				if version == 1 {
					clientType = clientBlock
				}
				c := fx.connect(t, version, clientType, "disc1")
				for lba := uint32(0); lba < 40; lba += 2 {
					cd := lba / 4
					wantErr := format != "iso" && (cd == 5 || cd == 8)
					c.check(t, lba, 2, wantErr)
					c.check(t, lba+1, 1, wantErr)
				}
				// A good read after an error still works.
				c.check(t, 4*4, 2, false)
			})
		}
	}
}

func TestBadSectorErrorRetry(t *testing.T) {
	fx := newErrorFixture(t, "cue")
	c := fx.connect(t, 3, clientOptical, "disc1")
	p := buildCmd(3, c.id, c.seq, opRead, 5*4, 2, readHintBytes(8, 10))
	first := fx.srv.handle(c.from, p)
	r := decodeReplies(t, first)[0]
	if len(first) != 1 || r.h.Result != resultFail || string(r.body) != "read error: unreadable sector 5" {
		t.Fatalf("unexpected reply: result %d, %d packets", r.h.Result, len(first))
	}
	retry := fx.srv.handle(c.from, p)
	if len(retry) != 1 || !bytes.Equal(first[0], retry[0]) {
		t.Fatal("retry did not replay the read error")
	}
}

func TestBadSectorReadAhead(t *testing.T) {
	for _, disabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("disabled=%v", disabled), func(t *testing.T) {
			fx := newErrorFixture(t, "mds")
			enabled := !disabled
			fx.srv.ReproduceReadErrors = &enabled
			c := fx.connect(t, 3, clientOptical, "disc1")
			// Start at CD sector 4 and ask for read-ahead through CD sector 9.
			r := c.send(t, opRead, 16, 2, readHintBytes(22, 24))
			if r[0].h.Result != resultOK {
				t.Fatalf("initial read failed: result %d", r[0].h.Result)
			}
			if disabled {
				if len(r) != 12 {
					t.Fatalf("disabled errors: got %d read-ahead packets, want 11", len(r)-1)
				}
				return
			}
			if len(r) != 2 {
				t.Fatalf("got %d read-ahead packets, want 1 before the bad sector", len(r)-1)
			}
			if r[1].h.Op != opReadAhead || r[1].h.StartLBA != 18 || !bytes.Equal(r[1].body, fx.cooked[18*512:20*512]) {
				t.Fatal("unexpected read-ahead packet")
			}
			c.check(t, 20, 2, true)
			c.check(t, 24, 2, false)
		})
	}
}

func TestBadSectorErrorsCanBeTurnedOff(t *testing.T) {
	off, on := false, true
	cases := []struct {
		name    string
		global  *bool
		list    []string
		sidecar string
	}{
		{name: "global", global: &off},
		{name: "list path", list: []string{"games/g.cue"}},
		{name: "list file name", list: []string{"G.CUE"}},
		{name: "sidecar", sidecar: "reproduce_read_errors: false"},
		{name: "sidecar with global on", global: &on, sidecar: "reproduce_read_errors: false"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newErrorFixture(t, "cue")
			fx.srv.ReproduceReadErrors = tc.global
			fx.srv.ReadErrorsOff = tc.list
			if tc.sidecar != "" {
				mustWrite(t, fx.source+".landisc", []byte(tc.sidecar))
			}
			c := fx.connect(t, 3, clientOptical, "disc1")
			c.check(t, 5*4, 2, false)
			c.check(t, 8*4+2, 2, false)
		})
	}
	t.Run("other image listed", func(t *testing.T) {
		fx := newErrorFixture(t, "cue")
		fx.srv.ReadErrorsOff = []string{"other.cue"}
		mustWrite(t, fx.source+".landisc", []byte("reproduce_read_errors: true"))
		fx.connect(t, 3, clientOptical, "disc1").check(t, 5*4, 2, true)
	})
}

func TestBadSectorDiscSwapAndCache(t *testing.T) {
	fx := newErrorFixture(t, "cue")
	first := fx.connect(t, 3, clientOptical, "disc1")
	first.check(t, 5*4, 2, true)
	fx.srv.mu.Lock()
	cached := fx.srv.rawErrors["disc1"]
	fx.srv.mu.Unlock()
	if cached == nil || cached.disc == nil {
		t.Fatal("raw disc was not cached")
	}
	first.send(t, opDisconnect, 0, 0, nil)
	second := fx.connect(t, 3, clientOptical, "disc1")
	second.check(t, 5*4, 2, true)
	fx.srv.mu.Lock()
	same := fx.srv.rawErrors["disc1"] == cached
	fx.srv.mu.Unlock()
	if !same {
		t.Fatal("reconnect did not reuse the cached disc")
	}

	plain := filepath.Join(fx.srv.LibraryRoot, "plain.iso")
	mustWrite(t, plain, fx.cooked)
	fx.slots.set([]Slot{{Name: "disc1", Path: fx.iso, Generation: 2, Loaded: true, SourcePath: plain, Image: "plain.iso"}})
	old := second.send(t, opRead, 5*4, 2, nil)[0]
	if old.h.Result != resultFail || !strings.Contains(string(old.body), "medium changed") {
		t.Fatalf("old session: result %d, %s", old.h.Result, old.body)
	}
	third := fx.connect(t, 3, clientOptical, "disc1")
	third.check(t, 5*4, 2, false)

	// A library image opened directly remains a cooked image.
	fx.connect(t, 3, clientOptical, "plain.iso").check(t, 5*4, 2, false)

	fx.slots.set([]Slot{{Name: "disc1", Path: fx.iso, Generation: 3, Loaded: true, SourcePath: fx.source, Image: "games/g.cue"}})
	fx.connect(t, 3, clientOptical, "disc1").check(t, 5*4, 2, true)
	fx.srv.closeAll()
	if len(fx.srv.rawErrors) != 0 {
		t.Fatal("cache not cleared on shutdown")
	}
}
