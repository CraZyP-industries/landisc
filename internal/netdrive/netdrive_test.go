package netdrive

import (
	"context"
	"encoding/binary"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type testSlots struct {
	mu    sync.Mutex
	slots []Slot
}

func (t *testSlots) list() []Slot {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]Slot(nil), t.slots...)
}

func (t *testSlots) set(s []Slot) {
	t.mu.Lock()
	t.slots = s
	t.mu.Unlock()
}

func startServer(t *testing.T, srv *Server) *net.UDPConn {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe(ctx, "127.0.0.1:0") }()
	deadline := time.Now().Add(3 * time.Second)
	for srv.Addr() == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if srv.Addr() == nil {
		cancel()
		t.Fatal("server did not start")
	}
	c, err := net.DialUDP("udp", nil, srv.Addr().(*net.UDPAddr))
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c.Close()
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("server did not stop")
		}
	})
	return c
}

func buildConnect(version, seq, clientType, block uint16, name string) []byte {
	h := header{Version: version, Sequence: seq, Op: opConnect}
	b := h.append(nil)
	b = append(b, 0, 1, 2, 3, 4, 5) // MAC
	if version >= 2 {
		var f [44]byte
		binary.LittleEndian.PutUint16(f[0:2], clientType)
		binary.LittleEndian.PutUint16(f[2:4], block)
		copy(f[4:], "MS-DOS")
		b = append(b, f[:]...)
	}
	b = append(b, name...)
	return append(b, 0)
}

func buildCmd(version, session, seq uint16, op uint8, lba uint32, count uint16, extra []byte) []byte {
	h := header{Version: version, Session: session, Sequence: seq, Op: op, StartLBA: lba, Count: count}
	return append(h.append(nil), extra...)
}

func readHintBytes(max, remaining uint16) []byte {
	var b [6]byte
	binary.LittleEndian.PutUint16(b[0:2], max)
	binary.LittleEndian.PutUint16(b[2:4], remaining)
	return b[:]
}

type reply struct {
	h    header
	body []byte
	raw  []byte
}

func xfer(t *testing.T, c *net.UDPConn, pkt []byte) reply {
	t.Helper()
	if _, err := c.Write(pkt); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 65535)
	n, err := c.Read(buf)
	if err != nil {
		t.Fatalf("no reply: %v", err)
	}
	h, err := parseHeader(buf[:n])
	if err != nil {
		t.Fatal(err)
	}
	return reply{h: h, body: buf[headerLen(h.Version):n], raw: append([]byte(nil), buf[:n]...)}
}

func maybeRead(c *net.UDPConn) (reply, bool) {
	_ = c.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	buf := make([]byte, 65535)
	n, err := c.Read(buf)
	if err != nil {
		return reply{}, false
	}
	h, _ := parseHeader(buf[:n])
	return reply{h: h, body: buf[headerLen(h.Version):n], raw: append([]byte(nil), buf[:n]...)}, true
}

// makeISO writes a minimal ISO 9660 image of the given sector count with a
// recognizable pattern in each sector.
func makeISO(t *testing.T, path string, sectors int) []byte {
	t.Helper()
	img := make([]byte, sectors*2048)
	for s := 0; s < sectors; s++ {
		for i := 0; i < 2048; i++ {
			img[s*2048+i] = byte(s*7 + i)
		}
	}
	pvd := img[16*2048:]
	pvd[0] = 1
	copy(pvd[1:6], "CD001")
	binary.LittleEndian.PutUint32(pvd[80:84], uint32(sectors))
	binary.BigEndian.PutUint32(pvd[84:88], uint32(sectors))
	if err := os.WriteFile(path, img, 0o644); err != nil {
		t.Fatal(err)
	}
	return img
}

func makeFloppy(t *testing.T, path string, sectors int) []byte {
	t.Helper()
	img := make([]byte, sectors*512)
	for i := range img {
		img[i] = byte(i*3 + 1)
	}
	img[0] = 0xeb
	img[21] = 0xf0 // BPB media descriptor
	img[510] = 0x55
	img[511] = 0xaa
	img[512] = 0xf0 // first FAT byte
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, img, 0o644); err != nil {
		t.Fatal(err)
	}
	return img
}

