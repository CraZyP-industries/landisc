package netdrive

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestClassicMacCDDriverIntegration compiles and runs the Classic Mac OS
// CD-ROM driver C unit tests and exercises its protocol/driver core over live
// UDP against a real LanDisc NetDrive server (mount, read + SHA-256 verify,
// and hot-swap to a second disc).
func TestClassicMacCDDriverIntegration(t *testing.T) {
	if _, err := exec.LookPath("gcc"); err != nil {
		t.Skip("gcc not available; skipping Classic Mac CD-ROM C driver tests")
	}

	drvDir := filepath.Join("..", "..", "drivers", "classic-mac", "landisccd")
	tmp := t.TempDir()

	// 1. Build and run the C unit test suite.
	unitBin := filepath.Join(tmp, "test_cd_driver")
	cmd := exec.Command("gcc", "-std=c99", "-O2", "-Wall", "-Wextra", "-Werror",
		"-o", unitBin,
		filepath.Join(drvDir, "test_cd_driver.c"),
		filepath.Join(drvDir, "cd_core.c"),
		filepath.Join(drvDir, "nd_proto.c"),
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compile test_cd_driver: %v\n%s", err, out)
	}
	if out, err := exec.Command(unitBin).CombinedOutput(); err != nil {
		t.Fatalf("run test_cd_driver: %v\n%s", err, out)
	}

	// 2. Build the POSIX UDP probe wrapping cd_core.c + nd_proto.c.
	probeBin := filepath.Join(tmp, "landisccd_probe")
	cmd = exec.Command("gcc", "-std=c99", "-O2", "-Wall", "-Wextra", "-Werror",
		"-o", probeBin,
		filepath.Join(drvDir, "landisccd_probe.c"),
		filepath.Join(drvDir, "cd_core.c"),
		filepath.Join(drvDir, "nd_proto.c"),
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compile landisccd_probe: %v\n%s", err, out)
	}

	// 3. Create two synthetic 2048-byte-aligned disc images (Disc A & Disc B).
	discA := make([]byte, 16*2048)
	discB := make([]byte, 8*2048)
	for i := range discA {
		discA[i] = byte((i*31 + 3) & 0xff)
	}
	for i := range discB {
		discB[i] = byte((i*17 + 9) & 0xff)
	}
	pathA := filepath.Join(tmp, "disc-a.iso")
	pathB := filepath.Join(tmp, "disc-b.iso")
	if err := os.WriteFile(pathA, discA, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pathB, discB, 0644); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	curSlot := Slot{Name: "disc1", Path: pathA, Generation: 1, Loaded: true}

	srv := &Server{
		Listen: "127.0.0.1:0",
		Slots: func() []Slot {
			mu.Lock()
			defer mu.Unlock()
			return []Slot{curSlot}
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.ListenAndServe(ctx, "127.0.0.1:0") }()

	deadline := time.Now().Add(3 * time.Second)
	for srv.Addr() == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if srv.Addr() == nil {
		t.Fatal("netdrive server did not bind")
	}
	ua := srv.Addr().(*net.UDPAddr)

	// 4. Mount & read Disc A through the C driver over real UDP, verify SHA-256.
	outA := filepath.Join(tmp, "read-a.iso")
	out, err := exec.Command(probeBin, "127.0.0.1", fmt.Sprintf("%d", ua.Port), "disc1", outA).CombinedOutput()
	if err != nil {
		t.Fatalf("probe Disc A: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "sectors=16 gen=1") {
		t.Fatalf("unexpected Disc A probe output: %s", out)
	}
	gotA, err := os.ReadFile(outA)
	if err != nil {
		t.Fatal(err)
	}
	if sha256.Sum256(gotA) != sha256.Sum256(discA) || !bytes.Equal(gotA, discA) {
		t.Fatalf("Disc A SHA-256 mismatch")
	}

	// 5. Swap to Disc B and verify generation + SHA-256.
	mu.Lock()
	curSlot = Slot{Name: "disc1", Path: pathB, Generation: 2, Loaded: true}
	mu.Unlock()

	outB := filepath.Join(tmp, "read-b.iso")
	out, err = exec.Command(probeBin, "127.0.0.1", fmt.Sprintf("%d", ua.Port), "disc1", outB).CombinedOutput()
	if err != nil {
		t.Fatalf("probe Disc B: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "sectors=8 gen=2") {
		t.Fatalf("unexpected Disc B probe output: %s", out)
	}
	gotB, err := os.ReadFile(outB)
	if err != nil {
		t.Fatal(err)
	}
	if sha256.Sum256(gotB) != sha256.Sum256(discB) || !bytes.Equal(gotB, discB) {
		t.Fatalf("Disc B SHA-256 mismatch")
	}
}
