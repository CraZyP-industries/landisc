package iscsi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type audioClient struct {
	*mmcClient
	srv *Server
	mu  sync.Mutex
	now time.Time
}

func (a *audioClient) advance(d time.Duration) {
	a.mu.Lock()
	a.now = a.now.Add(d)
	a.mu.Unlock()
}

func audioSector(fill byte) []byte {
	s := bytes.Repeat([]byte{fill}, 2352)
	return s
}

// writeCCD writes a CloneCD descriptor with the given tracks
// (number, control, start LBA) and lead-out.
func writeCCD(tracks [][3]int, leadOut int) string {
	var b bytes.Buffer
	b.WriteString("[CloneCD]\nVersion=3\n")
	n := 0
	entry := func(point, ctl, pmin, psec, pframe, plba int) {
		fmt.Fprintf(&b, "[Entry %d]\nSession=1\nPoint=0x%02x\nADR=0x01\nControl=0x%02x\nPMin=%d\nPSec=%d\nPFrame=%d\nPLBA=%d\n", n, point, ctl, pmin, psec, pframe, plba)
		n++
	}
	entry(0xa0, tracks[0][1], 0, tracks[0][0], 0, 0)
	entry(0xa1, tracks[len(tracks)-1][1], 0, tracks[len(tracks)-1][0], 0, 0)
	lo := leadOut + 150
	entry(0xa2, tracks[len(tracks)-1][1], lo/4500, (lo/75)%60, lo%75, leadOut)
	for _, t := range tracks {
		m := t[2] + 150
		entry(t[0], t[1], m/4500, (m/75)%60, m%75, t[2])
		mode := 0
		if t[1]&4 != 0 {
			mode = 1
		}
		fmt.Fprintf(&b, "[TRACK %d]\nMODE=%d\n", t[0], mode)
	}
	return b.String()
}

type audioImage struct {
	kind   string // "cue", "multifile", "ccd", "mds"
	tracks [][3]int
	n      int
}

// buildAudioImage writes a synthetic image and returns its descriptor path
// and the cooked disc.iso contents (2048 bytes per sector).
func buildAudioImage(t *testing.T, im audioImage) (string, []byte) {
	t.Helper()
	dir := t.TempDir()
	var raw []byte
	isAudio := func(lba int) bool {
		a := false
		for _, tr := range im.tracks {
			if lba >= tr[2] {
				a = tr[1]&4 == 0
			}
		}
		return a
	}
	var cooked []byte
	for i := 0; i < im.n; i++ {
		if isAudio(i) {
			raw = append(raw, audioSector(byte(0x10+i))...)
			cooked = append(cooked, bytes.Repeat([]byte{byte(0x10 + i)}, 2048)...)
		} else {
			s := rawMode1(i, byte(i))
			raw = append(raw, s...)
			cooked = append(cooked, s[16:2064]...)
		}
	}
	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	msf := func(f int) string { return fmt.Sprintf("%02d:%02d:%02d", f/4500, (f/75)%60, f%75) }
	modeName := func(ctl int) string {
		if ctl&4 == 0 {
			return "AUDIO"
		}
		return "MODE1/2352"
	}
	switch im.kind {
	case "cue":
		write("d.bin", raw)
		cue := "FILE \"d.bin\" BINARY\n"
		for _, tr := range im.tracks {
			cue += fmt.Sprintf("  TRACK %02d %s\n    INDEX 01 %s\n", tr[0], modeName(tr[1]), msf(tr[2]))
		}
		return write("d.cue", []byte(cue)), cooked
	case "multifile":
		// One FILE per track; INDEX times are relative to each file.
		cue := ""
		prev := 0
		for i, tr := range im.tracks {
			end := im.n
			if i+1 < len(im.tracks) {
				end = im.tracks[i+1][2]
			}
			name := fmt.Sprintf("t%02d.bin", tr[0])
			write(name, raw[prev*2352:end*2352])
			cue += fmt.Sprintf("FILE \"%s\" BINARY\n  TRACK %02d %s\n    INDEX 01 00:00:00\n", name, tr[0], modeName(tr[1]))
			prev = end
		}
		return write("d.cue", []byte(cue)), cooked
	case "ccd":
		write("d.img", raw)
		return write("d.ccd", []byte(writeCCD(im.tracks, im.n))), cooked
	case "mds":
		write("d.mdf", raw)
		return write("d.mds", buildMDS(im.tracks, im.n)), cooked
	}
	t.Fatalf("unknown kind %s", im.kind)
	return "", nil
}

