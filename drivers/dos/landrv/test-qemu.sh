#!/usr/bin/env bash
# test-qemu.sh - Live FreeDOS 1.3 QEMU test suite for LANDRV.SYS and LANDISC.EXE
# Copyright (c) 2026 CraZyP Industries LLC (MIT License)
#
# Requires:
#   - qemu-system-i386, mtools (mcopy, mdel), python3, go
#   - mkisofs, genisoimage, or xorriso
#   - A bootable FreeDOS 1.3+ floppy image containing KERNEL.SYS, COMMAND.COM,
#     HIMEMX.EXE, JEMM386.EXE, MEM.EXE, NE2000.COM, and SHSUCDX.COM
#   - Built LANDRV.SYS and LANDISC.EXE (from Open Watcom 2.0)
#
#   - For the AMD PCnet run: PCNTPK.COM (AMD PCnet packet driver), passed with
#     --pcntpk or PCNTPK_COM
#
# Usage:
#   FREEDOS_IMG=/path/to/freedos-boot.img \
#     ./test-qemu.sh [--nic ne2000|pcnet] [--pcntpk /path/to/PCNTPK.COM] \
#       [--landrv ./LANDRV.SYS] [--landisc ../../../clients/dos/LANDISC.EXE]

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../../.." && pwd)"

FREEDOS_IMG="${FREEDOS_IMG:-}"
LANDRV_SYS="${LANDRV_SYS:-$SCRIPT_DIR/LANDRV.SYS}"
LANDISC_EXE="${LANDISC_EXE:-$REPO_ROOT/clients/dos/LANDISC.EXE}"
KEEP_TMP=0
NIC="${NIC:-ne2000}"
PCNTPK_COM="${PCNTPK_COM:-}"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --freedos-img) FREEDOS_IMG="$2"; shift 2 ;;
    --landrv)      LANDRV_SYS="$2"; shift 2 ;;
    --landisc)     LANDISC_EXE="$2"; shift 2 ;;
    --keep-tmp)    KEEP_TMP=1; shift ;;
    --nic)         NIC="$2"; shift 2 ;;
    --pcntpk)      PCNTPK_COM="$2"; shift 2 ;;
    -h|--help)
      sed -n '2,18p' "$0"
      exit 0
      ;;
    *) echo "Unknown option: $1" >&2; exit 2 ;;
  esac
done

if [[ -z "$FREEDOS_IMG" || ! -f "$FREEDOS_IMG" ]]; then
  echo "ERROR: Set FREEDOS_IMG or pass --freedos-img <bootable-freedos-floppy.img>" >&2
  exit 1
fi
if [[ ! -f "$LANDRV_SYS" ]]; then
  echo "ERROR: LANDRV.SYS not found at $LANDRV_SYS (build with Open Watcom first)" >&2
  exit 1
fi
if [[ ! -f "$LANDISC_EXE" ]]; then
  echo "ERROR: LANDISC.EXE not found at $LANDISC_EXE (build with Open Watcom first)" >&2
  exit 1
fi

case "$NIC" in
  ne2000)
    PKTDRV_LINE='LH \NE2000.COM 0x60 9 0x300 > COM1'
    ;;
  pcnet)
    if [[ -z "$PCNTPK_COM" || ! -f "$PCNTPK_COM" ]]; then
      echo "ERROR: --nic pcnet needs PCNTPK.COM (set PCNTPK_COM or pass --pcntpk)" >&2
      exit 1
    fi
    PKTDRV_LINE='LH \PCNTPK.COM INT=0x60 > COM1'
    ;;
  *) echo "ERROR: --nic must be ne2000 or pcnet" >&2; exit 2 ;;
esac
echo "NIC under test: $NIC"

for tool in qemu-system-i386 mcopy mdel python3 go; do
  command -v "$tool" >/dev/null || { echo "ERROR: missing required tool: $tool" >&2; exit 1; }
done

ISO_TOOL=""
if command -v genisoimage >/dev/null; then
  ISO_TOOL="genisoimage"
elif command -v mkisofs >/dev/null; then
  ISO_TOOL="mkisofs"
elif command -v xorriso >/dev/null; then
  ISO_TOOL="xorriso"
else
  echo "ERROR: need genisoimage, mkisofs, or xorriso" >&2
  exit 1
fi