func TestHeaderLayoutV3(t *testing.T) {
	h := header{Version: 3, Session: 0x8001, Sequence: 0x0203, Op: 3, Result: 0, StartLBA: 0x04050607, Count: 2, CmdExt: 0}
	b := h.append(nil)
	if len(b) != 16 {
		t.Fatalf("v3 header length %d", len(b))
	}
	want := []byte{3, 0, 0x01, 0x80, 0x03, 0x02, 3, 0, 0x07, 0x06, 0x05, 0x04, 2, 0, 0, 0}
	for i := range want {
		if b[i] != want[i] {
			t.Fatalf("byte %d = %#x want %#x", i, b[i], want[i])
		}
	}
	if len(header{Version: 2}.append(nil)) != 14 {
		t.Fatal("v2 header length")
	}
}

func TestConnectDisconnectAndRetry(t *testing.T) {
	dir := t.TempDir()
	lib := filepath.Join(dir, "lib")
	makeFloppy(t, filepath.Join(lib, "floppies", "boot.img"), 8)
	srv := &Server{LibraryRoot: lib}
	c := startServer(t, srv)

	pkt := buildConnect(3, 100, clientBlock, 512, "boot.img")
	r := xfer(t, c, pkt)
	if r.h.Result != resultOK || r.h.Session < 32768 || r.h.Session == 65535 {
		t.Fatalf("connect failed: %+v body %q", r.h, r.body)
	}
	if r.h.Sequence != 100 || r.h.Op != opConnect || r.h.Version != 3 {
		t.Fatalf("header not echoed: %+v", r.h)
	}
	if len(r.raw) != 16+4+2+64+1 {
		t.Fatalf("type 1 connect response length %d", len(r.raw))
	}
	if binary.LittleEndian.Uint32(r.body[0:4]) != 8*512 {
		t.Fatalf("size %d", binary.LittleEndian.Uint32(r.body[0:4]))
	}
	if binary.LittleEndian.Uint16(r.body[4:6])&flagReadOnly == 0 {
		t.Fatal("read-only flag not set")
	}
	if r.body[6] != 0xeb || r.body[6+21] != 0xf0 || r.body[70] != 0xf0 {
		t.Fatalf("boot sector payload wrong: %x", r.body)
	}
	// Lost response: same connect sequence is a retry and must return the same session.
	r2 := xfer(t, c, pkt)
	if r2.h.Session != r.h.Session {
		t.Fatalf("retry created new session %d vs %d", r2.h.Session, r.h.Session)
	}
	if srv.Sessions() != 1 {
		t.Fatalf("sessions %d", srv.Sessions())
	}

	d := xfer(t, c, buildCmd(3, r.h.Session, 101, opDisconnect, 0, 0, nil))
	if d.h.Result != resultOK || d.h.Op != opDisconnect || d.h.Session != r.h.Session {
		t.Fatalf("disconnect: %+v", d.h)
	}
	if srv.Sessions() != 0 {
		t.Fatalf("session not removed")
	}
	bad := xfer(t, c, buildCmd(3, r.h.Session, 102, opRead, 0, 1, nil))
	if bad.h.Result != resultFail {
		t.Fatal("read after disconnect should fail")
	}
}

