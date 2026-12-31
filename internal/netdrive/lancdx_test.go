package netdrive

import (
	"context"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestWin3xLANCDXBuildAndLiveNetDrive assembles LANCDX.COM/WIN3XCHK.COM with
// GNU as/ld, runs the C99 ISO 9660 / MSCDEX unit suite, and verifies the C99
// core reading an ISO 9660 image live over UDP from internal/netdrive.Server.
func TestWin3xLANCDXBuildAndLiveNetDrive(t *testing.T) {
	drvDir := filepath.Join("..", "..", "drivers", "win3x", "lancdx")
	dir := t.TempDir()

	// 1. Assemble 16-bit x86 LANCDX.COM and WIN3XCHK.COM if GNU as & ld are present.
	if asBin, err := exec.LookPath("as"); err == nil {
		if ldBin, err := exec.LookPath("ld"); err == nil {
			for _, name := range []string{"lancdx", "win3xchk"} {
				obj := filepath.Join(dir, name+".o")
				com := filepath.Join(dir, name+".com")
				if out, err := exec.Command(asBin, "--32", filepath.Join(drvDir, "asm", name+".S"), "-o", obj).CombinedOutput(); err != nil {
					t.Fatalf("assemble %s.S: %v\n%s", name, err, out)
				}
				if out, err := exec.Command(ldBin, "-m", "elf_i386", "--oformat", "binary", "-Ttext", "0x100", obj, "-o", com).CombinedOutput(); err != nil {
					t.Fatalf("link %s.com: %v\n%s", name, err, out)
				}
				st, err := os.Stat(com)
				if err != nil || st.Size() < 100 {
					t.Fatalf("unexpected %s.com size: %v", name, err)
				}
			}
		}
	}

	gcc, err := exec.LookPath("gcc")
	if err != nil {
		t.Skip("gcc not installed; skipping C99 unit & live NetDrive test")
	}

	bin := filepath.Join(dir, "test_lancdx")
	build := exec.Command(gcc,
		"-std=c99", "-D_POSIX_C_SOURCE=200809L", "-Wall", "-Wextra", "-Werror",
		"-o", bin,
		filepath.Join(drvDir, "tests", "test_lancdx.c"),
		filepath.Join(drvDir, "core", "lancdx_core.c"),
	)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("compile test_lancdx: %v\n%s", err, out)
	}

	// 2. Run C99 ISO 9660 / bad-sector / hot-swap unit tests.
	if out, err := exec.Command(bin).CombinedOutput(); err != nil {
		t.Fatalf("test_lancdx unit suite failed: %v\n%s", err, out)
	} else {
		t.Logf("%s", out)
	}

	// 3. Build a minimal 32-sector ISO 9660 image with volume "WIN3X_TEST" and /HELLO.TXT.
	iso := make([]byte, 32*2048)
	pvd := iso[16*2048 : 17*2048]
	pvd[0] = 0x01
	copy(pvd[1:6], "CD001")
	pvd[6] = 0x01
	for i := 40; i < 72; i++ {
		pvd[i] = ' '
	}
	copy(pvd[40:], "WIN3X_TEST")
	binary.LittleEndian.PutUint32(pvd[80:], 32)
	binary.LittleEndian.PutUint16(pvd[128:], 2048)
	pvd[156] = 34
	binary.LittleEndian.PutUint32(pvd[156+2:], 18)
	binary.LittleEndian.PutUint32(pvd[156+10:], 2048)
	pvd[156+25] = 0x02
	pvd[156+32] = 1

	root := iso[18*2048 : 19*2048]
	content := "LanDisc Win3.x NetDrive OK"
	name := "HELLO.TXT;1"
	recLen := byte(33 + len(name) + ((33 + len(name)) & 1))
	root[0] = recLen
	binary.LittleEndian.PutUint32(root[2:], 19)
	binary.LittleEndian.PutUint32(root[10:], uint32(len(content)))
	root[32] = byte(len(name))
	copy(root[33:], name)
	copy(iso[19*2048:], content)

	isoPath := filepath.Join(dir, "win3x.iso")
	if err := os.WriteFile(isoPath, iso, 0o644); err != nil {
		t.Fatal(err)
	}

	srv := &Server{
		Slots: func() []Slot {
			return []Slot{{Name: "disc1", Path: isoPath, Generation: 1, Loaded: true}}
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go srv.ListenAndServe(ctx, "127.0.0.1:0")

	var addr string
	for i := 0; i < 100; i++ {
		if a := srv.Addr(); a != nil {
			addr = a.String()
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if addr == "" {
		t.Fatal("netdrive server did not bind")
	}

	out, err := exec.Command(bin, "--live-netdrive", addr, "disc1").CombinedOutput()
	if err != nil {
		t.Fatalf("test_lancdx --live-netdrive failed: %v\n%s", err, out)
	}
	t.Logf("%s", out)
}