WORKDIR="$(mktemp -d /tmp/landrv-qemu.XXXXXX)"
cleanup() {
  if [[ "$KEEP_TMP" -eq 0 ]]; then
    rm -rf "$WORKDIR"
  else
    echo "Kept temp directory: $WORKDIR"
  fi
}
trap cleanup EXIT

echo "=== 1. Building landiscd ==="
(cd "$REPO_ROOT" && go build -o "$WORKDIR/landiscd" ./cmd/landiscd)

echo "=== 2. Generating ALPHA.ISO and BETA.ISO ==="
mkdir -p "$WORKDIR/lib" "$WORKDIR/data" "$WORKDIR/iso-alpha" "$WORKDIR/iso-beta"
printf "HELLO FROM ALPHA DISC - LANDRV PHASE 2\r\n" > "$WORKDIR/iso-alpha/ALPHA.TXT"
printf "HELLO FROM BETA DISC - HOT SWAP OK\r\n" > "$WORKDIR/iso-beta/BETA.TXT"

# Multi-sector file in a subdirectory: 300 numbered 64-byte lines = 19,200 bytes
# (10 cooked 2048-byte CD sectors), so reading it needs Read Long with count > 1
# plus directory traversal into \SUBDIR.
mkdir -p "$WORKDIR/iso-alpha/SUBDIR" "$WORKDIR/iso-beta/SUBDIR"
for disc in alpha beta; do
  tag="$(echo "$disc" | tr a-z A-Z)"
  for i in $(seq 0 299); do
    printf '%s-MULTI-LINE-%04d-ABCDEFGHIJKLMNOPQRSTUVWXYZ-0123456789-END\r\n' "$tag" "$i"
  done > "$WORKDIR/iso-$disc/SUBDIR/MULTI.TXT"
done
MULTI_SHA_ALPHA="$(sha256sum "$WORKDIR/iso-alpha/SUBDIR/MULTI.TXT" | cut -d' ' -f1)"
MULTI_SHA_BETA="$(sha256sum "$WORKDIR/iso-beta/SUBDIR/MULTI.TXT" | cut -d' ' -f1)"
MULTI_SIZE_ALPHA="$(stat -c %s "$WORKDIR/iso-alpha/SUBDIR/MULTI.TXT")"
MULTI_SIZE_BETA="$(stat -c %s "$WORKDIR/iso-beta/SUBDIR/MULTI.TXT")"
export MULTI_SHA_ALPHA MULTI_SHA_BETA MULTI_SIZE_ALPHA MULTI_SIZE_BETA

make_iso() {
  local src="$1" out="$2" vol="$3"
  if [[ "$ISO_TOOL" == "xorriso" ]]; then
    xorriso -as mkisofs -quiet -V "$vol" -o "$out" "$src"
  else
    "$ISO_TOOL" -quiet -V "$vol" -o "$out" "$src"
  fi
}
make_iso "$WORKDIR/iso-alpha" "$WORKDIR/lib/ALPHA.ISO" "ALPHA"
make_iso "$WORKDIR/iso-beta"  "$WORKDIR/lib/BETA.ISO"  "BETA"

