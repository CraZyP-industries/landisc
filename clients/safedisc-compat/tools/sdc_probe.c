/*
 * LanDisc SafeDisc compatibility shim (EXPERIMENTAL) - test program.
 *
 * sdc-probe.exe is OUR OWN program. It is not a game and contains no
 * SafeDisc code. It makes the same kind of driver requests a SafeDisc game
 * is documented to make: it opens the secdrv device and sends IOCTL
 * 0xCA002813 with TYPE 0x96, 0x97 and 0x98, then prints what came back.
 *
 * The device path is not confirmed by the written sources we used, so the
 * program tries the usual form \\.\<service name> and reports the result.
 *
 * On a PC without the driver (Windows 10/11), the open is expected to fail.
 * That failure is still useful: with the observer loaded, the log should
 * show each request.
 *
 * MIT License. Copyright (c) 2026 CraZyP Industries LLC.
 */
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <stdio.h>
#include <string.h>

#include "sdc_protocol.h"

static void dump(const char *label, const unsigned char *b, DWORD n)
{
    DWORD i;
    printf("    %s (%lu bytes):", label, (unsigned long)n);
    for (i = 0; i < n && i < 64; i++) printf(" %02x", b[i]);
    printf("\n");
}

static void send_type(HANDLE h, uint32_t type)
{
    unsigned char in[64], out[64];
    DWORD ret = 0;
    BOOL ok;
    DWORD err;
    sdc_request r;

    memset(in, 0, sizeof in);
    memset(out, 0xCC, sizeof out);
    /* TYPE at offset 4, little-endian. Other fields are zero because their
     * meaning is not documented in the sources we used. */
    in[SDC_TYPE_OFFSET] = (unsigned char)(type & 0xff);
    in[SDC_TYPE_OFFSET + 1] = (unsigned char)((type >> 8) & 0xff);

    sdc_classify(SDC_IOCTL_SECDRV, in, sizeof in, &r);
    printf("  request TYPE 0x%02lx -> %s\n", (unsigned long)type, sdc_kind_name(r.kind));
    ok = DeviceIoControl(h, SDC_IOCTL_SECDRV, in, sizeof in, out, sizeof out, &ret, NULL);
    err = ok ? 0 : GetLastError();
    printf("    DeviceIoControl: %s, error %lu, bytes returned %lu\n", ok ? "ok" : "failed",
           (unsigned long)err, (unsigned long)ret);
    dump("out", out, sizeof out);
}

/* Also call ntdll directly, the way some protected programs do. */
typedef LONG(NTAPI *NtDICF)(HANDLE, HANDLE, PVOID, PVOID, PVOID, ULONG, PVOID, ULONG, PVOID, ULONG);

static void send_native(HANDLE h)
{
    HMODULE n = GetModuleHandleA("ntdll.dll");
    NtDICF f = n ? (NtDICF)(void *)GetProcAddress(n, "NtDeviceIoControlFile") : NULL;
    unsigned char in[64], out[64];
    struct { union { LONG Status; PVOID Pointer; } u; ULONG_PTR Information; } iosb;
    LONG st;
    if (!f) return;
    memset(in, 0, sizeof in);
    memset(out, 0xCC, sizeof out);
    memset(&iosb, 0, sizeof iosb);
    in[SDC_TYPE_OFFSET] = (unsigned char)SDC_TYPE_ALLOC;
    st = f(h, NULL, NULL, NULL, &iosb, SDC_IOCTL_SECDRV, in, sizeof in, out, sizeof out);
    printf("  NtDeviceIoControlFile TYPE 0x96 -> status 0x%08lx\n", (unsigned long)st);
}

int main(int argc, char **argv)
{
    const char *path = argc > 1 ? argv[1] : "\\\\.\\SecDrv";
    HANDLE h;
    DWORD err;
    HMODULE obs;

    printf("sdc-probe: LanDisc's own secdrv request test program (%u-bit)\n", (unsigned)(sizeof(void *) * 8));
    obs = GetModuleHandleA("landisc-sdc-observer.dll");
    printf("observer DLL loaded in this process: %s\n", obs ? "yes" : "no");

    printf("opening %s\n", path);
    h = CreateFileA(path, GENERIC_READ | GENERIC_WRITE, 0, NULL, OPEN_EXISTING, 0, NULL);
    if (h == INVALID_HANDLE_VALUE) {
        err = GetLastError();
        printf("  open failed, error %lu (expected when secdrv is missing or blocked)\n", (unsigned long)err);
        /* Still exercise the IOCTL path with an invalid handle so the
         * observer, if loaded, sees the requests. */
        printf("sending requests on the invalid handle anyway:\n");
        h = INVALID_HANDLE_VALUE;
    } else {
        printf("  open ok\n");
    }
    send_type(h, SDC_TYPE_ALLOC);
    send_type(h, SDC_TYPE_USE);
    send_type(h, SDC_TYPE_FREE);
    send_type(h, 0x99);
    send_native(h);
    if (h != INVALID_HANDLE_VALUE) CloseHandle(h);
    printf("done\n");
    return 0;
}
