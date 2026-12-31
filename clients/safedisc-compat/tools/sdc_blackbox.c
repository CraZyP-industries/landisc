/*
 * LanDisc SafeDisc compatibility shim (EXPERIMENTAL) - black-box observer.
 *
 * sdc-blackbox.exe runs on a test VM whose own Windows has secdrv.sys. It
 * records, from user mode only:
 *   - whether the Secdrv service exists and is running
 *   - DOS device names that contain "sec" (QueryDosDevice listing)
 *   - which candidate device paths can be opened
 *   - what the driver returns for the documented request types 0x96, 0x97,
 *     0x98 (and a few neighbouring documented-unknown types), including
 *     status, bytes returned, and output bytes
 *
 * It sends only ordinary requests of the documented kind. It does not send
 * malformed or oversized inputs.
 *
 * MIT License. Copyright (c) 2026 CraZyP Industries LLC.
 */
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include "sdc_protocol.h"

static void hexline(const char *label, const unsigned char *b, DWORD n)
{
    DWORD i;
    printf("%s", label);
    for (i = 0; i < n; i++) printf("%02x", b[i]);
    printf("\n");
}

static void service_state(void)
{
    SC_HANDLE scm = OpenSCManagerA(NULL, NULL, SC_MANAGER_CONNECT);
    SC_HANDLE svc;
    SERVICE_STATUS st;
    char path[MAX_PATH];
    if (!scm) { printf("service: OpenSCManager failed %lu\n", (unsigned long)GetLastError()); return; }
    svc = OpenServiceA(scm, "Secdrv", SERVICE_QUERY_STATUS);
    if (!svc) {
        printf("service: Secdrv not found (error %lu)\n", (unsigned long)GetLastError());
    } else {
        if (QueryServiceStatus(svc, &st))
            printf("service: Secdrv present, state=%lu (1=stopped 4=running)\n", (unsigned long)st.dwCurrentState);
        CloseServiceHandle(svc);
    }
    CloseServiceHandle(scm);
    if (GetWindowsDirectoryA(path, MAX_PATH)) {
        DWORD attr;
        strcat(path, "\\system32\\drivers\\secdrv.sys");
        attr = GetFileAttributesA(path);
        printf("file: %s %s\n", path, attr == INVALID_FILE_ATTRIBUTES ? "missing" : "present");
    }
}

static void list_dos_devices(void)
{
    char *buf = (char *)malloc(65536);
    DWORD n, i;
    if (!buf) return;
    n = QueryDosDeviceA(NULL, buf, 65536);
    if (!n) { printf("dosdevices: QueryDosDevice failed %lu\n", (unsigned long)GetLastError()); free(buf); return; }
    printf("dosdevices containing 'sec':\n");
    for (i = 0; i < n && buf[i]; ) {
        char *name = buf + i;
        size_t len = strlen(name);
        char low[256];
        size_t k;
        for (k = 0; k < len && k < sizeof low - 1; k++)
            low[k] = (name[k] >= 'A' && name[k] <= 'Z') ? (char)(name[k] + 32) : name[k];
        low[k] = 0;
        if (strstr(low, "sec")) {
            char target[1024];
            DWORD t = QueryDosDeviceA(name, target, sizeof target);
            printf("  %s -> %s\n", name, t ? target : "?");
        }
        i += (DWORD)len + 1;
    }
    free(buf);
}

static const char *candidates[] = {
    "\\\\.\\SecDrv", "\\\\.\\SECDRV", "\\\\.\\secdrv", "\\\\.\\Secdrv",
    "\\\\.\\Global\\SecDrv", "\\\\??\\SecDrv", NULL
};

static HANDLE try_open(const char *path)
{
    HANDLE h = CreateFileA(path, GENERIC_READ | GENERIC_WRITE, 0, NULL, OPEN_EXISTING, 0, NULL);
    DWORD e1 = GetLastError();
    if (h == INVALID_HANDLE_VALUE) {
        h = CreateFileA(path, 0, FILE_SHARE_READ | FILE_SHARE_WRITE, NULL, OPEN_EXISTING, 0, NULL);
        printf("open %-20s read/write failed %lu; access 0: %s (error %lu)\n", path, (unsigned long)e1,
               h == INVALID_HANDLE_VALUE ? "failed" : "ok", (unsigned long)GetLastError());
    } else {
        printf("open %-20s ok (read/write)\n", path);
    }
    return h;
}

static void call(HANDLE h, const char *label, unsigned char *in, DWORD in_len, DWORD out_len)
{
    unsigned char *out = (unsigned char *)malloc(out_len ? out_len : 1);
    DWORD ret = 0xFFFFFFFF;
    BOOL ok;
    DWORD err;
    sdc_request r;
    memset(out, 0xCC, out_len ? out_len : 1);
    SetLastError(0);
    ok = DeviceIoControl(h, SDC_IOCTL_SECDRV, in, in_len, out, out_len, &ret, NULL);
    err = GetLastError();
    sdc_classify(SDC_IOCTL_SECDRV, in, in_len, &r);
    printf("[%s] %s in_len=%lu out_len=%lu -> %s err=%lu returned=%lu kind=%s\n", label,
           ok ? "ok" : "fail", (unsigned long)in_len, (unsigned long)out_len,
           ok ? "TRUE" : "FALSE", (unsigned long)err, (unsigned long)ret, sdc_kind_name(r.kind));
    hexline("   in : ", in, in_len > 96 ? 96 : in_len);
    hexline("   out: ", out, out_len > 96 ? 96 : out_len);
    free(out);
}