// buildMDS writes a minimal Alcohol 120% descriptor with 2352-byte sectors.
func buildMDS(tracks [][3]int, n int) []byte {
	b := make([]byte, 0x58+0x18+len(tracks)*0x50)
	copy(b, "MEDIA DESCRIPTOR")
	binary.LittleEndian.PutUint16(b[0x14:], 1)
	binary.LittleEndian.PutUint32(b[0x50:], 0x58)
	so := 0x58
	b[so+0x0a] = byte(len(tracks))
	binary.LittleEndian.PutUint32(b[so+0x14:], uint32(so+0x18))
	for i, tr := range tracks {
		o := so + 0x18 + i*0x50
		b[o] = 0xaa
		if tr[1]&4 == 0 {
			b[o] = 0xa9
		}
		b[o+2] = byte(tr[1])
		b[o+4] = byte(tr[0])
		binary.LittleEndian.PutUint16(b[o+0x10:], 2352)
		binary.LittleEndian.PutUint32(b[o+0x24:], uint32(tr[2]))
		binary.LittleEndian.PutUint64(b[o+0x28:], uint64(tr[2]*2352))
	}
	return b
}

func newAudioClient(t *testing.T, im audioImage) *audioClient {
	t.Helper()
	src, cooked := buildAudioImage(t, im)
	iso := filepath.Join(filepath.Dir(src), "disc.iso")
	if err := os.WriteFile(iso, cooked, 0o644); err != nil {
		t.Fatal(err)
	}
	ac := &audioClient{now: time.Unix(1000, 0)}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	srv := &Server{Slots: func() []Slot {
		return []Slot{{Name: "disc1", ISOPath: iso, Generation: 1, Loaded: true, SourcePath: src, Image: filepath.Base(src)}}
	}}
	srv.clock = func() time.Time {
		ac.mu.Lock()
		defer ac.mu.Unlock()
		return ac.now
	}
	ac.srv = srv
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go srv.ListenAndServe(ctx, addr)
	var c net.Conn
	for i := 0; i < 100; i++ {
		if c, err = net.Dial("tcp", addr); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	ac.mmcClient = &mmcClient{t: t, gen: 1, loaded: true, iso: iso, c: c, r: bufio.NewReader(c)}
	login(t, c, ac.r, "InitiatorName=iqn.audiotest\x00SessionType=Normal\x00TargetName=iqn.2026-12.productions.crazyp.landisc:disc1\x00")
	ac.cmd([]byte{0x00, 0, 0, 0, 0, 0}, 0)
	return ac
}

// subPos returns audio status, track and absolute LBA from READ SUB-CHANNEL format 1.
func subPos(t *testing.T, a *audioClient) (status, track byte, lba int64) {
	t.Helper()
	h, d := a.cmd([]byte{0x42, 0, 0x40, 0x01, 0, 0, 0, 0, 16, 0}, 16)
	if h[3] != statusGood || len(d) < 16 {
		t.Fatalf("READ SUB-CHANNEL status %x len %d", h[3], len(d))
	}
	return d[1], d[6], int64(binary.BigEndian.Uint32(d[8:12]))
}

func play10(start uint32, n uint16) []byte {
	c := make([]byte, 10)
	c[0] = 0x45
	binary.BigEndian.PutUint32(c[2:6], start)
	binary.BigEndian.PutUint16(c[7:9], n)
	return c
}

var mixedTracks = [][3]int{{1, 4, 0}, {2, 0, 20}, {3, 0, 95}}
var audioTracks = [][3]int{{1, 0, 0}, {2, 0, 75}, {3, 0, 150}}

func TestAudioTOCControlBits(t *testing.T) {
	for _, kind := range []string{"cue", "multifile", "ccd", "mds"} {
		for _, tc := range []struct {
			name   string
			tracks [][3]int
		}{{"mixed", mixedTracks}, {"audio", audioTracks}} {
			t.Run(kind+"/"+tc.name, func(t *testing.T) {
				a := newAudioClient(t, audioImage{kind: kind, tracks: tc.tracks, n: 225})
				h, d := a.cmd([]byte{0x43, 0, 0, 0, 0, 0, 0, 0, 100, 0}, 100)
				if h[3] != statusGood {
					t.Fatalf("READ TOC status %x", h[3])
				}
				if d[2] != 1 || d[3] != 3 {
					t.Fatalf("first/last track %d/%d", d[2], d[3])
				}
				for i, tr := range tc.tracks {
					o := 4 + 8*i
					if got := d[o+1] & 0x0f; got != byte(tr[1]) {
						t.Errorf("track %d control %x, want %x", tr[0], got, tr[1])
					}
					if d[o+2] != byte(tr[0]) || binary.BigEndian.Uint32(d[o+4:o+8]) != uint32(tr[2]) {
						t.Errorf("track %d number/start mismatch: %x", tr[0], d[o:o+8])
					}
				}
				if binary.BigEndian.Uint32(d[4+8*3+4:4+8*3+8]) != 225 {
					t.Errorf("lead-out %d", binary.BigEndian.Uint32(d[4+8*3+4:4+8*3+8]))
				}
			})
		}
	}
}

func TestReadCDAudioSectorsAndRead10Refusal(t *testing.T) {
	a := newAudioClient(t, audioImage{kind: "cue", tracks: mixedTracks, n: 225})
	// READ CD with user data returns the whole 2352-byte CD-DA sector.
	h, d := a.cmd([]byte{0xbe, 0x04, 0, 0, 0, 30, 0, 0, 1, 0x10, 0, 0}, 2352)
	if h[3] != statusGood || !bytes.Equal(d, audioSector(byte(0x10+30))) {
		t.Fatalf("READ CD audio sector: status %x len %d", h[3], len(d))
	}
	// READ(10) of an audio sector is refused.
	h, d = a.cmd(read10(30, 1), 2048)
	if k, asc, _ := checkSense(t, h, d); k != 5 || asc != 0x64 {
		t.Fatalf("READ(10) audio sense %x/%x", k, asc)
	}
	// A read that runs from data into audio is refused too.
	h, d = a.cmd(read10(19, 2), 4096)
	if k, asc, _ := checkSense(t, h, d); k != 5 || asc != 0x64 {
		t.Fatalf("READ(10) crossing sense %x/%x", k, asc)
	}
	// Data track still reads.
	h, _ = a.cmd(read10(5, 1), 2048)
	if h[3] != statusGood {
		t.Fatalf("READ(10) data status %x", h[3])
	}
}

func TestPlayAudioStatusEmulation(t *testing.T) {
	a := newAudioClient(t, audioImage{kind: "cue", tracks: mixedTracks, n: 225})
	if st, _, _ := subPos(t, a); st != audioStopped {
		t.Fatalf("initial status %x", st)
	}
	// Play track 2 (LBA 20..94) with PLAY AUDIO (10).
	if h, _ := a.cmd(play10(20, 75), 0); h[3] != statusGood {
		t.Fatalf("PLAY AUDIO (10) status %x", h[3])
	}
	st, tr, lba := subPos(t, a)
	if st != audioPlaying || tr != 2 || lba != 20 {
		t.Fatalf("at start: status %x track %d lba %d", st, tr, lba)
	}
	a.advance(time.Second)
	// Track 2 is exactly one second long, so playback has just completed.
	if st, _, _ = subPos(t, a); st != audioCompleted {
		t.Fatalf("after 1 s: status %x", st)
	}
	// Play it again and pause halfway.
	a.cmd(play10(20, 75), 0)
	a.advance(500 * time.Millisecond)
	if st, _, lba = subPos(t, a); st != audioPlaying || lba != 20+37 {
		t.Fatalf("halfway: status %x lba %d", st, lba)
	}
	// Pause.
	if h, _ := a.cmd([]byte{0x4b, 0, 0, 0, 0, 0, 0, 0, 0, 0}, 0); h[3] != statusGood {
		t.Fatal("pause failed")
	}
	a.advance(5 * time.Second)
	if st, _, lba = subPos(t, a); st != audioPaused || lba != 57 {
		t.Fatalf("paused: status %x lba %d", st, lba)
	}
	// Resume, then let it run past the end.
	a.cmd([]byte{0x4b, 0, 0, 0, 0, 0, 0, 0, 1, 0}, 0)
	a.advance(100 * time.Millisecond)
	if st, _, lba = subPos(t, a); st != audioPlaying || lba != 57+7 {
		t.Fatalf("resumed: status %x lba %d", st, lba)
	}
	a.advance(2 * time.Second)
	if st, _, _ = subPos(t, a); st != audioCompleted {
		t.Fatalf("completed: status %x", st)
	}
	// STOP PLAY/SCAN.
	a.cmd(play10(100, 50), 0)
	a.cmd([]byte{0x4e, 0, 0, 0, 0, 0, 0, 0, 0, 0}, 0)
	if st, _, _ = subPos(t, a); st != audioStopped {
		t.Fatalf("stopped: status %x", st)
	}
}

func TestPlayAudioMSFAnd12(t *testing.T) {
	a := newAudioClient(t, audioImage{kind: "ccd", tracks: audioTracks, n: 225})
	msf := func(lba int) [3]byte {
		f := lba + 150
		return [3]byte{byte(f / 4500), byte((f / 75) % 60), byte(f % 75)}
	}
	s, e := msf(75), msf(150)
	h, d := a.cmd([]byte{0x47, 0, 0, s[0], s[1], s[2], e[0], e[1], e[2], 0}, 0)
	if h[3] != statusGood {
		t.Fatalf("PLAY AUDIO MSF status %x %x", h[3], d)
	}
	a.advance(500 * time.Millisecond)
	if st, tr, lba := subPos(t, a); st != audioPlaying || tr != 2 || lba != 75+37 {
		t.Fatalf("MSF play: status %x track %d lba %d", st, tr, lba)
	}
	// End FF:FF:FF plays to the end of the disc.
	a.cmd([]byte{0x47, 0, 0, s[0], s[1], s[2], 0xff, 0xff, 0xff, 0}, 0)
	a.advance(1900 * time.Millisecond)
	if st, _, _ := subPos(t, a); st != audioPlaying {
		t.Fatalf("play to end stopped early: %x", st)
	}
	a.advance(200 * time.Millisecond)
	if st, _, _ := subPos(t, a); st != audioCompleted {
		t.Fatalf("play to end not completed: %x", st)
	}
	// PLAY AUDIO (12).
	c := make([]byte, 12)
	c[0] = 0xa5
	binary.BigEndian.PutUint32(c[2:6], 150)
	binary.BigEndian.PutUint32(c[6:10], 75)
	a.cmd(c, 0)
	if st, tr, lba := subPos(t, a); st != audioPlaying || tr != 3 || lba != 150 {
		t.Fatalf("PLAY AUDIO (12): status %x track %d lba %d", st, tr, lba)
	}
	// PLAY AUDIO TRACK INDEX: track 1 through track 1.
	a.cmd([]byte{0x48, 0, 0, 0, 1, 1, 0, 1, 0, 0}, 0)
	a.advance(time.Second)
	if st, tr, _ := subPos(t, a); st != audioCompleted || tr != 1 {
		t.Fatalf("TRACK INDEX: status %x track %d", st, tr)
	}
	// Out of range.
	h, d = a.cmd(play10(1000, 1), 0)
	if k, asc, _ := checkSense(t, h, d); k != 5 || asc != 0x21 {
		t.Fatalf("out of range sense %x/%x", k, asc)
	}
}
