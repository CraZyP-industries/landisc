/*
 * LanDisc SafeDisc compatibility shim (EXPERIMENTAL) - black-box observer, round 2.
 *
 * sdc-observe2.exe runs on a test VM whose own Windows has secdrv.sys
 * running. User mode only. It records:
 *   - the kernel target of the DOS device name (QueryDosDevice)
 *   - full 64-byte replies for 0x96, 0x97, 0x98
 *   - whether 0x97 / 0x98 depend on the bytes 0x96 returned
 *   - whether 0x97 changes data bytes, and whether that depends on input
 *   - what happens after 0x98 frees a context
 *   - whether results depend on the handle or the process
 *
 * Only ordinary requests with 64-byte buffers are sent.
 *
 * MIT License. Copyright (c) 2026 CraZyP Industries LLC.
 */
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <stdio.h>
#include <string.h>

#define IOCTL_SEC 0xCA002813u

static HANDLE open_dev(void)
{
    return CreateFileA("\\\\.\\SecDrv", GENERIC_READ | GENERIC_WRITE, 0, NULL, OPEN_EXISTING, 0, NULL);
}

static void put32(unsigned char *p, DWORD v)
{
    p[0] = (unsigned char)v; p[1] = (unsigned char)(v >> 8); p[2] = (unsigned char)(v >> 16); p[3] = (unsigned char)(v >> 24);
}

static void dump(const char *label, const unsigned char *b)
{
    int i;
    printf("    %-10s", label);
    for (i = 0; i < 64; i++) {
        printf("%02x", b[i]);
        if (i % 4 == 3) printf(" ");
    }
    printf("\n");
}

/* Send one request. Prints and returns the result. */
static BOOL call(HANDLE h, const char *label, unsigned char *in, unsigned char *out, DWORD *ret)
{
    BOOL ok;
    DWORD err;
    memset(out, 0xCC, 64);
    *ret = 0xFFFFFFFF;
    SetLastError(0);
    ok = DeviceIoControl(h, IOCTL_SEC, in, 64, out, 64, ret, NULL);
    err = GetLastError();
    printf("[%s] %s err=%lu returned=%lu\n", label, ok ? "TRUE" : "FALSE", (unsigned long)err, (unsigned long)*ret);
    dump("in-before", in);
    return ok;
}

static void call_show(HANDLE h, const char *label, unsigned char *in)
{
    unsigned char before[64], out[64];
    DWORD ret;
    memcpy(before, in, 64);
    if (call(h, label, before, out, &ret)) {
        dump("in-after", in);
        dump("out", out);
    }
}

static void names(void)
{
    char target[1024];
    DWORD t = QueryDosDeviceA("SecDrv", target, sizeof target);
    printf("QueryDosDevice(SecDrv) -> %s\n", t ? target : "(failed)");
    t = QueryDosDeviceA("Global\\SecDrv", target, sizeof target);
    printf("QueryDosDevice(Global\\SecDrv) -> %s\n", t ? target : "(failed)");
}

/* Fill a request: type, and optionally a previous reply's bytes from 0x10. */
static void mk(unsigned char *in, DWORD type, const unsigned char *ctx)
{
    memset(in, 0, 64);
    put32(in + 4, type);
    if (ctx) memcpy(in + 0x10, ctx + 0x10, 64 - 0x10);
}

