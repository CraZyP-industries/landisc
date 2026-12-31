package iscsi

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAudioStreamSnapshotControlAndModePage0E(t *testing.T) {
	dir := t.TempDir()
	raw := make([]byte, 150*2352)
	for i := 0; i < 150; i++ {
		raw[i*2352] = byte(i)
	}
	if err := os.WriteFile(filepath.Join(dir, "cd.bin"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	cuePath := filepath.Join(dir, "cd.cue")
	if err := os.WriteFile(cuePath, []byte("FILE \"cd.bin\" BINARY\n  TRACK 01 AUDIO\n    INDEX 01 00:00:00\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	srv := &Server{
		clock: func() time.Time { return now },
		Slots: func() []Slot {
			return []Slot{{Name: "disc1", ISOPath: cuePath, SourcePath: cuePath, Generation: 1, Loaded: true}}
		},
	}

	// Play sectors [0, 150) -> after 1 second (75 sectors), position must be 75 (1000 ms).
	snap, err := srv.SetAudioControl("disc1", "play", 0, 150, nil, nil)
	if err != nil || snap.Status != "playing" || snap.PositionLBA != 0 {
		t.Fatalf("play snap=%+v err=%v", snap, err)
	}
	now = now.Add(time.Second)
	snap, ok := srv.AudioSnapshot("disc1")
	if !ok || snap.PositionLBA != 75 || snap.PositionMS != 1000 {
		t.Fatalf("after 1s snap=%+v ok=%v", snap, ok)
	}

	// Update volume via control
	vl, vr := byte(0x80), byte(0x40)
	snap, err = srv.SetAudioControl("disc1", "volume", 0, 0, &vl, &vr)
	if err != nil || snap.VolumeLeft != 0x80 || snap.VolumeRight != 0x40 {
		t.Fatalf("volume snap=%+v err=%v", snap, err)
	}

	// Pause at 1s, advance clock 5s -> position stays 75
	snap, err = srv.SetAudioControl("disc1", "pause", 0, 0, nil, nil)
	if err != nil || snap.Status != "paused" || snap.PositionLBA != 75 {
		t.Fatalf("pause snap=%+v err=%v", snap, err)
	}
	now = now.Add(5 * time.Second)
	snap, _ = srv.AudioSnapshot("disc1")
	if snap.PositionLBA != 75 {
		t.Fatalf("paused position drifted to %d", snap.PositionLBA)
	}

	// Stream raw PCM for sectors [10, 12) -> 2 * 2352 bytes, bit-exact
	var pcm bytes.Buffer
	n, err := srv.StreamAudioPCM("disc1", 10, 12, false, &pcm)
	if err != nil || n != 2*2352 || pcm.Bytes()[0] != 10 || pcm.Bytes()[2352] != 11 {
		t.Fatalf("pcm stream n=%d err=%v b0=%d", n, err, pcm.Bytes()[0])
	}

	// Stream WAV for sectors [10, 12) -> 44 + 2 * 2352 bytes
	var wav bytes.Buffer
	n, err = srv.StreamAudioPCM("disc1", 10, 12, true, &wav)
	if err != nil || n != 44+2*2352 || string(wav.Bytes()[0:4]) != "RIFF" {
		t.Fatalf("wav stream n=%d err=%v", n, err)
	}
}
