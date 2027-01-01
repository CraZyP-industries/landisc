package iscsi

import (
	"bufio"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type mediaFixture struct {
	mu     sync.Mutex
	slots  []Slot
	first  string
	second string
	srv    *Server
	seq    int
}

func newMediaFixture(t *testing.T) *mediaFixture {
	t.Helper()
	dir := t.TempDir()
	f := &mediaFixture{first: filepath.Join(dir, "first.iso"), second: filepath.Join(dir, "second.iso")}
	for path, content := range map[string]string{f.first: "FIRST DISC", f.second: "SECOND DISC"} {
		b := make([]byte, 2048*2)
		copy(b, content)
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f.slots = []Slot{
		{Name: "disc1", ISOPath: f.first, Generation: 1, Loaded: true},
		{Name: "disc2", ISOPath: f.first, Generation: 1, Loaded: true},
	}
	f.restart(0)
	return f
}

func (f *mediaFixture) restart(delay time.Duration) {
	f.srv = &Server{
		EjectDelay: delay,
		Log:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		Slots: func() []Slot {
			f.mu.Lock()
			defer f.mu.Unlock()
			return append([]Slot(nil), f.slots...)
		},
	}
}

func (f *mediaFixture) update(fn func(*Slot)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(&f.slots[0])
}

func (f *mediaFixture) swap() {
	f.update(func(s *Slot) {
		s.ISOPath = f.second
		s.Generation++
		s.Loaded = true
		s.Loading = false
	})
}

type mediaAddr string

func (a mediaAddr) Network() string { return "tcp" }
func (a mediaAddr) String() string  { return string(a) }

type mediaConn struct {
	net.Conn
	addr mediaAddr
}

func (c mediaConn) RemoteAddr() net.Addr { return c.addr }

type mediaClient struct {
	t    *testing.T
	c    net.Conn
	r    *bufio.Reader
	done chan struct{}
	once sync.Once
}

func (f *mediaFixture) connect(t *testing.T, initiator, slot string) *mediaClient {
	t.Helper()
	client, server := net.Pipe()
	f.seq++
	conn := mediaConn{Conn: server, addr: mediaAddr(fmt.Sprintf("127.0.0.1:%d", 40000+f.seq))}
	m := &mediaClient{t: t, c: client, r: bufio.NewReader(client), done: make(chan struct{})}
	go func() {
		defer close(m.done)
		f.srv.serveConn(conn)
	}()
	t.Cleanup(m.close)
	_ = client.SetDeadline(time.Now().Add(5 * time.Second))

	h := make([]byte, 48)
	h[0] = 0x43
	h[1] = 0x81 // first stage -> operational negotiation
	h[13] = byte(f.seq)
	keys := encodeText("InitiatorName="+initiator, "SessionType=Normal",
		"TargetName=iqn.2026-12.productions.crazyp.landisc:"+slot)
	if err := writePDU(client, h, keys); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readPDU(m.r); err != nil {
		t.Fatal(err)
	}
	h = make([]byte, 48)
	h[0] = 0x43
	h[1] = 0x87 // second stage -> full feature
	h[13] = byte(f.seq)
	if err := writePDU(client, h, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readPDU(m.r); err != nil {
		t.Fatal(err)
	}
	return m
}

func (m *mediaClient) close() {
	m.once.Do(func() {
		m.c.Close()
		select {
		case <-m.done:
		case <-time.After(5 * time.Second):
			m.t.Error("server did not close connection")
		}
	})
}

func (m *mediaClient) cmd(cdb ...byte) ([]byte, []byte) {
	m.t.Helper()
	return scsiExp(m.t, m.c, m.r, cdb, 8)
}

func (m *mediaClient) good() {
	m.t.Helper()
	h, d := m.cmd(0x00)
	if h[0]&0x3f != opSCSIResp || h[3] != statusGood {
		m.t.Fatalf("TEST UNIT READY: expected good, header=%x data=%x", h, d)
	}
}

func (m *mediaClient) sense(want [3]byte, cdb ...byte) {
	m.t.Helper()
	h, d := scsiExp(m.t, m.c, m.r, cdb, 0)
	if got := senseTriple(m.t, h, d); got != want {
		m.t.Fatalf("opcode %#x: sense %x, want %x", cdb[0], got, want)
	}
}

func senseTriple(t *testing.T, h, d []byte) [3]byte {
	t.Helper()
	k, a, q := checkSense(t, h, d)
	return [3]byte{k, a, q}
}

var (
	uaChanged = [3]byte{0x06, 0x28, 0x00}
	becoming  = [3]byte{0x02, 0x04, 0x01}
)

func (m *mediaClient) changed() { m.sense(uaChanged, 0x00) }

func (m *mediaClient) event(code, status byte) {
	m.t.Helper()
	h, d := m.cmd(0x4a, 1, 0, 0, 0x10, 0, 0, 0, 8, 0)
	if h[0]&0x3f != opDataIn || len(d) != 8 || d[4] != code || d[5] != status {
		m.t.Fatalf("GESN: header=%x data=%x, want event=%#x status=%#x", h, d, code, status)
	}
}

func (f *mediaFixture) initialized(t *testing.T) *mediaClient {
	t.Helper()
	c := f.connect(t, "iqn.initiator-a", "disc1")
	c.changed()
	c.event(2, 2)
	c.good()
	return c
}

func TestMediaChangeAcrossReconnect(t *testing.T) {
	f := newMediaFixture(t)
	c := f.initialized(t)

	// Reconnecting without a media change must not repeat the notification.
	c.close()
	c = f.connect(t, "iqn.initiator-a", "disc1")
	c.good()
	c.event(0, 2)

	second := f.connect(t, "iqn.initiator-b", "disc1")
	second.changed()
	otherSlot := f.connect(t, "iqn.initiator-a", "disc2")
	otherSlot.changed()

	c.close()
	f.swap()
	c = f.connect(t, "iqn.initiator-a", "disc1")

	// Commands that do not deliver the unit attention leave it pending.
	for _, cdb := range [][]byte{
		{0x12, 0, 0, 0, 8, 0},
		{0xa0, 0, 0, 0, 0, 0, 0, 0, 8, 0},
		{0xbb},
		{0x1e},
		{0x2b},
	} {
		scsiExp(t, c.c, c.r, cdb, 0)
	}
	c.event(2, 2)
	c.sense(uaChanged, 0x28, 0, 0, 0, 0, 0, 0, 0, 1, 0)
	c.event(0, 2)
	_, d := scsiExp(t, c.c, c.r, []byte{0x28, 0, 0, 0, 0, 0, 0, 0, 1, 0}, 2048)
	if len(d) < 11 || string(d[:11]) != "SECOND DISC" {
		t.Fatalf("unexpected read data %q", d)
	}

	// Each initiator is tracked independently.
	second.changed()
	otherSlot.good()

	c.close()
	f.update(func(s *Slot) { s.Loaded = false; s.ISOPath = ""; s.Generation++ })
	c = f.connect(t, "iqn.initiator-a", "disc1")
	c.changed()
	c.event(3, 0)
	c.sense([3]byte{0x02, 0x3a, 0x00}, 0x00)
}

func TestMediaChangeAfterRestart(t *testing.T) {
	f := newMediaFixture(t)
	c := f.initialized(t)
	c.close()

	f.swap()
	f.restart(0)
	c = f.connect(t, "iqn.initiator-a", "disc1")
	h, _ := c.cmd(0x12, 0, 0, 0, 8, 0)
	if h[0]&0x3f != opDataIn {
		t.Fatalf("initial inquiry: %x", h)
	}
	c.changed()
	c.good()
	c.event(2, 2)
	c.event(0, 2)

	c.close()
	c = f.connect(t, "iqn.initiator-a", "disc1")
	c.good()
	c.event(0, 2)
	c.close()

	// Even a restart with the same generation is a new target instance.
	f.restart(80 * time.Millisecond)
	f.mu.Lock()
	known := f.slots[0]
	f.mu.Unlock()
	f.srv.noteGeneration(known)
	f.update(func(s *Slot) { s.Loaded = false; s.ISOPath = ""; s.Generation++ })
	c = f.connect(t, "iqn.initiator-a", "disc1")
	c.sense([3]byte{0x02, 0x3a, 0x00}, 0x00)
	time.Sleep(120 * time.Millisecond)
	c.changed()
	c.event(3, 0)
}

func TestCommandsDuringMediaLoad(t *testing.T) {
	f := newMediaFixture(t)
	c := f.initialized(t)
	f.update(func(s *Slot) { s.Loading = true })

	for _, cdb := range [][]byte{
		{0x00},
		{0x25},
		{0x28, 0, 0, 0, 0, 0, 0, 0, 1, 0},
		{0x43},
		{0xbe},
	} {
		c.sense(becoming, cdb...)
	}
	_, d := scsiExp(t, c.c, c.r, []byte{0x03, 0, 0, 0, 18, 0}, 18)
	if len(d) < 14 || d[2] != 2 || d[12] != 4 || d[13] != 1 {
		t.Fatalf("request sense during load: %x", d)
	}
	c.event(0, 0)
	h, _ := c.cmd(0x12, 0, 0, 0, 8, 0)
	if h[0]&0x3f != opDataIn {
		t.Fatalf("inquiry during load: %x", h)
	}

	other := f.connect(t, "iqn.initiator-a", "disc2")
	other.changed()
	other.good()

	c.close()
	c = f.connect(t, "iqn.initiator-a", "disc1")
	c.sense(becoming, 0x00)
	f.swap()
	c.changed()
	c.event(2, 2)
	c.good()

	// A failed load leaves the previous disc available.
	f.update(func(s *Slot) { s.Loading = true })
	c.sense(becoming, 0x00)
	f.update(func(s *Slot) { s.Loading = false })
	c.good()
	c.event(0, 2)
}

type failingMediaConn struct {
	net.Conn
}

func (c failingMediaConn) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestMediaChangeRetainedWhenResponseFails(t *testing.T) {
	f := newMediaFixture(t)
	c := f.initialized(t)
	f.swap()
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	cn := &conn{s: f.srv, c: failingMediaConn{a}, initiator: "iqn.initiator-a", slot: "disc1"}
	if err := cn.scsi(make([]byte, 48), nil); err == nil {
		t.Fatal("expected write failure")
	}
	c.close()
	c = f.connect(t, "iqn.initiator-a", "disc1")
	c.changed()
	c.good()
}
