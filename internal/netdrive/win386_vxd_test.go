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

// TestWin386VxDBuildAndLiveNetDrive builds LANDISC.386 (if MinGW is present),
// verifies its Windows 3.1 LE/DDB format, assembles WIN386CK.COM, runs the
// C99 multi-VM unit suite, and exercises Protected-Mode INT 2Fh 15xxh calls
// live over UDP against internal/netdrive.Server.
func TestWin386VxDBuildAndLiveNetDrive(t *testing.T) {
	drvDir := filepath.Join("..", "..", "drivers", "win3x", "landisc386")
	dir := t.TempDir()

	// 1. Build and verify LANDISC.386 if i686-w64-mingw32-gcc/ld and python3 are installed.
	if mingwCC, err := exec.LookPath("i686-w64-mingw32-gcc"); err == nil {
		if mingwLD, err := exec.LookPath("i686-w64-mingw32-ld"); err == nil {
			if py, err := exec.LookPath("python3"); err == nil {
				entryObj := filepath.Join(dir, "vxd386_entry.o")
				coreObj := filepath.Join(dir, "landisc386_core.o")
				pePath := filepath.Join(dir, "landisc386.pe")
				vxdPath := filepath.Join(dir, "LANDISC.386")

				if out, err := exec.Command(mingwCC, "-m32", "-c",
					filepath.Join(drvDir, "vxd", "vxd386_entry.S"), "-o", entryObj).CombinedOutput(); err != nil {
					t.Fatalf("assemble vxd386_entry.S: %v\n%s", err, out)
				}
				if out, err := exec.Command(mingwCC,
					"-std=c99", "-Os", "-m32", "-march=i386", "-ffreestanding",
					"-fno-builtin", "-fno-stack-protector", "-fno-pic", "-fno-pie",
					"-Wall", "-Wextra", "-Werror", "-c",
					filepath.Join(drvDir, "core", "landisc386_core.c"), "-o", coreObj).CombinedOutput(); err != nil {
					t.Fatalf("compile landisc386_core.c for VxD: %v\n%s", err, out)
				}
				if out, err := exec.Command(mingwLD, "-shared", "--image-base", "0x10000",
					"-T", filepath.Join(drvDir, "vxd", "vxd386.ld"),
					entryObj, coreObj, "-o", pePath).CombinedOutput(); err != nil {
					t.Fatalf("link landisc386.pe: %v\n%s", err, out)
				}
				if out, err := exec.Command(py,
					filepath.Join(drvDir, "vxd", "le386_pack.py"), pePath, vxdPath).CombinedOutput(); err != nil {
					t.Fatalf("pack LANDISC.386: %v\n%s", err, out)
				} else {
					t.Logf("%s", out)
				}
			}
		}
	}

	// 2. Assemble WIN386CK.COM if GNU as & ld are present.
	if asBin, err := exec.LookPath("as"); err == nil {
		if ldBin, err := exec.LookPath("ld"); err == nil {
			obj := filepath.Join(dir, "win386ck.o")
			com := filepath.Join(dir, "WIN386CK.COM")
			if out, err := exec.Command(asBin, "--32", filepath.Join(drvDir, "tools", "win386ck.S"), "-o", obj).CombinedOutput(); err != nil {
				t.Fatalf("assemble win386ck.S: %v\n%s", err, out)
			}
			if out, err := exec.Command(ldBin, "-m", "elf_i386", "--oformat", "binary", "-Ttext", "0x100", obj, "-o", com).CombinedOutput(); err != nil {
				t.Fatalf("link WIN386CK.COM: %v\n%s", err, out)
			}
			st, err := os.Stat(com)
			if err != nil || st.Size() < 100 {
				t.Fatalf("unexpected WIN386CK.COM size: %v", err)
			}
		}
	}

	gcc, err := exec.LookPath("gcc")
	if err != nil {
		t.Skip("gcc not installed; skipping Win386 VxD unit & live NetDrive test")
	}

	bin := filepath.Join(dir, "test_win386")
	build := exec.Command(gcc,
		"-std=c99", "-D_POSIX_C_SOURCE=200809L", "-Wall", "-Wextra", "-Werror",
		"-o", bin,
		filepath.Join(drvDir, "tests", "test_win386.c"),
		filepath.Join(drvDir, "core", "landisc386_core.c"),
	)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("compile test_win386: %v\n%s", err, out)
	}

	// 3. Run C99 multi-VM unit tests.
	if out, err := exec.Command(bin).CombinedOutput(); err != nil {
		t.Fatalf("test_win386 unit suite failed: %v\n%s", err, out)
	} else {
		t.Logf("%s", out)
	}

	// 4. Build a minimal 32-sector ISO 9660 image with volume "WIN386_LIVE".
	iso := make([]byte, 32*2048)
	pvd := iso[16*2048 : 17*2048]
	pvd[0] = 0x01
	copy(pvd[1:6], "CD001")
	pvd[6] = 0x01
	for i := 40; i < 72; i++ {
		pvd[i] = ' '
	}
	copy(pvd[40:], "WIN386_LIVE")
	binary.LittleEndian.PutUint32(pvd[80:], 32)
	binary.LittleEndian.PutUint16(pvd[128:], 2048)
	copy(iso[19*2048:], "LanDisc Win3.1 386Enh OK")

	isoPath := filepath.Join(dir, "win386.iso")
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
		t.Fatalf("test_win386 --live-netdrive failed: %v\n%s", err, out)
	}
	t.Logf("%s", out)
}