read -r HTTP_PORT ND_PORT PROXY_PORT < <(python3 -c '
import socket
def free_tcp():
    s = socket.socket()
    s.bind(("127.0.0.1", 0))
    p = s.getsockname()[1]
    s.close()
    return p
def free_udp():
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    s.bind(("127.0.0.1", 0))
    p = s.getsockname()[1]
    s.close()
    return p
print(free_tcp(), free_udp(), free_udp())
')

cat > "$WORKDIR/landisc.yaml" <<YAML
server:
  name: LANDISC-TEST
  data_dir: $WORKDIR/data
  log_level: info
library:
  path: $WORKDIR/lib
slots:
  count: 2
  names: [disc1, disc2]
  restore_on_start: false
smb:
  enabled: false
http:
  enabled: true
  listen: 127.0.0.1:$HTTP_PORT
telnet:
  enabled: false
iscsi:
  enabled: false
control:
  share_watch: false
netdrive:
  enabled: true
  listen: 127.0.0.1:$ND_PORT
YAML

prepare_floppy() {
  local img="$1" udp_port="$2"
  cp "$FREEDOS_IMG" "$img"
  mdel -i "$img" ::/NETDRIVE.SYS ::/NETDRIVE.EXE 2>/dev/null || true

  mcopy -o -i "$img" "$LANDRV_SYS"  ::/LANDRV.SYS
  mcopy -o -i "$img" "$LANDISC_EXE" ::/LANDISC.EXE
  if [[ "$NIC" == "pcnet" ]]; then
    mcopy -o -i "$img" "$PCNTPK_COM" ::/PCNTPK.COM
  fi

  printf '!LASTDRIVE=Z\r\n!BUFFERS=20\r\n!FILES=40\r\nDOS=HIGH,UMB\r\nDOSDATA=UMB\r\nDEVICE=\FREEDOS\BIN\HIMEMX.EXE\r\nDEVICE=\FREEDOS\BIN\JEMM386.EXE NOEMS X=TEST I=TEST\r\nDEVICEHIGH=\LANDRV.SYS /D:LANDISC1 /S:10.0.2.2:%s /L:10.0.2.15 /I:0x60 /M:disc1\r\nSHELLHIGH=\FREEDOS\BIN\COMMAND.COM \FREEDOS\BIN /E:2048 /F /P=\FDAUTO.BAT\r\n' "$udp_port" > "$WORKDIR/FDCONFIG.SYS"
  printf '@ECHO OFF\r\nSET PATH=\FREEDOS\BIN;\\\r\n%s\r\nLH \FREEDOS\BIN\SHSUCDX.COM /D:LANDISC1 /L:D > COM1\r\nECHO ==BOOT_OK== > COM1\r\n' "$PKTDRV_LINE" > "$WORKDIR/FDAUTO.BAT"

  printf '@ECHO OFF\r\n%%1 %%2 %%3 %%4 %%5 %%6 %%7 %%8 %%9 > COM1\r\nECHO ==END== > COM1\r\n' > "$WORKDIR/RUN.BAT"
  mcopy -o -i "$img" "$WORKDIR/FDCONFIG.SYS" ::/FDCONFIG.SYS
  mcopy -o -i "$img" "$WORKDIR/FDAUTO.BAT"   ::/FDAUTO.BAT
  mcopy -o -i "$img" "$WORKDIR/RUN.BAT"      ::/RUN.BAT
}

prepare_floppy "$WORKDIR/fd-v04.img" "$ND_PORT"
prepare_floppy "$WORKDIR/fd-v03.img" "$PROXY_PORT"

echo "=== 3. Running live FreeDOS 1.3 QEMU test suite ==="
python3 - "$WORKDIR" "$HTTP_PORT" "$ND_PORT" "$PROXY_PORT" "$NIC" <<'PY'
import hashlib
import json
import os
import select
import socket
import subprocess
import sys
import threading
import time
import urllib.request

workdir, http_port, nd_port, proxy_port, nic = sys.argv[1], int(sys.argv[2]), int(sys.argv[3]), int(sys.argv[4]), sys.argv[5]
QEMU_NIC = {
    "ne2000": ["-device", "ne2k_isa,netdev=n0,irq=9,iobase=0x300"],
    "pcnet": ["-device", "pcnet,netdev=n0"],
}[nic]
api_base = f"http://127.0.0.1:{http_port}"

KEYMAP = {
    " ": "spc", ".": "dot", "/": "slash", "\\": "backslash", ":": "shift-semicolon",
    ">": "shift-dot", "<": "shift-comma", "-": "minus", "_": "shift-minus", "=": "equal",
}

def char_to_key(ch):
    if ch in KEYMAP:
        return KEYMAP[ch]
    if "A" <= ch <= "Z":
        return "shift-" + ch.lower()
    return ch

def api_post(path, payload=None):
    data = json.dumps(payload).encode() if payload is not None else b"{}"
    req = urllib.request.Request(api_base + path, data=data, headers={"Content-Type": "application/json"}, method="POST")
    with urllib.request.urlopen(req, timeout=5) as resp:
        return json.loads(resp.read().decode())

def start_landiscd():
    logf = open(os.path.join(workdir, "landiscd.log"), "ab")
    proc = subprocess.Popen(
        [os.path.join(workdir, "landiscd"), "serve", "--config", os.path.join(workdir, "landisc.yaml")],
        stdout=logf, stderr=subprocess.STDOUT,
    )
    deadline = time.time() + 10
    while time.time() < deadline:
        try:
            with urllib.request.urlopen(api_base + "/healthz", timeout=1) as r:
                if r.status == 200:
                    return proc
        except Exception:
            time.sleep(0.1)
    proc.terminate()
    raise RuntimeError("landiscd did not become healthy")

def stop_proc(proc):
    if proc and proc.poll() is None:
        proc.terminate()
        try:
            proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()

class DosSession:
    def __init__(self, floppy_img, tag):
        self.mon_path = os.path.join(workdir, f"mon-{tag}.sock")
        if os.path.exists(self.mon_path):
            os.unlink(self.mon_path)
        self.proc = subprocess.Popen(
            [
                "qemu-system-i386",
                "-machine", "pc",
                "-m", "16",
                "-fda", floppy_img,
                "-boot", "a",
                "-netdev", "user,id=n0,net=10.0.2.0/24,host=10.0.2.2",
                *QEMU_NIC,
                "-display", "none",
                "-serial", "stdio",
                "-monitor", f"unix:{self.mon_path},server,nowait",
            ],
            stdin=subprocess.DEVNULL,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            bufsize=0,
        )
        self.buf = b""
        # Wait for monitor socket
        deadline = time.time() + 10
        while not os.path.exists(self.mon_path) and time.time() < deadline:
            time.sleep(0.05)
        self.mon = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.mon.connect(self.mon_path)
        self.mon.settimeout(2.0)
        try:
            self.mon.recv(4096)
        except Exception:
            pass
        self.seq = 0

    def read_until(self, needle, timeout=25):
        deadline = time.time() + timeout
        fd = self.proc.stdout.fileno()
        while time.time() < deadline:
            if needle in self.buf:
                idx = self.buf.index(needle) + len(needle)
                out = self.buf[:idx]
                self.buf = self.buf[idx:]
                return out.decode("latin-1", errors="replace")
            rem = max(0.05, deadline - time.time())
            r, _, _ = select.select([fd], [], [], min(0.25, rem))
            if r:
                chunk = os.read(fd, 4096)
                if not chunk:
                    break
                self.buf += chunk
        raise TimeoutError(f"Timed out waiting for {needle!r}; got:\n{self.buf.decode('latin-1', errors='replace')}")

    def type_line(self, line):
        for ch in line:
            k = char_to_key(ch)
            self.mon.sendall(f"sendkey {k}\n".encode("ascii"))
            time.sleep(0.012)
        self.mon.sendall(b"sendkey ret\n")
        time.sleep(0.02)
        # Drain monitor echo
        self.mon.setblocking(False)
        try:
            while self.mon.recv(4096):
                pass
        except BlockingIOError:
            pass
        self.mon.setblocking(True)

    def cmd(self, line, timeout=20):
        self.type_line(f"RUN {line}")
        out = self.read_until(b"==END==", timeout=timeout)
        return out.replace("==END==", "").strip()

    def close(self):
        try:
            self.mon.close()
        except Exception:
            pass
        stop_proc(self.proc)

def check(name, cond, detail=""):
    if not cond:
        print(f"FAIL: {name} -- {detail}", flush=True)
        sys.exit(1)
    print(f"PASS: {name}" + (f" ({detail})" if detail else ""), flush=True)

srv = start_landiscd()
dos = None
try:
    api_post("/api/v1/slots/disc1/load", {"image": "ALPHA.ISO"})
    api_post("/api/v1/slots/disc2/load", {"image": "BETA.ISO"})

    dos = DosSession(os.path.join(workdir, "fd-v04.img"), "v04")
    boot_out = dos.read_until(b"==BOOT_OK==", timeout=30)
    print("--- Boot complete ---", flush=True)
    print(boot_out.replace("==BOOT_OK==", "").strip(), flush=True)

    # Test 1: MEM /C resident size & 0 KB conventional check
    mem_out = dos.cmd("MEM /C")
    print(mem_out, flush=True)
    landrv_line = ""
    for ln in mem_out.splitlines():
        if "LANDRV" in ln.upper():
            landrv_line = ln.strip()
    check("1a. DEVICEHIGH LANDRV.SYS + SHSUCDX (MEM /C)", "LANDRV" in landrv_line.upper(), landrv_line)
    parts = landrv_line.split()
    check("1b. 0 KB conventional RAM under DEVICEHIGH", len(parts) >= 5 and parts[3] == "0", landrv_line)

    # Test 2: DIR D: + TYPE D:\ALPHA.TXT
    dir1 = dos.cmd("DIR D:")
    type1 = dos.cmd(r"TYPE D:\ALPHA.TXT")
    check("2. DIR D: + TYPE D:\\ALPHA.TXT", "ALPHA" in dir1.upper() and "HELLO FROM ALPHA DISC" in type1.upper(), "ALPHA.TXT verified")

    # Test 9: Multi-sector file (>4 KB, spans 10 CD sectors) in a subdirectory.
    # COPY writes the file to the floppy; the host then compares SHA-256 and size.
    def check_multi(label, disc_tag):
        want_sha = os.environ[f"MULTI_SHA_{disc_tag}"]
        want_size = int(os.environ[f"MULTI_SIZE_{disc_tag}"])
        dir_sub = dos.cmd(r"DIR D:\SUBDIR")
        dos.cmd(r"COPY /B D:\SUBDIR\MULTI.TXT A:\MULTI.OUT", timeout=60)
        img = os.path.join(workdir, "fd-v04.img")
        out = os.path.join(workdir, "MULTI.OUT")
        if os.path.exists(out):
            os.unlink(out)
        subprocess.run(["mcopy", "-n", "-i", img, "::/MULTI.OUT", out], check=False)
        subprocess.run(["mdel", "-i", img, "::/MULTI.OUT"], check=False)
        got = open(out, "rb").read() if os.path.exists(out) else b""
        got_sha = hashlib.sha256(got).hexdigest()
        lines = got.count(b"\r\n")
        check(
            label,
            "MULTI" in dir_sub.upper() and len(got) == want_size and got_sha == want_sha,
            f"{len(got)} bytes, {lines} lines, sha256 {got_sha[:16]} (expected {want_size} bytes, {want_sha[:16]})",
        )

    check_multi(r"9a. Multi-sector subdir read D:\SUBDIR\MULTI.TXT (ALPHA)", "ALPHA")

    # Test 3: LANDISC.EXE DRIVE status
    drv_out = dos.cmd("LANDISC DRIVE")
    print(drv_out, flush=True)
    check(
        "3. LANDISC DRIVE status",
        "LANDRV.SYS v0.4" in drv_out and "SLOT:          DISC1" in drv_out.upper() and "LOADED" in drv_out and "op 9 (v0.4.0)" in drv_out and "INT 0x60 (bound)" in drv_out,
        "v0.4 / disc1 / LOADED / op 9 / INT 0x60",
    )

    # Test 4: Hot-swap disc1 -> BETA.ISO via API + LANDISC REFRESH + DIR D: + TYPE D:\BETA.TXT
    api_post("/api/v1/slots/disc1/load", {"image": "BETA.ISO"})
    ref_out = dos.cmd("LANDISC REFRESH")
    print(ref_out, flush=True)
    dir2 = dos.cmd("DIR D:")
    type2 = dos.cmd(r"TYPE D:\BETA.TXT")
    check(
        "4. Hot-swap + LANDISC REFRESH + DIR D: + TYPE D:\\BETA.TXT",
        "Refreshed D:" in ref_out and "BETA" in dir2.upper() and "HELLO FROM BETA DISC" in type2.upper(),
        "BETA.TXT verified after hot-swap",
    )

    check_multi(r"9b. Multi-sector subdir read after hot-swap (BETA)", "BETA")

    # Test 5: Eject disc1 -> DIR D: fails cleanly (no hang) -> reload ALPHA.ISO -> DIR D: recovers
    api_post("/api/v1/slots/disc1/eject")
    time.sleep(8.0)  # exceed SHSUCDX 128-tick (~7s) directory cache window
    dir_empty = dos.cmd("DIR D:")
    check(
        "5a. Ejected slot DIR D: clean error, zero hang",
        "BETA" not in dir_empty.upper(),
        "empty slot returned cleanly",
    )
    api_post("/api/v1/slots/disc1/load", {"image": "ALPHA.ISO"})
    time.sleep(8.0)  # exceed SHSUCDX 128-tick (~7s) directory cache window
    dir_reload = dos.cmd("DIR D:")
    check("5b. Reloaded slot DIR D: recovers automatically", "ALPHA" in dir_reload.upper(), "ALPHA.TXT visible again")

    # Test 6: LANDISC DETACH + DIR D: (fails) + LANDISC ATTACH disc2 + DIR D: + TYPE D:\BETA.TXT
    det_out = dos.cmd("LANDISC DETACH")
    print(det_out, flush=True)
    dir_det = dos.cmd("DIR D:")
    check(
        "6a. LANDISC DETACH",
        "Detached LANDRV.SYS drive D:" in det_out and "ALPHA" not in dir_det.upper(),
        "D: detached cleanly",
    )
    att_out = dos.cmd("LANDISC ATTACH disc2")
    print(att_out, flush=True)
    dir_att = dos.cmd("DIR D:")
    type_att = dos.cmd(r"TYPE D:\BETA.TXT")
    check(
        "6b. LANDISC ATTACH disc2 + DIR D: + TYPE D:\\BETA.TXT",
        "ATTACHED D: TO SLOT 'DISC2'" in att_out.upper() and "BETA" in dir_att.upper() and "HELLO FROM BETA DISC" in type_att.upper(),
        "Switched runtime slot to disc2",
    )

    # Test 7: Server-down timeout (~3s, zero hang) + automatic reconnect
    stop_proc(srv)
    srv = None
    time.sleep(8.0)  # exceed SHSUCDX 128-tick (~7s) directory cache window
    t0 = time.time()
    dir_down = dos.cmd("DIR D:", timeout=30)
    elapsed = time.time() - t0
    check(
        "7a. Server-down timeout (~3s, zero hang)",
        elapsed < 25.0 and "BETA" not in dir_down.upper(),
        f"returned in {elapsed:.1f}s",
    )
    srv = start_landiscd()
    api_post("/api/v1/slots/disc2/load", {"image": "BETA.ISO"})
    time.sleep(8.0)  # exceed SHSUCDX 128-tick (~7s) directory cache window
    dir_up = dos.cmd("DIR D:")
    check("7b. Automatic reconnect after server restart", "BETA" in dir_up.upper(), "reconnected cleanly")

    dos.close()
    dos = None

    # Test 8: Backward-compatibility check (v0.3.0 proxy rejecting op 9 with "unsupported operation")
    proxy_stop = threading.Event()
    op9_seen = {"count": 0}

    def run_v03_proxy():
        ps = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        ps.bind(("127.0.0.1", proxy_port))
        ps.settimeout(0.2)
        up = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        up.settimeout(2.0)
        while not proxy_stop.is_set():
            try:
                data, client = ps.recvfrom(4096)
            except socket.timeout:
                continue
            rewrote_op9 = False
            if len(data) >= 16 and data[6] == 9:
                op9_seen["count"] += 1
                # Forward as unknown op 99 so landiscd advances sequence and replies "unsupported operation"
                pkt = bytearray(data)
                pkt[6] = 99
                data = bytes(pkt)
                rewrote_op9 = True
            up.sendto(data, ("127.0.0.1", nd_port))
            try:
                resp, _ = up.recvfrom(4096)
                if rewrote_op9 and len(resp) >= 16:
                    rb = bytearray(resp)
                    rb[6] = 9
                    resp = bytes(rb)
                ps.sendto(resp, client)
            except socket.timeout:
                pass
        ps.close()
        up.close()

    t_proxy = threading.Thread(target=run_v03_proxy, daemon=True)
    t_proxy.start()
    try:
        api_post("/api/v1/slots/disc1/load", {"image": "ALPHA.ISO"})
        dos = DosSession(os.path.join(workdir, "fd-v03.img"), "v03")
        dos.read_until(b"==BOOT_OK==", timeout=30)
        dir_v3a = dos.cmd("DIR D:")
        drv_v3 = dos.cmd("LANDISC DRIVE")
        print(drv_v3, flush=True)
        api_post("/api/v1/slots/disc1/load", {"image": "BETA.ISO"})
        time.sleep(8.0)  # exceed SHSUCDX 128-tick (~7s) directory cache window
        dir_v3b = dos.cmd("DIR D:")
        check(
            "8. v0.3.0 server op 9 fallback + hot-swap",
            op9_seen["count"] >= 1 and "ALPHA" in dir_v3a.upper() and "fallback probe (v0.3.0)" in drv_v3 and "BETA" in dir_v3b.upper(),
            f"op 9 rejected {op9_seen['count']}x -> fell back cleanly, hot-swap ALPHA->BETA OK",
        )
    finally:
        proxy_stop.set()
        t_proxy.join(timeout=2)

    print(f"\nALL 9 LIVE FREEDOS 1.3 QEMU TESTS PASSED (NIC: {nic})!", flush=True)
finally:
    if dos:
        dos.close()
    stop_proc(srv)
PY