static void put32(unsigned char *p, DWORD v)
{
    p[0] = (unsigned char)v; p[1] = (unsigned char)(v >> 8); p[2] = (unsigned char)(v >> 16); p[3] = (unsigned char)(v >> 24);
}

int main(int argc, char **argv)
{
    HANDLE h = INVALID_HANDLE_VALUE;
    int i;
    unsigned char in[64];
    DWORD sizes[] = {16, 32, 64, 256};
    DWORD types[] = {0x96, 0x97, 0x98, 0x95, 0x99};
    const char *path = NULL;

    printf("sdc-blackbox: user-mode observation of the local secdrv driver\n");
    service_state();
    if (argc > 1 && strcmp(argv[1], "start") == 0) {
        /* Ask the service manager to start the demand-start Secdrv service. */
        SC_HANDLE scm = OpenSCManagerA(NULL, NULL, SC_MANAGER_CONNECT);
        SC_HANDLE svc = scm ? OpenServiceA(scm, "Secdrv", SERVICE_START | SERVICE_QUERY_STATUS) : NULL;
        if (svc) {
            BOOL ok = StartServiceA(svc, 0, NULL);
            printf("start: StartService %s (error %lu)\n", ok ? "ok" : "failed", (unsigned long)GetLastError());
            CloseServiceHandle(svc);
        } else {
            printf("start: cannot open Secdrv service (error %lu)\n", (unsigned long)GetLastError());
        }
        if (scm) CloseServiceHandle(scm);
        service_state();
    }
    list_dos_devices();
    for (i = 0; candidates[i]; i++) {
        HANDLE c = try_open(candidates[i]);
        if (c != INVALID_HANDLE_VALUE && h == INVALID_HANDLE_VALUE) { h = c; path = candidates[i]; }
        else if (c != INVALID_HANDLE_VALUE) CloseHandle(c);
    }
    if (h == INVALID_HANDLE_VALUE) { printf("no device opened; stopping\n"); return 1; }
    printf("using %s\n", path);

    /* 1. Each documented type with a zeroed 64-byte input and 64-byte output. */
    for (i = 0; i < 5; i++) {
        char label[32];
        memset(in, 0, sizeof in);
        put32(in + 4, types[i]);
        sprintf(label, "zero-type-%02lx", (unsigned long)types[i]);
        call(h, label, in, 64, 64);
    }

    /* 2. Repeat 0x96 three times to see whether the reply changes. */
    for (i = 0; i < 3; i++) {
        char label[32];
        memset(in, 0, sizeof in);
        put32(in + 4, 0x96);
        sprintf(label, "repeat-96-%d", i);
        call(h, label, in, 64, 64);
    }

    /* 3. Vary output buffer size for 0x96. */
    for (i = 0; i < 4; i++) {
        char label[32];
        memset(in, 0, sizeof in);
        put32(in + 4, 0x96);
        sprintf(label, "outsize-%lu", (unsigned long)sizes[i]);
        call(h, label, in, 64, sizes[i]);
    }

    /* 4. Vary other input DWORDs (offsets 0, 8, 12) one at a time for 0x96. */
    {
        int off;
        DWORD vals[] = {1, 0x30, 0xFFFFFFFF};
        int v;
        for (off = 0; off <= 12; off += 4) {
            if (off == 4) continue;
            for (v = 0; v < 3; v++) {
                char label[40];
                memset(in, 0, sizeof in);
                put32(in + 4, 0x96);
                put32(in + off, vals[v]);
                sprintf(label, "in%02d=%08lx", off, (unsigned long)vals[v]);
                call(h, label, in, 64, 64);
            }
        }
    }

    /* 5. Input length variations for 0x96. */
    {
        DWORD lens[] = {8, 16, 32, 64};
        for (i = 0; i < 4; i++) {
            char label[32];
            memset(in, 0, sizeof in);
            put32(in + 4, 0x96);
            sprintf(label, "inlen-%lu", (unsigned long)lens[i]);
            call(h, label, in, lens[i], 64);
        }
    }

    /* 6. A 0x96 followed by 0x97 with the returned bytes copied into input,
     *    to see whether 0x97 depends on what 0x96 returned. */
    {
        unsigned char out[64];
        DWORD ret = 0;
        memset(in, 0, sizeof in);
        put32(in + 4, 0x96);
        memset(out, 0xCC, sizeof out);
        DeviceIoControl(h, SDC_IOCTL_SECDRV, in, 64, out, 64, &ret, NULL);
        hexline("sequence: 0x96 out: ", out, 64);
        memcpy(in, out, 64);
        put32(in + 4, 0x97);
        call(h, "97-after-96-copy", in, 64, 64);
        memcpy(in, out, 64);
        put32(in + 4, 0x98);
        call(h, "98-after-96-copy", in, 64, 64);
    }

    /* 7. 0x97 with a non-zero pattern in the data area. */
    {
        memset(in, 0, sizeof in);
        for (i = 8; i < 64; i++) in[i] = (unsigned char)i;
        put32(in + 4, 0x97);
        call(h, "97-pattern", in, 64, 64);
        memset(in, 0, sizeof in);
        for (i = 8; i < 64; i++) in[i] = (unsigned char)i;
        put32(in + 4, 0x98);
        call(h, "98-pattern", in, 64, 64);
    }

    CloseHandle(h);
    printf("done\n");
    return 0;
}