int main(int argc, char **argv)
{
    HANDLE h = open_dev();
    unsigned char in[64], out[64], ctx[64], ctx2[64], tmp[64];
    DWORD ret;
    int i;

    printf("sdc-observe2 pid=%lu\n", (unsigned long)GetCurrentProcessId());
    names();
    if (h == INVALID_HANDLE_VALUE) { printf("open failed %lu\n", (unsigned long)GetLastError()); return 1; }

    if (argc > 1 && strcmp(argv[1], "child") == 0) {
        /* Second process: try to use a context made by the parent. The parent
         * passes the context bytes as hex on the command line. */
        mk(in, 0x96, NULL);
        call(h, "child-96", in, ctx, &ret); dump("out", ctx);
        if (argc > 2 && strlen(argv[2]) == 128) {
            for (i = 0; i < 64; i++) { unsigned v; sscanf(argv[2] + 2 * i, "%2x", &v); tmp[i] = (unsigned char)v; }
            mk(in, 0x97, tmp);
            call_show(h, "child-97-parent-ctx", in);
            mk(in, 0x98, tmp);
            call_show(h, "child-98-parent-ctx", in);
        }
        CloseHandle(h);
        return 0;
    }

    /* A: allocate, then use and free with the returned context. */
    mk(in, 0x96, NULL);
    call(h, "A-96", in, ctx, &ret); dump("out", ctx);

    mk(in, 0x97, ctx);
    call_show(h, "A-97-with-ctx", in);

    /* B: 0x97 with data bytes after the context area (offset 0x28 onwards). */
    for (i = 0; i < 2; i++) {
        mk(in, 0x97, ctx);
        if (i == 1) memset(in + 0x28, 0x5A, 64 - 0x28);
        call_show(h, i ? "B-97-data-5a" : "B-97-data-00", in);
    }
    mk(in, 0x97, ctx);
    for (i = 0x28; i < 64; i++) in[i] = (unsigned char)(i * 7);
    call_show(h, "B-97-data-ramp", in);

    /* C: change one byte of the context area and see if 0x97 still accepts it. */
    for (i = 0x10; i < 0x28; i += 2) {
        char label[40];
        mk(in, 0x97, ctx);
        in[i] ^= 0x01;
        sprintf(label, "C-97-ctx-flip-%02x", i);
        call_show(h, label, in);
    }

    /* D: second allocation, compare contexts. */
    mk(in, 0x96, NULL);
    call(h, "D-96-second", in, ctx2, &ret); dump("out", ctx2);
    mk(in, 0x97, ctx2);
    call_show(h, "D-97-second-ctx", in);
    mk(in, 0x97, ctx);
    call_show(h, "D-97-first-ctx-again", in);

    /* E: other handle in the same process. */
    {
        HANDLE h2 = open_dev();
        mk(in, 0x97, ctx);
        call_show(h2, "E-97-first-ctx-other-handle", in);
        CloseHandle(h2);
    }

    /* F: another process using the first context. */
    {
        char hex[129], cmd[400];
        STARTUPINFOA si;
        PROCESS_INFORMATION pi;
        for (i = 0; i < 64; i++) sprintf(hex + 2 * i, "%02x", ctx[i]);
        sprintf(cmd, "sdc-observe2.exe child %s", hex);
        memset(&si, 0, sizeof si); si.cb = sizeof si;
        if (CreateProcessA(NULL, cmd, NULL, NULL, FALSE, 0, NULL, NULL, &si, &pi)) {
            WaitForSingleObject(pi.hProcess, 30000);
            CloseHandle(pi.hThread); CloseHandle(pi.hProcess);
        } else {
            printf("child start failed %lu\n", (unsigned long)GetLastError());
        }
        mk(in, 0x97, ctx);
        call_show(h, "F-97-first-ctx-after-child", in);
    }

    /* G: free, then use again. */
    mk(in, 0x98, ctx);
    call_show(h, "G-98-free-first-ctx", in);
    mk(in, 0x97, ctx);
    call_show(h, "G-97-after-free", in);
    mk(in, 0x98, ctx);
    call_show(h, "G-98-free-again", in);
    mk(in, 0x97, ctx2);
    call_show(h, "G-97-second-ctx-still", in);

    /* H: 0x98 on a zero context. */
    mk(in, 0x98, NULL);
    call_show(h, "H-98-zero", in);
    mk(in, 0x97, NULL);
    call_show(h, "H-97-zero", in);

    /* I: NtDeviceIoControlFile directly for 0x96. */
    {
        typedef LONG(NTAPI *NtDICF)(HANDLE, HANDLE, PVOID, PVOID, PVOID, ULONG, PVOID, ULONG, PVOID, ULONG);
        struct { union { LONG Status; PVOID Pointer; } u; ULONG_PTR Information; } iosb;
        HMODULE n = GetModuleHandleA("ntdll.dll");
        NtDICF f = (NtDICF)(void *)GetProcAddress(n, "NtDeviceIoControlFile");
        LONG st;
        mk(in, 0x96, NULL);
        memset(out, 0xCC, 64);
        memset(&iosb, 0, sizeof iosb);
        st = f(h, NULL, NULL, NULL, &iosb, IOCTL_SEC, in, 64, out, 64);
        printf("[I-native-96] status=%08lx info=%lu\n", (unsigned long)st, (unsigned long)iosb.Information);
        dump("in-after", in);
        dump("out", out);
    }

    CloseHandle(h);
    printf("done\n");
    return 0;
}
