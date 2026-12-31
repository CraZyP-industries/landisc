package iscsi

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestWinNTDriverISCSIClientLive exercises the C99 RFC 3720 iSCSI initiator
// from drivers/winnt/landisc against a real LanDisc iSCSI server serving a
// raw MODE1/2352 image with a bad-EDC sector at LBA 2.
func TestWinNTDriverISCSIClientLive(t *testing.T) {
	gcc, err := exec.LookPath("gcc")
	if err != nil {
		t.Skip("gcc not installed; skipping C iSCSI client live integration test")
	}

	drvDir := filepath.Join("..", "..", "drivers", "winnt", "landisc")
	if _, err := os.Stat(filepath.Join(drvDir, "tests", "test_ntdrv.c")); err != nil {
		t.Fatalf("driver test source missing: %v", err)
	}

	dir := t.TempDir()
	bin := filepath.Join(dir, "test_ntdrv")
	build := exec.Command(gcc,
		"-std=c99", "-D_POSIX_C_SOURCE=200809L", "-Wall", "-Wextra", "-Werror", "-pthread",
		"-o", bin,
		filepath.Join(drvDir, "tests", "test_ntdrv.c"),
		filepath.Join(drvDir, "shared", "scsi_util.c"),
		filepath.Join(drvDir, "service", "iscsi_client.c"),
	)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("compile test_ntdrv: %v\n%s", err, out)
	}

	// Build a synthetic 8-sector MODE1/2352 BIN/CUE with bad EDC at LBA 2.
	var img, cooked []byte
	for i := 0; i < 8; i++ {
		s := rawMode1(i, byte(i*11))
		if i == 2 {
			s[300] ^= 0x55
		}
		img = append(img, s...)
		cooked = append(cooked, s[16:2064]...)
	}
	if err := os.WriteFile(filepath.Join(dir, "disc.bin"), img, 0o644); err != nil {
		t.Fatal(err)
	}
	cuePath := filepath.Join(dir, "disc.cue")
	cueText := "FILE \"disc.bin\" BINARY\n  TRACK 01 MODE1/2352\n    INDEX 01 00:00:00\n"
	if err := os.WriteFile(cuePath, []byte(cueText), 0o644); err != nil {
		t.Fatal(err)
	}
	isoPath := filepath.Join(dir, "disc.iso")
	if err := os.WriteFile(isoPath, cooked, 0o644); err != nil {
		t.Fatal(err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()

	srv := &Server{
		Slots: func() []Slot {
			return []Slot{{
				Name:       "disc1",
				ISOPath:    isoPath,
				Generation: 1,
				Loaded:     true,
				SourcePath: cuePath,
				Image:      "disc.cue",
			}}
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go srv.ListenAndServe(ctx, addr)

	// Wait for listener.
	for i := 0; i < 100; i++ {
		if c, err := net.DialTimeout("tcp", addr, 50*time.Millisecond); err == nil {
			c.Close()
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// 1. Run all C99 unit & mock-loopback protocol assertions.
	unitRun := exec.Command(bin)
	if out, err := unitRun.CombinedOutput(); err != nil {
		t.Fatalf("test_ntdrv unit suite failed: %v\n%s", err, out)
	} else {
		t.Logf("%s", out)
	}

	// 2. Run live RFC 3720 integration assertions against real LanDisc iSCSI server.
	run := exec.Command(bin, "--live", addr, "disc1")
	out, err := run.CombinedOutput()
	if err != nil {
		t.Fatalf("test_ntdrv --live failed: %v\n%s", err, out)
	}
	t.Logf("%s", out)
}
