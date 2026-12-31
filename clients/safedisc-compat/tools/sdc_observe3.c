/*
 * LanDisc SafeDisc compatibility shim (EXPERIMENTAL) - black-box observer, round 3.
 * User mode only, on a test VM with its own secdrv.sys running.
 * Varies one header field at a time in ordinary 64-byte requests.
 * MIT License. Copyright (c) 2026 CraZyP Industries LLC.
 */
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <stdio.h>
#include <string.h>

#define IOCTL_SEC 0xCA002813u

static void put32(unsigned char *p, DWORD v)
{
    p[0] = (unsigned char)v; p[1] = (unsigned char)(v >> 8); p[2] = (unsigned char)(v >> 16); p[3] = (unsigned char)(v >> 24);
}
static DWORD get32(const unsigned char *p)
{
    return (DWORD)p[0] | ((DWORD)p[1] << 8) | ((DWORD)p[2] << 16) | ((DWORD)p[3] << 24);
}
static void dump(const char *label, const unsigned char *b)
{
    int i;
    printf("    %-9s", label);
    for (i = 0; i < 64; i++) { printf("%02x", b[i]); if (i % 4 == 3) printf(" "); }
    printf("\n");
}

static BOOL req(HANDLE h, const char *label, unsigned char *in, unsigned char *out)
{
    DWORD ret = 0, err;
    BOOL ok;
    unsigned char before[64];
    memcpy(before, in, 64);
    memset(out, 0xCC, 64);
    SetLastError(0);
    ok = DeviceIoControl(h, IOCTL_SEC, in, 64, out, 64, &ret, NULL);
    err = GetLastError();
    printf("[%s] %s err=%lu returned=%ld\n", label, ok ? "TRUE" : "FALSE", (unsigned long)err, (long)ret);
    dump("sent", before);
    if (ok) { dump("in-after", in); dump("out", out); }
    return ok;
}

static void alloc(HANDLE h, unsigned char *ctx)
{
    unsigned char in[64];
    memset(in, 0, 64);
    put32(in + 4, 0x96);
    req(h, "alloc-96", in, ctx);
}

int main(void)
{
    HANDLE h = CreateFileA("\\\\.\\SecDrv", GENERIC_READ | GENERIC_WRITE, 0, NULL, OPEN_EXISTING, 0, NULL);
    unsigned char in[64], out[64], ctx[64];
    int k;
    if (h == INVALID_HANDLE_VALUE) { printf("open failed %lu\n", (unsigned long)GetLastError()); return 1; }
    printf("sdc-observe3\n");
    alloc(h, ctx);

    /* 1. 0x97 with a valid context, varying the DWORD at offset 8 (data length?). */
    {
        DWORD vals[] = {0, 1, 4, 16, 24, 0x18, 40, 48, 0x100, 0x1000};
        for (k = 0; k < 10; k++) {
            char label[40];
            memset(in, 0, 64);
            put32(in + 4, 0x97);
            put32(in + 8, vals[k]);
            memcpy(in + 0x10, ctx + 0x10, 0x18);
            memset(in + 0x28, 0x5A, 64 - 0x28);
            sprintf(label, "97-off8=%lu", (unsigned long)vals[k]);
            req(h, label, in, out);
        }
    }

    /* 2. 0x97 with a valid context, varying the DWORD at offset 0. */
    {
        DWORD vals[] = {1, 16, 24, 40, 64};
        for (k = 0; k < 5; k++) {
            char label[40];
            memset(in, 0, 64);
            put32(in + 0, vals[k]);
            put32(in + 4, 0x97);
            memcpy(in + 0x10, ctx + 0x10, 0x18);
            memset(in + 0x28, 0x5A, 64 - 0x28);
            sprintf(label, "97-off0=%lu", (unsigned long)vals[k]);
            req(h, label, in, out);
        }
    }

    /* 3. 0x97 with a valid context, varying the DWORD at offset 12. */
    {
        DWORD vals[] = {1, 16, 24, 40};
        for (k = 0; k < 4; k++) {
            char label[40];
            memset(in, 0, 64);
            put32(in + 4, 0x97);
            put32(in + 12, vals[k]);
            memcpy(in + 0x10, ctx + 0x10, 0x18);
            memset(in + 0x28, 0x5A, 64 - 0x28);
            sprintf(label, "97-off12=%lu", (unsigned long)vals[k]);
            req(h, label, in, out);
        }
    }

    /* 4. Same 0x97 twice with identical input: is the result deterministic? */
    for (k = 0; k < 2; k++) {
        memset(in, 0, 64);
        put32(in + 4, 0x97);
        put32(in + 8, 24);
        memcpy(in + 0x10, ctx + 0x10, 0x18);
        memset(in + 0x28, 0x5A, 64 - 0x28);
        req(h, k ? "97-len24-again" : "97-len24", in, out);
    }

    /* 5. 0x97 with length 24 but no context (zeros at 0x10). */
    memset(in, 0, 64);
    put32(in + 4, 0x97);
    put32(in + 8, 24);
    memset(in + 0x28, 0x5A, 64 - 0x28);
    req(h, "97-len24-noctx", in, out);

    /* 6. 0x96 with offset 8 set, and offset 0 set. */
    memset(in, 0, 64);
    put32(in + 4, 0x96);
    put32(in + 8, 24);
    req(h, "96-off8=24", in, out);
    memset(in, 0, 64);
    put32(in + 4, 0x96);
    put32(in + 0, 64);
    req(h, "96-off0=64", in, out);

    /* 7. 0x98 with offset 8 set, valid context. */
    memset(in, 0, 64);
    put32(in + 4, 0x98);
    put32(in + 8, 24);
    memcpy(in + 0x10, ctx + 0x10, 0x18);
    req(h, "98-off8=24", in, out);

    (void)get32;
    CloseHandle(h);
    printf("done\n");
    return 0;
}