func TestCDROMClientType2Reads(t *testing.T) {
	dir := t.TempDir()
	iso := filepath.Join(dir, "slots", "disc1", "raw", "disc.iso")
	if err := os.MkdirAll(filepath.Dir(iso), 0o755); err != nil {
		t.Fatal(err)
	}
	img := makeISO(t, iso, 40)
	ts := &testSlots{slots: []Slot{{Name: "disc1", Path: iso, Generation: 1, Loaded: true}, {Name: "install", Loaded: false}}}
	srv := &Server{Slots: ts.list}
	c := startServer(t, srv)

	r := xfer(t, c, buildConnect(3, 7, clientOptical, 512, "DISC1"))
	if r.h.Result != resultOK {
		t.Fatalf("connect: %q", r.body)
	}
	// header + size(4) + flags(2) + sectors(4) + lead-out(4) + size64(8)
	if len(r.raw) != 16+22 {
		t.Fatalf("type 2 connect response length %d", len(r.raw))
	}
	if binary.LittleEndian.Uint32(r.body[0:4]) != uint32(len(img)) {
		t.Fatalf("size %d", binary.LittleEndian.Uint32(r.body[0:4]))
	}
	if binary.LittleEndian.Uint16(r.body[4:6])&flagReadOnly == 0 {
		t.Fatal("read-only flag")
	}
	if got := binary.LittleEndian.Uint32(r.body[6:10]); got != 40 {
		t.Fatalf("sectors %d", got)
	}
	// 40 + 150 = 190 frames = 0 min, 2 sec, 40 frames. Stored F, S, M, 0.
	if r.body[10] != 40 || r.body[11] != 2 || r.body[12] != 0 || r.body[13] != 0 {
		t.Fatalf("lead-out %v", r.body[10:14])
	}
	if binary.LittleEndian.Uint64(r.body[14:22]) != uint64(len(img)) {
		t.Fatal("64-bit size")
	}

	// The DOS CD client addresses 512-byte blocks: CD sector 16 is LBA 64.
	sid := r.h.Session
	rd := xfer(t, c, buildCmd(3, sid, 8, opRead, 64, 2, readHintBytes(0, 0)))
	if rd.h.Result != resultOK || len(rd.body) != 1024 {
		t.Fatalf("read: %+v len %d", rd.h, len(rd.body))
	}
	if string(rd.body[1:6]) != "CD001" {
		t.Fatalf("expected PVD, got %q", rd.body[1:6])
	}
	for i := range rd.body {
		if rd.body[i] != img[16*2048+i] {
			t.Fatalf("data mismatch at %d", i)
		}
	}
	if rd.h.StartLBA != 64 || rd.h.Count != 2 {
		t.Fatal("LBA fields not echoed")
	}

	// Read-ahead: request 2 blocks, 6 remaining in the high-level read, buffer for 8.
	ra := xfer(t, c, buildCmd(3, sid, 9, opRead, 0, 2, readHintBytes(8, 6)))
	if ra.h.Result != resultOK {
		t.Fatal("read failed")
	}
	next, ok := maybeRead(c)
	if !ok || next.h.Op != opReadAhead || next.h.Sequence != 9 || next.h.StartLBA != 2 || next.h.Count != 2 {
		t.Fatalf("read-ahead missing or wrong: ok=%v %+v", ok, next.h)
	}
	if string(next.body) != string(img[1024:2048]) {
		t.Fatal("read-ahead data mismatch")
	}
	next2, ok := maybeRead(c)
	if !ok || next2.h.StartLBA != 4 {
		t.Fatalf("second read-ahead: ok=%v %+v", ok, next2.h)
	}
	if _, ok := maybeRead(c); ok {
		t.Fatal("unexpected extra read-ahead packet")
	}

	// Out of bounds.
	oob := xfer(t, c, buildCmd(3, sid, 10, opRead, 40*4, 2, readHintBytes(0, 0)))
	if oob.h.Result != resultFail {
		t.Fatal("out-of-bounds read should fail")
	}

	// Explicit 2048-byte block size addresses CD sectors directly.
	c2, err := net.DialUDP("udp", nil, srv.Addr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	r2 := xfer(t, c2, buildConnect(3, 1, clientOptical, 2048, "disc1.iso"))
	if r2.h.Result != resultOK {
		t.Fatalf("2048 connect: %q", r2.body)
	}
	big := xfer(t, c2, buildCmd(3, r2.h.Session, 2, opRead, 16, 1, nil))
	// 2048 > maxPayload (1024): rejected rather than fragmented.
	if big.h.Result != resultFail {
		t.Fatal("expected large 2048-byte block read to be rejected")
	}
}

func TestFloppyReadsAndExtensions(t *testing.T) {
	dir := t.TempDir()
	lib := filepath.Join(dir, "lib")
	imgs := map[string][]byte{}
	for _, n := range []string{"dos/disk1.ima", "disk2.vfd", "mac.dsk", "boot.flp", "setup.img"} {
		imgs[filepath.Base(n)] = makeFloppy(t, filepath.Join(lib, n), 6)
	}
	srv := &Server{LibraryRoot: lib}
	c := startServer(t, srv)
	seq := uint16(50)
	for name := range imgs {
		r := xfer(t, c, buildConnect(2, seq, clientBlock, 512, name))
		if r.h.Result != resultOK {
			t.Fatalf("%s: %q", name, r.body)
		}
		if len(r.raw) != 14+71 {
			t.Fatalf("v2 type 1 response length %d", len(r.raw))
		}
		rd := xfer(t, c, buildCmd(2, r.h.Session, seq+1, opRead, 1, 2, nil))
		if rd.h.Result != resultOK || len(rd.body) != 1024 {
			t.Fatalf("%s read: %+v len %d", name, rd.h, len(rd.body))
		}
		if string(rd.body) != string(imgs[name][512:1536]) {
			t.Fatalf("%s data mismatch", name)
		}
		_ = xfer(t, c, buildCmd(2, r.h.Session, seq+2, opDisconnect, 0, 0, nil))
		seq += 10
	}
	// Full relative path, case-insensitive.
	r := xfer(t, c, buildConnect(3, 1, clientBlock, 512, "DOS/DISK1.IMA"))
	if r.h.Result != resultOK {
		t.Fatalf("path connect: %q", r.body)
	}
	for _, n := range []string{"a.img", "a.ima", "a.vfd", "a.dsk", "a.flp"} {
		if !IsFloppyName(n) {
			t.Fatalf("%s not recognized", n)
		}
	}
	if IsFloppyName("a.iso") {
		t.Fatal("iso is not a floppy")
	}
}

func TestUnknownImageAndTraversal(t *testing.T) {
	dir := t.TempDir()
	lib := filepath.Join(dir, "lib")
	makeFloppy(t, filepath.Join(lib, "a", "dup.img"), 2)
	makeFloppy(t, filepath.Join(lib, "b", "dup.img"), 2)
	secret := filepath.Join(dir, "secret.img")
	makeFloppy(t, secret, 2)
	ts := &testSlots{slots: []Slot{{Name: "disc1", Loaded: false}, {Name: "install", Loaded: false}}}
	srv := &Server{LibraryRoot: lib, Slots: ts.list}
	c := startServer(t, srv)
	cases := []string{"missing.img", "dup.img", "../secret.img", "notes.txt", "disc1", "install"}
	for i, name := range cases {
		r := xfer(t, c, buildConnect(3, uint16(i+1), clientBlock, 512, name))
		if r.h.Result != resultFail || r.h.Session != 0 {
			t.Fatalf("%s: expected failure, got %+v", name, r.h)
		}
		if len(r.body) == 0 {
			t.Fatalf("%s: expected error text", name)
		}
	}
	if srv.Sessions() != 0 {
		t.Fatal("failed connects must not create sessions")
	}
	// Protocol v1 connect (no client type) is treated as a block device.
	makeFloppy(t, filepath.Join(lib, "old.img"), 2)
	r := xfer(t, c, buildConnect(1, 99, 0, 0, "old.img"))
	if r.h.Result != resultOK || len(r.raw) != 14+71 {
		t.Fatalf("v1 connect: %+v len %d %q", r.h, len(r.raw), r.body)
	}
}

func TestReadOnlyWriteRejected(t *testing.T) {
	dir := t.TempDir()
	lib := filepath.Join(dir, "lib")
	before := makeFloppy(t, filepath.Join(lib, "boot.vfd"), 4)
	srv := &Server{LibraryRoot: lib}
	c := startServer(t, srv)
	r := xfer(t, c, buildConnect(3, 1, clientBlock, 512, "boot.vfd"))
	if r.h.Result != resultOK {
		t.Fatal(string(r.body))
	}
	payload := make([]byte, 512)
	for i := range payload {
		payload[i] = 0xff
	}
	for i, op := range []uint8{opWrite, opWriteVerify} {
		w := xfer(t, c, buildCmd(3, r.h.Session, uint16(2+i), op, 0, 1, payload))
		if w.h.Result != resultFail {
			t.Fatalf("op %d should be rejected", op)
		}
	}
	after, _ := os.ReadFile(filepath.Join(lib, "boot.vfd"))
	if string(after) != string(before) {
		t.Fatal("image was modified")
	}
	// Session still usable for reads.
	rd := xfer(t, c, buildCmd(3, r.h.Session, 4, opRead, 0, 1, nil))
	if rd.h.Result != resultOK || rd.body[0] != 0xeb {
		t.Fatal("read after rejected write failed")
	}
	// Retry of the read replays the same response.
	again := xfer(t, c, buildCmd(3, r.h.Session, 4, opRead, 0, 1, nil))
	if string(again.raw) != string(rd.raw) {
		t.Fatal("retry not replayed")
	}
}

func TestSlotHotSwapReconnect(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.iso")
	b := filepath.Join(dir, "b.iso")
	imgA := makeISO(t, a, 20)
	imgB := makeISO(t, b, 24)
	imgB[0] = 0x42
	_ = os.WriteFile(b, imgB, 0o644)
	ts := &testSlots{slots: []Slot{{Name: "disc1", Path: a, Generation: 1, Loaded: true}}}
	srv := &Server{Slots: ts.list}
	c := startServer(t, srv)

	r := xfer(t, c, buildConnect(3, 1, clientOptical, 512, "disc1"))
	if r.h.Result != resultOK {
		t.Fatal(string(r.body))
	}
	rd := xfer(t, c, buildCmd(3, r.h.Session, 2, opRead, 0, 2, nil))
	if rd.h.Result != resultOK || string(rd.body) != string(imgA[:1024]) {
		t.Fatal("initial read mismatch")
	}

	ts.set([]Slot{{Name: "disc1", Path: b, Generation: 2, Loaded: true}})
	stale := xfer(t, c, buildCmd(3, r.h.Session, 3, opRead, 0, 2, nil))
	if stale.h.Result != resultFail {
		t.Fatal("read after swap should fail so the client reconnects")
	}
	_ = xfer(t, c, buildCmd(3, r.h.Session, 4, opDisconnect, 0, 0, nil))

	r2 := xfer(t, c, buildConnect(3, 5, clientOptical, 512, "disc1"))
	if r2.h.Result != resultOK {
		t.Fatal(string(r2.body))
	}
	if got := binary.LittleEndian.Uint32(r2.body[6:10]); got != 24 {
		t.Fatalf("new sectors %d", got)
	}
	rd2 := xfer(t, c, buildCmd(3, r2.h.Session, 6, opRead, 0, 2, nil))
	if rd2.h.Result != resultOK || rd2.body[0] != 0x42 || string(rd2.body[1:]) != string(imgB[1:1024]) {
		t.Fatal("reconnect did not see swapped disc")
	}

	ts.set([]Slot{{Name: "disc1", Path: b, Generation: 3, Loaded: false}})
	ej := xfer(t, c, buildCmd(3, r2.h.Session, 7, opRead, 0, 2, nil))
	if ej.h.Result != resultFail {
		t.Fatal("read after eject should fail")
	}
}

// TestSessionAcceptsSharedDriverPort covers real mTCP behavior: NETDRIVE.EXE
// opens each drive from its own ephemeral UDP port, while resident NETDRIVE.SYS
// sends reads and disconnects for every drive from one shared port.
func TestSessionAcceptsSharedDriverPort(t *testing.T) {
	dir := t.TempDir()
	lib := filepath.Join(dir, "lib")
	makeFloppy(t, filepath.Join(lib, "boot.img"), 64)
	iso := filepath.Join(dir, "slots", "disc1", "raw", "disc.iso")
	if err := os.MkdirAll(filepath.Dir(iso), 0o755); err != nil {
		t.Fatal(err)
	}
	img := makeISO(t, iso, 40)
	ts := &testSlots{slots: []Slot{{Name: "disc1", Path: iso, Generation: 1, Loaded: true}}}
	srv := &Server{LibraryRoot: lib, Slots: ts.list}
	driver := startServer(t, srv) // shared NETDRIVE.SYS port

	exe, err := net.DialUDP("udp", nil, srv.Addr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer exe.Close()

	fr := xfer(t, driver, buildConnect(3, 100, clientBlock, 512, "boot.img"))
	if fr.h.Result != resultOK {
		t.Fatalf("floppy connect: %q", fr.body)
	}
	cr := xfer(t, exe, buildConnect(3, 100, clientOptical, 512, "disc1"))
	if cr.h.Result != resultOK {
		t.Fatalf("cd connect: %q", cr.body)
	}
	if cr.h.Session == fr.h.Session {
		t.Fatal("sessions should be distinct")
	}

	// CD read arrives from the floppy's source port.
	rd := xfer(t, driver, buildCmd(3, cr.h.Session, 101, opRead, 64, 2, readHintBytes(0, 4)))
	if rd.h.Result != resultOK {
		t.Fatalf("cd read from shared driver port: %q", rd.body)
	}
	if rd.h.Session != cr.h.Session || rd.h.StartLBA != 64 || rd.h.Count != 2 || len(rd.body) != 1024 {
		t.Fatalf("cd read reply: %+v len %d", rd.h, len(rd.body))
	}
	if string(rd.body[1:6]) != "CD001" || rd.body[0] != img[16*2048] {
		t.Fatal("cd read did not return the PVD")
	}

	// Floppy reads from the same shared port still work.
	fd := xfer(t, driver, buildCmd(3, fr.h.Session, 101, opRead, 0, 1, nil))
	if fd.h.Result != resultOK || fd.h.Session != fr.h.Session {
		t.Fatalf("floppy read: %+v %q", fd.h, fd.body)
	}

	// Disconnect of the CD session from the shared port.
	dc := xfer(t, driver, buildCmd(3, cr.h.Session, 102, opDisconnect, 0, 0, nil))
	if dc.h.Result != resultOK {
		t.Fatalf("cd disconnect from shared driver port: %q", dc.body)
	}
	if srv.Sessions() != 1 {
		t.Fatalf("sessions after cd disconnect: %d", srv.Sessions())
	}
}

func TestSessionRejectsDifferentClientIP(t *testing.T) {
	dir := t.TempDir()
	lib := filepath.Join(dir, "lib")
	makeFloppy(t, filepath.Join(lib, "boot.img"), 64)
	srv := &Server{LibraryRoot: lib}
	c := startServer(t, srv)
	r := xfer(t, c, buildConnect(3, 1, clientBlock, 512, "boot.img"))
	if r.h.Result != resultOK {
		t.Fatalf("connect: %q", r.body)
	}
	other, err := net.DialUDP("udp", nil, srv.Addr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	owner := c.LocalAddr().(*net.UDPAddr).IP
	if !sessionOwnedBy(srv, r.h.Session, owner) {
		t.Fatal("owner IP should match")
	}
	if sessionOwnedBy(srv, r.h.Session, net.ParseIP("192.0.2.10")) {
		t.Fatal("different client IP must not own the session")
	}
	_ = other
}

func sessionOwnedBy(srv *Server, id uint16, ip net.IP) bool {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	sess := srv.sessions[id]
	return sess != nil && sess.client == clientIP(&net.UDPAddr{IP: ip})
}

func TestMediaStatusOp9(t *testing.T) {
	dir := t.TempDir()
	iso1 := filepath.Join(dir, "alpha.iso")
	iso2 := filepath.Join(dir, "beta.iso")
	makeISO(t, iso1, 24)
	makeISO(t, iso2, 40)

	ts := &testSlots{slots: []Slot{{Name: "disc1", Path: iso1, Generation: 1, Loaded: true}}}
	srv := &Server{LibraryRoot: dir, Slots: ts.list}
	c := startServer(t, srv)

	// Connect to disc1 (generation 1, 24 sectors)
	r := xfer(t, c, buildConnect(3, 1, clientOptical, 512, "disc1"))
	if r.h.Result != resultOK {
		t.Fatalf("connect failed: %q", r.body)
	}
	sess := r.h.Session

	// 1. Loaded state: op 9 returns gen=1, flags=loaded|slotBacked, sectors=24
	r = xfer(t, c, buildCmd(3, sess, 2, opMediaStatus, 0, 0, nil))
	if r.h.Result != resultOK || len(r.raw) != headerV3+10 || len(r.body) != 10 {
		t.Fatalf("op9 loaded: res=%d raw=%d body=%d %q", r.h.Result, len(r.raw), len(r.body), r.body)
	}
	gen := binary.LittleEndian.Uint32(r.body[0:4])
	flags := binary.LittleEndian.Uint16(r.body[4:6])
	sectors := binary.LittleEndian.Uint32(r.body[6:10])
	if gen != 1 || flags != (mediaFlagLoaded|mediaFlagSlotBacked) || sectors != 24 {
		t.Fatalf("op9 loaded mismatch: gen=%d flags=0x%x sectors=%d", gen, flags, sectors)
	}

	// 2. Hot-swap to beta.iso (generation 2, 40 sectors): op 9 succeeds and reports new gen & sectors
	ts.set([]Slot{{Name: "disc1", Path: iso2, Generation: 2, Loaded: true}})
	r = xfer(t, c, buildCmd(3, sess, 3, opMediaStatus, 0, 0, nil))
	if r.h.Result != resultOK || len(r.body) != 10 {
		t.Fatalf("op9 after swap should succeed: res=%d %q", r.h.Result, r.body)
	}
	gen = binary.LittleEndian.Uint32(r.body[0:4])
	flags = binary.LittleEndian.Uint16(r.body[4:6])
	sectors = binary.LittleEndian.Uint32(r.body[6:10])
	if gen != 2 || flags != (mediaFlagLoaded|mediaFlagSlotBacked) || sectors != 40 {
		t.Fatalf("op9 swapped mismatch: gen=%d flags=0x%x sectors=%d", gen, flags, sectors)
	}

	// 3. Eject slot (generation 3, Loaded=false): op 9 succeeds with loaded=0, sectors=0
	ts.set([]Slot{{Name: "disc1", Path: "", Generation: 3, Loaded: false}})
	r = xfer(t, c, buildCmd(3, sess, 4, opMediaStatus, 0, 0, nil))
	if r.h.Result != resultOK || len(r.body) != 10 {
		t.Fatalf("op9 after eject should succeed: res=%d %q", r.h.Result, r.body)
	}
	gen = binary.LittleEndian.Uint32(r.body[0:4])
	flags = binary.LittleEndian.Uint16(r.body[4:6])
	sectors = binary.LittleEndian.Uint32(r.body[6:10])
	if gen != 3 || flags != mediaFlagSlotBacked || sectors != 0 {
		t.Fatalf("op9 ejected mismatch: gen=%d flags=0x%x sectors=%d", gen, flags, sectors)
	}

	// 4. Reload slot (generation 4, Loaded=true): op 9 reports loaded again
	ts.set([]Slot{{Name: "disc1", Path: iso1, Generation: 4, Loaded: true}})
	r = xfer(t, c, buildCmd(3, sess, 5, opMediaStatus, 0, 0, nil))
	if r.h.Result != resultOK || len(r.body) != 10 {
		t.Fatalf("op9 after reload should succeed: res=%d %q", r.h.Result, r.body)
	}
	gen = binary.LittleEndian.Uint32(r.body[0:4])
	flags = binary.LittleEndian.Uint16(r.body[4:6])
	sectors = binary.LittleEndian.Uint32(r.body[6:10])
	if gen != 4 || flags != (mediaFlagLoaded|mediaFlagSlotBacked) || sectors != 24 {
		t.Fatalf("op9 reloaded mismatch: gen=%d flags=0x%x sectors=%d", gen, flags, sectors)
	}

	// 5. Unknown op (99) still fails with "unsupported operation"
	r = xfer(t, c, buildCmd(3, sess, 6, 99, 0, 0, nil))
	if r.h.Result != resultFail || string(r.body) != "unsupported operation" {
		t.Fatalf("unknown op: res=%d body=%q", r.h.Result, r.body)
	}

	// 6. Unknown session fails with "no such session"
	r = xfer(t, c, buildCmd(3, 60000, 1, opMediaStatus, 0, 0, nil))
	if r.h.Result != resultFail || string(r.body) != "no such session" {
		t.Fatalf("unknown session op9: res=%d body=%q", r.h.Result, r.body)
	}

	// 7. Direct library image (not slot-backed): flags = mediaFlagLoaded only (slot-backed bit 0)
	libDir := filepath.Join(dir, "lib")
	makeFloppy(t, filepath.Join(libDir, "boot.img"), 16)
	srv2 := &Server{LibraryRoot: libDir}
	c2 := startServer(t, srv2)
	r = xfer(t, c2, buildConnect(3, 1, clientBlock, 512, "boot.img"))
	if r.h.Result != resultOK {
		t.Fatalf("floppy connect failed: %q", r.body)
	}
	r = xfer(t, c2, buildCmd(3, r.h.Session, 2, opMediaStatus, 0, 0, nil))
	if r.h.Result != resultOK || len(r.body) != 10 {
		t.Fatalf("floppy op9: res=%d body=%q", r.h.Result, r.body)
	}
	flags = binary.LittleEndian.Uint16(r.body[4:6])
	sectors = binary.LittleEndian.Uint32(r.body[6:10])
	if flags != mediaFlagLoaded || sectors != 16 {
		t.Fatalf("floppy op9 mismatch: flags=0x%x sectors=%d", flags, sectors)
	}
}
