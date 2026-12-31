/*
 * LanDisc SafeDisc compatibility shim (EXPERIMENTAL) - observer DLL.
 *
 * Loaded into a game process by landisc-sdc-launch.exe, only after the user
 * agrees. It watches calls to DeviceIoControl and NtDeviceIoControlFile by
 * patching import tables (IAT) of modules loaded in the process, and writes
 * a log of the requests it sees. It also logs opens of the secdrv device
 * (CreateFileA/W, NtCreateFile, NtOpenFile) and hands its wrappers to
 * programs that look these functions up with GetProcAddress.
 *
 * It NEVER changes a call's result, buffers or status. It cannot make a
 * SafeDisc game start: the reply formats of secdrv.sys are not documented
 * in the public written sources we used (see PROVENANCE.md). Its job in this
 * milestone is to record what a real game asks for, so the replies can be
 * worked out from observation later.
 *
 * It does not patch, unpack or decrypt game code, and it does not touch the
 * game's disc check.
 *
 * Optional full-buffer capture (0.0.3): when LANDISC_SDC_FULL_CAPTURE=1,
 * every recorded secdrv request is also written with its complete input
 * buffer before the call, input buffer after the call and output buffer
 * after the call, to a private local folder (LANDISC_SDC_CAPTURE_DIR, or
 * the DLL's own folder). Off by default. Capture only reads copies; it
 * never changes a result.
 *
 * MIT License. Copyright (c) 2026 CraZyP Industries LLC.
 */
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <tlhelp32.h>
#include <stdio.h>
#include <string.h>

#include "sdc_protocol.h"
#include "sdc_policy.h"
#include "sdc_capture.h"

#define SDC_VERSION "0.0.3-experimental"
#define SDC_MAX_DUMP 64u

typedef BOOL(WINAPI *DeviceIoControl_fn)(HANDLE, DWORD, LPVOID, DWORD, LPVOID, DWORD, LPDWORD, LPOVERLAPPED);

typedef LONG NTSTATUS_;
typedef struct { union { NTSTATUS_ Status; PVOID Pointer; } u; ULONG_PTR Information; } IO_STATUS_BLOCK_;
typedef NTSTATUS_(NTAPI *NtDeviceIoControlFile_fn)(HANDLE, HANDLE, PVOID, PVOID, IO_STATUS_BLOCK_ *,
                                                  ULONG, PVOID, ULONG, PVOID, ULONG);

static DeviceIoControl_fn real_DeviceIoControl = NULL;
static DeviceIoControl_fn next_DeviceIoControl = NULL; /* set if another hook (e.g. SafeDiscShim) was in the chain */
static NtDeviceIoControlFile_fn real_NtDeviceIoControlFile = NULL;
static NtDeviceIoControlFile_fn next_NtDeviceIoControlFile = NULL; /* set if another hook (e.g. SafeDiscShim) was in the chain */
static CRITICAL_SECTION log_lock;
static char log_path[MAX_PATH];
static volatile LONG mode = SDC_MODE_OBSERVE;
static volatile LONG seq = 0;
static volatile LONG hooks_installed = 0;

/* Optional full-buffer capture. */
static volatile LONG capture_full = 0;
static char capture_dir[MAX_PATH];
static char capture_path[MAX_PATH];
static char capture_index_path[MAX_PATH];
static volatile LONG capture_seq = 0;

/* Optional following of child processes (LANDISC_SDC_FOLLOW_CHILDREN=1). */
static volatile LONG follow_children = 0;
static char self_path[MAX_PATH];

typedef HANDLE(WINAPI *CreateFileA_fn)(LPCSTR, DWORD, DWORD, LPSECURITY_ATTRIBUTES, DWORD, DWORD, HANDLE);
typedef HANDLE(WINAPI *CreateFileW_fn)(LPCWSTR, DWORD, DWORD, LPSECURITY_ATTRIBUTES, DWORD, DWORD, HANDLE);
typedef FARPROC(WINAPI *GetProcAddress_fn)(HMODULE, LPCSTR);
typedef struct { USHORT Length; USHORT MaximumLength; PWSTR Buffer; } USTR_;
typedef struct { ULONG Length; HANDLE RootDirectory; USTR_ *ObjectName; ULONG Attributes; PVOID SecurityDescriptor; PVOID SecurityQualityOfService; } OBJATTR_;
typedef NTSTATUS_(NTAPI *NtCreateFile_fn)(PHANDLE, ACCESS_MASK, OBJATTR_ *, IO_STATUS_BLOCK_ *,
                                         PLARGE_INTEGER, ULONG, ULONG, ULONG, ULONG, PVOID, ULONG);
typedef NTSTATUS_(NTAPI *NtOpenFile_fn)(PHANDLE, ACCESS_MASK, OBJATTR_ *, IO_STATUS_BLOCK_ *, ULONG, ULONG);

static CreateFileA_fn real_CreateFileA = NULL;
static CreateFileA_fn next_CreateFileA = NULL; /* set if another hook (e.g. SafeDiscShim) was in the chain */
static CreateFileW_fn real_CreateFileW = NULL;
static CreateFileW_fn next_CreateFileW = NULL; /* set if another hook (e.g. SafeDiscShim) was in the chain */
static NtCreateFile_fn real_NtCreateFile = NULL;
static NtCreateFile_fn next_NtCreateFile = NULL; /* set if another hook (e.g. SafeDiscShim) was in the chain */
static NtOpenFile_fn real_NtOpenFile = NULL;
static NtOpenFile_fn next_NtOpenFile = NULL; /* set if another hook (e.g. SafeDiscShim) was in the chain */
static GetProcAddress_fn real_GetProcAddress = NULL;

/* Handles opened on the secdrv device, so IOCTL logs can say which device
 * a request went to. Small fixed table; oldest entries are reused. */
#define SDC_MAX_HANDLES 32
static HANDLE sec_handles[SDC_MAX_HANDLES];
static LONG sec_handle_next = 0;
static CRITICAL_SECTION handle_lock;

/* ---------- logging ---------- */

static void log_line(const char *line)
{
    FILE *f;
    if (mode == SDC_MODE_PASSIVE || !log_path[0]) return;
    EnterCriticalSection(&log_lock);
    f = fopen(log_path, "a");
    if (f) { fputs(line, f); fputc('\n', f); fclose(f); }
    LeaveCriticalSection(&log_lock);
}

static void hex_dump(char *dst, size_t dst_sz, const void *buf, size_t len)
{
    const unsigned char *p = (const unsigned char *)buf;
    size_t n = len < SDC_MAX_DUMP ? len : SDC_MAX_DUMP, i, o = 0;
    dst[0] = 0;
    if (!buf) { snprintf(dst, dst_sz, "-"); return; }
    for (i = 0; i < n && o + 3 < dst_sz; i++)
        o += (size_t)snprintf(dst + o, dst_sz - o, "%02x", p[i]);
    if (len > n && o + 4 < dst_sz) snprintf(dst + o, dst_sz - o, "...");
}

static void setup_log_path(HMODULE self)
{
    char path[MAX_PATH];
    char *slash;
    DWORD n = GetModuleFileNameA(self, path, MAX_PATH);
    if (n == 0 || n >= MAX_PATH) return;
    slash = strrchr(path, '\\');
    if (!slash) return;
    *(slash + 1) = 0;
    snprintf(log_path, sizeof log_path, "%slandisc-sdc-observe-%lu.log", path, (unsigned long)GetCurrentProcessId());
}

/* ---------- optional full-buffer capture ---------- */

static void setup_capture(HMODULE self)
{
    char v[16], dir[MAX_PATH], own[MAX_PATH];
    DWORD n;
    capture_full = 0;
    n = GetEnvironmentVariableA("LANDISC_SDC_FULL_CAPTURE", v, sizeof v);
    if (n == 0 || n >= sizeof v || !sdc_capture_enabled_value(v)) return;
    dir[0] = 0;
    n = GetEnvironmentVariableA("LANDISC_SDC_CAPTURE_DIR", dir, sizeof dir);
    if (n == 0 || n >= sizeof dir || !sdc_capture_dir_ok(dir)) {
        /* Default: a private subfolder next to the DLL. */
        n = GetModuleFileNameA(self, own, MAX_PATH);
        if (n == 0 || n >= MAX_PATH) return;
        {
            char *slash = strrchr(own, '\\');
            if (!slash) return;
            *slash = 0;
        }
        snprintf(dir, sizeof dir, "%s\\landisc-sdc-private-captures", own);
        if (!sdc_capture_dir_ok(dir)) return;
    }
    n = (DWORD)strlen(dir);
    while (n > 3 && (dir[n - 1] == '\\' || dir[n - 1] == '/')) dir[--n] = 0;
    if (!CreateDirectoryA(dir, NULL) && GetLastError() != ERROR_ALREADY_EXISTS) return;
    snprintf(capture_dir, sizeof capture_dir, "%s", dir);
    snprintf(capture_path, sizeof capture_path, "%s\\landisc-sdc-full-%lu.log", dir, (unsigned long)GetCurrentProcessId());
    snprintf(capture_index_path, sizeof capture_index_path, "%s\\landisc-sdc-full-%lu.index", dir, (unsigned long)GetCurrentProcessId());
    capture_full = 1;
}

/* Copy up to SDC_CAPTURE_MAX readable bytes of buf. Returns the copy (caller
 * frees) or NULL. *got gets the bytes copied. Pages that cannot be read end
 * the copy early, so a bad pointer never crashes the game. */
static unsigned char *safe_copy(const void *buf, size_t len, size_t *got)
{
    unsigned char *dst;
    const unsigned char *src = (const unsigned char *)buf;
    size_t want = sdc_capture_len(len), done = 0;
    *got = 0;
    if (!buf || want == 0) return NULL;
    dst = (unsigned char *)HeapAlloc(GetProcessHeap(), 0, want);
    if (!dst) return NULL;
    while (done < want) {
        MEMORY_BASIC_INFORMATION mbi;
        size_t chunk;
        if (!VirtualQuery(src + done, &mbi, sizeof mbi)) break;
        if (mbi.State != MEM_COMMIT || (mbi.Protect & (PAGE_NOACCESS | PAGE_GUARD)) || mbi.Protect == 0) break;
        chunk = (size_t)((const unsigned char *)mbi.BaseAddress + mbi.RegionSize - (src + done));
        if (chunk > want - done) chunk = want - done;
        memcpy(dst + done, src + done, chunk);
        done += chunk;
    }
    if (done == 0) { HeapFree(GetProcessHeap(), 0, dst); return NULL; }
    *got = done;
    return dst;
}

static void capture_field(FILE *f, const char *name, const unsigned char *buf, size_t got, size_t len)
{
    char *hex;
    fprintf(f, "%s=", name);
    if (!buf) { fputs(len ? "unreadable" : "-", f); fputc('\n', f); return; }
    hex = (char *)HeapAlloc(GetProcessHeap(), 0, 2 * got + 2);
    if (!hex) { fputs("nomem\n", f); return; }
    sdc_hex_encode(hex, 2 * got + 2, buf, got);
    fputs(hex, f);
    HeapFree(GetProcessHeap(), 0, hex);
    if (got < sdc_capture_len(len)) fprintf(f, " [partial %lu of %lu]", (unsigned long)got, (unsigned long)len);
    if (sdc_capture_truncated(len)) fputs(" [truncated]", f);
    fputc('\n', f);
}

/* Write one full record. log_seq is the sequence number of the matching
 * line in the normal log, so records can be tied to opens and closes. */
static void capture_record(LONG log_seq, const char *api, HANDLE h, DWORD code, int sech,
                           const unsigned char *before, size_t before_got,
                           const void *in, DWORD in_len, const void *out, DWORD out_len,
                           int ok, DWORD err, ULONG_PTR info, DWORD tick_before, DWORD tick_after)
{
    unsigned char *in_after = NULL, *out_after = NULL;
    size_t in_got = 0, out_got = 0;
    FILE *f;
    LONG c;
    if (!capture_full || mode == SDC_MODE_PASSIVE) return;
    in_after = safe_copy(in, in_len, &in_got);
    out_after = (out == in) ? NULL : safe_copy(out, out_len, &out_got);
    c = InterlockedIncrement(&capture_seq);
    EnterCriticalSection(&log_lock);
    f = fopen(capture_path, "a");
    if (f) {
        SYSTEMTIME st;
        GetLocalTime(&st);
        fprintf(f, "C%ld log=#%ld pid=%lu api=%s handle=%p secdrv_handle=%d ioctl=0x%08lx in_len=%lu out_len=%lu ok=%d err=%lu info=%lu tick_before=%lu tick_after=%lu time=%02u:%02u:%02u.%03u in_ptr=%p out_ptr=%p same_buffer=%d\n",
                (long)c, (long)log_seq, (unsigned long)GetCurrentProcessId(), api, (void *)h, sech, (unsigned long)code,
                (unsigned long)in_len, (unsigned long)out_len, ok, (unsigned long)err, (unsigned long)info,
                (unsigned long)tick_before, (unsigned long)tick_after,
                st.wHour, st.wMinute, st.wSecond, st.wMilliseconds, in, out, out == in);
        capture_field(f, "in_before", before, before_got, in_len);
        capture_field(f, "in_after", in_after, in_got, in_len);
        if (out == in) fputs("out_after=same-as-in_after\n", f);
        else capture_field(f, "out_after", out_after, out_got, out_len);
        fclose(f);
    }
    /* Small index line, flushed separately, so the last request before a
     * crash is still identifiable even if the big file is incomplete. */
    f = fopen(capture_index_path, "a");
    if (f) {
        fprintf(f, "C%ld log=#%ld ioctl=0x%08lx in_len=%lu out_len=%lu ok=%d err=%lu info=%lu tick=%lu\n",
                (long)c, (long)log_seq, (unsigned long)code, (unsigned long)in_len, (unsigned long)out_len,
                ok, (unsigned long)err, (unsigned long)info, (unsigned long)tick_after);
        fclose(f);
    }
    LeaveCriticalSection(&log_lock);
    if (in_after) HeapFree(GetProcessHeap(), 0, in_after);
    if (out_after) HeapFree(GetProcessHeap(), 0, out_after);
}

/* ---------- coexistence detection ---------- */

static int uninstall_has_safediscshim(HKEY root, REGSAM extra)
{
    HKEY un;
    DWORD i;
    int found = 0;
    if (RegOpenKeyExA(root, "SOFTWARE\\Microsoft\\Windows\\CurrentVersion\\Uninstall", 0,
                      KEY_READ | extra, &un) != ERROR_SUCCESS)
        return 0;
    for (i = 0; !found; i++) {
        char sub[256], name[256];
        DWORD sub_len = sizeof sub, name_len = sizeof name, type = 0;
        HKEY k;
        LONG rc = RegEnumKeyExA(un, i, sub, &sub_len, NULL, NULL, NULL, NULL);
        if (rc == ERROR_NO_MORE_ITEMS) break;
        if (rc != ERROR_SUCCESS) continue;
        if (RegOpenKeyExA(un, sub, 0, KEY_READ | extra, &k) != ERROR_SUCCESS) continue;
        if (RegQueryValueExA(k, "DisplayName", NULL, &type, (LPBYTE)name, &name_len) == ERROR_SUCCESS &&
            type == REG_SZ) {
            name[sizeof name - 1] = 0;
            if (sdc_name_is_safediscshim(name)) found = 1;
        }
        RegCloseKey(k);
    }
    RegCloseKey(un);
    return found;
}

static int process_has_safediscshim_module(void)
{
    HANDLE snap = CreateToolhelp32Snapshot(TH32CS_SNAPMODULE, GetCurrentProcessId());
    MODULEENTRY32 me;
    int found = 0;
    if (snap == INVALID_HANDLE_VALUE) return 0;
    me.dwSize = sizeof me;
    if (Module32First(snap, &me)) {
        do {
            if (sdc_module_is_safediscshim(me.szModule)) { found = 1; break; }
        } while (Module32Next(snap, &me));
    }
    CloseHandle(snap);
    return found;
}

static sdc_mode detect_mode(void)
{
    sdc_env env;
    char buf[8];
    memset(&env, 0, sizeof env);
    env.safediscshim_installed = uninstall_has_safediscshim(HKEY_LOCAL_MACHINE, KEY_WOW64_32KEY) ||
                                 uninstall_has_safediscshim(HKEY_LOCAL_MACHINE, KEY_WOW64_64KEY) ||
                                 uninstall_has_safediscshim(HKEY_CURRENT_USER, 0);
    env.safediscshim_module = process_has_safediscshim_module();
    if (GetEnvironmentVariableA("LANDISC_SDC_OBSERVE_ANYWAY", buf, sizeof buf) > 0 && buf[0] == '1')
        env.user_force_observe = 1;
    return sdc_choose_mode(&env);
}

/* ---------- device name tracking ---------- */

static int contains_secdrv_a(const char *s)
{
    size_t i;
    if (!s) return 0;
    for (i = 0; s[i]; i++) {
        const char *n = "secdrv";
        size_t j;
        for (j = 0; n[j]; j++) {
            char c = s[i + j];
            if (c >= 'A' && c <= 'Z') c = (char)(c + 32);
            if (c != n[j]) break;
        }
        if (!n[j]) return 1;
    }
    return 0;
}

static int contains_secdrv_w(const WCHAR *s, size_t chars)
{
    size_t i;
    if (!s) return 0;
    for (i = 0; i < chars && s[i]; i++) {
        const WCHAR *n = L"secdrv";
        size_t j;
        for (j = 0; n[j]; j++) {
            WCHAR c = (i + j < chars) ? s[i + j] : 0;
            if (c >= L'A' && c <= L'Z') c = (WCHAR)(c + 32);
            if (c != n[j]) break;
        }
        if (!n[j]) return 1;
    }
    return 0;
}

static void remember_handle(HANDLE h)
{
    LONG i;
    if (h == NULL || h == INVALID_HANDLE_VALUE) return;
    EnterCriticalSection(&handle_lock);
    for (i = 0; i < SDC_MAX_HANDLES; i++)
        if (sec_handles[i] == h) { LeaveCriticalSection(&handle_lock); return; }
    sec_handles[sec_handle_next % SDC_MAX_HANDLES] = h;
    sec_handle_next++;
    LeaveCriticalSection(&handle_lock);
}

static void forget_handle(HANDLE h)
{
    int i;
    EnterCriticalSection(&handle_lock);
    for (i = 0; i < SDC_MAX_HANDLES; i++)
        if (sec_handles[i] == h) sec_handles[i] = NULL;
    LeaveCriticalSection(&handle_lock);
}

static int is_sec_handle(HANDLE h)
{
    int i, found = 0;
    EnterCriticalSection(&handle_lock);
    for (i = 0; i < SDC_MAX_HANDLES; i++)
        if (h && sec_handles[i] == h) { found = 1; break; }
    LeaveCriticalSection(&handle_lock);
    return found;
}

static void log_open(const char *api, const char *path, HANDLE h, int ok, DWORD err)
{
    char line[512];
    LONG n;
    if (mode == SDC_MODE_PASSIVE) return;
    n = InterlockedIncrement(&seq);
    snprintf(line, sizeof line, "#%ld %s path=%s secdrv=%d ok=%d err=%lu handle=%p",
             (long)n, api, path ? path : "-", path ? contains_secdrv_a(path) : 0, ok,
             (unsigned long)err, (void *)h);
    log_line(line);
}

static void wide_to_utf8(const WCHAR *w, size_t chars, char *dst, size_t dst_sz)
{
    int n;
    dst[0] = 0;
    if (!w) return;
    n = WideCharToMultiByte(CP_UTF8, 0, w, (int)chars, dst, (int)dst_sz - 1, NULL, NULL);
    if (n < 0) n = 0;
    dst[n] = 0;
}


#define CALL_DeviceIoControl (next_DeviceIoControl ? next_DeviceIoControl : real_DeviceIoControl)
#define CALL_NtDeviceIoControlFile (next_NtDeviceIoControlFile ? next_NtDeviceIoControlFile : real_NtDeviceIoControlFile)
#define CALL_CreateFileA (next_CreateFileA ? next_CreateFileA : real_CreateFileA)
#define CALL_CreateFileW (next_CreateFileW ? next_CreateFileW : real_CreateFileW)
#define CALL_CloseHandle (next_CloseHandle ? next_CloseHandle : real_CloseHandle)
#define CALL_NtCreateFile (next_NtCreateFile ? next_NtCreateFile : real_NtCreateFile)
#define CALL_NtOpenFile (next_NtOpenFile ? next_NtOpenFile : real_NtOpenFile)
#define CALL_CreateProcessA (next_CreateProcessA ? next_CreateProcessA : real_CreateProcessA)
#define CALL_CreateProcessW (next_CreateProcessW ? next_CreateProcessW : real_CreateProcessW)

static void chain_DeviceIoControl(ULONG_PTR prev);
static void chain_NtDeviceIoControlFile(ULONG_PTR prev);
static void chain_CreateFileA(ULONG_PTR prev);
static void chain_CreateFileW(ULONG_PTR prev);
static void chain_CloseHandle(ULONG_PTR prev);
static void chain_NtCreateFile(ULONG_PTR prev);
static void chain_NtOpenFile(ULONG_PTR prev);
static void chain_CreateProcessA(ULONG_PTR prev);
static void chain_CreateProcessW(ULONG_PTR prev);

/* ---------- hooks ---------- */

static LONG record(const char *api, HANDLE h, DWORD code, const void *in_before, const void *in, DWORD in_len,
                   const void *out, DWORD out_len, int ok, DWORD err, ULONG_PTR info)
{
    sdc_request r;
    char inhex[SDC_MAX_DUMP * 2 + 8], beforehex[SDC_MAX_DUMP * 2 + 8], outhex[SDC_MAX_DUMP * 2 + 8], line[900];
    LONG n;
    int sech;
    if (mode == SDC_MODE_PASSIVE) return 0;
    sdc_classify(code, in_before ? in_before : in, in_len, &r);
    sech = is_sec_handle(h);
    /* Log every secdrv request, plus any other IOCTL code, so unknown
     * secdrv codes (if any exist) are not missed. Other codes are logged
     * without buffer contents. */
    n = InterlockedIncrement(&seq);
    if (sdc_is_secdrv_request(r.kind) || sech) {
        hex_dump(beforehex, sizeof beforehex, in_before, in_len);
        hex_dump(inhex, sizeof inhex, in, in_len);
        hex_dump(outhex, sizeof outhex, out, out_len);
        snprintf(line, sizeof line, "#%ld %s handle=%p secdrv_handle=%d ioctl=0x%08lx kind=%s type=%s0x%08lx in_len=%lu out_len=%lu ok=%d err=%lu info=%lu in_before=%s in_after=%s out_after=%s",
                 (long)n, api, (void *)h, sech, (unsigned long)code, sdc_kind_name(r.kind), r.type_present ? "" : "n/a:",
                 (unsigned long)r.type, (unsigned long)in_len, (unsigned long)out_len, ok,
                 (unsigned long)err, (unsigned long)info, beforehex, inhex, outhex);
    } else {
        snprintf(line, sizeof line, "#%ld %s handle=%p ioctl=0x%08lx kind=not-secdrv in_len=%lu out_len=%lu ok=%d err=%lu",
                 (long)n, api, (void *)h, (unsigned long)code, (unsigned long)in_len, (unsigned long)out_len, ok, (unsigned long)err);
    }
    log_line(line);
    return n;
}

/* Should this call's full buffers be captured? Only secdrv requests or
 * requests on a tracked secdrv handle, like the detailed log lines. */
static int capture_wanted(DWORD code, HANDLE h)
{
    sdc_request r;
    if (!capture_full || mode == SDC_MODE_PASSIVE) return 0;
    sdc_classify(code, NULL, 0, &r);
    return sdc_is_secdrv_request(r.kind) || is_sec_handle(h);
}

static BOOL WINAPI hook_DeviceIoControl(HANDLE h, DWORD code, LPVOID in, DWORD in_len,
                                        LPVOID out, DWORD out_len, LPDWORD ret, LPOVERLAPPED ov)
{
    unsigned char before[SDC_MAX_DUMP];
    DWORD blen = in_len < SDC_MAX_DUMP ? in_len : SDC_MAX_DUMP;
    unsigned char *full_before = NULL;
    size_t full_got = 0;
    int full;
    BOOL ok;
    DWORD err, t0, t1;
    LONG n;
    /* The driver can change the input buffer (METHOD_NEITHER), so keep a copy. */
    if (in && blen) memcpy(before, in, blen);
    full = capture_wanted(code, h);
    if (full) full_before = safe_copy(in, in_len, &full_got);
    t0 = GetTickCount();
    ok = CALL_DeviceIoControl(h, code, in, in_len, out, out_len, ret, ov);
    err = GetLastError();
    t1 = GetTickCount();
    /* Overlapped calls may not have finished; record what is there. */
    n = record("DeviceIoControl", h, code, (in && blen) ? before : NULL, in, in_len, out, out_len, ok ? 1 : 0, ok ? 0 : err, ret ? *ret : 0);
    if (full) {
        capture_record(n, "DeviceIoControl", h, code, is_sec_handle(h), full_before, full_got, in, in_len, out, out_len,
                       ok ? 1 : 0, ok ? 0 : err, ret ? *ret : 0, t0, t1);
        if (full_before) HeapFree(GetProcessHeap(), 0, full_before);
    }
    SetLastError(err);
    return ok;
}

static NTSTATUS_ NTAPI hook_NtDeviceIoControlFile(HANDLE h, HANDLE ev, PVOID apc, PVOID ctx, IO_STATUS_BLOCK_ *iosb,
                                                 ULONG code, PVOID in, ULONG in_len, PVOID out, ULONG out_len)
{
    unsigned char before[SDC_MAX_DUMP];
    ULONG blen = in_len < SDC_MAX_DUMP ? in_len : SDC_MAX_DUMP;
    unsigned char *full_before = NULL;
    size_t full_got = 0;
    int full;
    NTSTATUS_ st;
    DWORD err, t0, t1;
    LONG n;
    if (in && blen) memcpy(before, in, blen);
    full = capture_wanted(code, h);
    if (full) full_before = safe_copy(in, in_len, &full_got);
    t0 = GetTickCount();
    st = CALL_NtDeviceIoControlFile(h, ev, apc, ctx, iosb, code, in, in_len, out, out_len);
    err = GetLastError();
    t1 = GetTickCount();
    n = record("NtDeviceIoControlFile", h, code, (in && blen) ? before : NULL, in, in_len, out, out_len, st >= 0 ? 1 : 0, (DWORD)st,
               iosb ? iosb->Information : 0);
    if (full) {
        capture_record(n, "NtDeviceIoControlFile", h, code, is_sec_handle(h), full_before, full_got, in, in_len, out, out_len,
                       st >= 0 ? 1 : 0, (DWORD)st, iosb ? iosb->Information : 0, t0, t1);
        if (full_before) HeapFree(GetProcessHeap(), 0, full_before);
    }
    SetLastError(err);
    return st;
}


/* ---------- optional child-process following ---------- */

typedef BOOL(WINAPI *CreateProcessA_fn)(LPCSTR, LPSTR, LPSECURITY_ATTRIBUTES, LPSECURITY_ATTRIBUTES, BOOL, DWORD, LPVOID, LPCSTR, LPSTARTUPINFOA, LPPROCESS_INFORMATION);
typedef BOOL(WINAPI *CreateProcessW_fn)(LPCWSTR, LPWSTR, LPSECURITY_ATTRIBUTES, LPSECURITY_ATTRIBUTES, BOOL, DWORD, LPVOID, LPCWSTR, LPSTARTUPINFOW, LPPROCESS_INFORMATION);
typedef NTSTATUS_(NTAPI *NtClose_fn)(HANDLE);
static NtClose_fn p_NtClose = NULL;
static CreateProcessA_fn real_CreateProcessA = NULL;
static CreateProcessA_fn next_CreateProcessA = NULL; /* set if another hook (e.g. SafeDiscShim) was in the chain */
static CreateProcessW_fn real_CreateProcessW = NULL;
static CreateProcessW_fn next_CreateProcessW = NULL; /* set if another hook (e.g. SafeDiscShim) was in the chain */

static void setup_follow(HMODULE self)
{
    char v[16];
    DWORD n = GetEnvironmentVariableA("LANDISC_SDC_FOLLOW_CHILDREN", v, sizeof v);
    GetModuleFileNameA(self, self_path, MAX_PATH);
    follow_children = (n > 0 && n < sizeof v && strcmp(v, "1") == 0) ? 1 : 0;
    if (follow_children && !p_NtClose) {
        HMODULE nt = GetModuleHandleA("ntdll.dll");
        if (nt) p_NtClose = (NtClose_fn)(void *)GetProcAddress(nt, "NtClose");
    }
}

/* Load this observer into a child that was created suspended (or that we
 * suspended), then resume it if the caller did not ask for a suspended
 * child. Only loads the DLL; nothing in the child is changed otherwise. */
static void follow_child(const PROCESS_INFORMATION *pi, int caller_suspended, const char *what)
{
    char line[MAX_PATH + 200];
    SIZE_T bytes = (strlen(self_path) + 1);
    LPVOID remote;
    HANDLE th;
    DWORD code = 0;
    HMODULE k32 = GetModuleHandleA("kernel32.dll");
    LPTHREAD_START_ROUTINE load = k32 ? (LPTHREAD_START_ROUTINE)(void *)GetProcAddress(k32, "LoadLibraryA") : NULL;
    int loaded = 0;
    remote = VirtualAllocEx(pi->hProcess, NULL, bytes, MEM_COMMIT | MEM_RESERVE, PAGE_READWRITE);
    if (remote && load && WriteProcessMemory(pi->hProcess, remote, self_path, bytes, NULL)) {
        th = CreateRemoteThread(pi->hProcess, NULL, 0, load, remote, 0, NULL);
        if (th) {
            WaitForSingleObject(th, 15000);
            GetExitCodeThread(th, &code);
            /* Not CloseHandle: see the note on kernelbase below. */
            if (p_NtClose) p_NtClose(th);
            loaded = code != 0;
        }
    }
    if (remote) VirtualFreeEx(pi->hProcess, remote, 0, MEM_RELEASE);
    if (!caller_suspended) ResumeThread(pi->hThread);
    snprintf(line, sizeof line, "#%ld child process pid=%lu %s observer_loaded=%d caller_suspended=%d",
             (long)InterlockedIncrement(&seq), (unsigned long)pi->dwProcessId, what, loaded, caller_suspended);
    log_line(line);
}

static BOOL WINAPI hook_CreateProcessA(LPCSTR app, LPSTR cmd, LPSECURITY_ATTRIBUTES pa, LPSECURITY_ATTRIBUTES ta,
                                      BOOL inh, DWORD flags, LPVOID env, LPCSTR dir, LPSTARTUPINFOA si, LPPROCESS_INFORMATION pi)
{
    BOOL ok;
    DWORD err;
    int caller_suspended = (flags & CREATE_SUSPENDED) != 0;
    DWORD use = follow_children ? (flags | CREATE_SUSPENDED) : flags;
    ok = CALL_CreateProcessA(app, cmd, pa, ta, inh, use, env, dir, si, pi);
    err = GetLastError();
    if (ok && follow_children && pi) {
        char what[MAX_PATH + 16];
        snprintf(what, sizeof what, "CreateProcessA %.240s", app ? app : (cmd ? cmd : "-"));
        follow_child(pi, caller_suspended, what);
    }
    SetLastError(err);
    return ok;
}

static BOOL WINAPI hook_CreateProcessW(LPCWSTR app, LPWSTR cmd, LPSECURITY_ATTRIBUTES pa, LPSECURITY_ATTRIBUTES ta,
                                      BOOL inh, DWORD flags, LPVOID env, LPCWSTR dir, LPSTARTUPINFOW si, LPPROCESS_INFORMATION pi)
{
    BOOL ok;
    DWORD err;
    int caller_suspended = (flags & CREATE_SUSPENDED) != 0;
    DWORD use = follow_children ? (flags | CREATE_SUSPENDED) : flags;
    ok = CALL_CreateProcessW(app, cmd, pa, ta, inh, use, env, dir, si, pi);
    err = GetLastError();
    if (ok && follow_children && pi) {
        char what[MAX_PATH + 16], name[MAX_PATH];
        const WCHAR *w = app ? app : cmd;
        wide_to_utf8(w, w ? wcslen(w) : 0, name, sizeof name);
        snprintf(what, sizeof what, "CreateProcessW %.240s", w ? name : "-");
        follow_child(pi, caller_suspended, what);
    }
    SetLastError(err);
    return ok;
}

/* ----- open / close hooks ----- */

typedef BOOL(WINAPI *CloseHandle_fn)(HANDLE);
static CloseHandle_fn real_CloseHandle = NULL;
static CloseHandle_fn next_CloseHandle = NULL; /* set if another hook (e.g. SafeDiscShim) was in the chain */

static HANDLE WINAPI hook_CreateFileA(LPCSTR name, DWORD acc, DWORD share, LPSECURITY_ATTRIBUTES sa,
                                     DWORD disp, DWORD flags, HANDLE tmpl)
{
    HANDLE h = CALL_CreateFileA(name, acc, share, sa, disp, flags, tmpl);
    DWORD err = GetLastError();
    if (contains_secdrv_a(name)) {
        if (h != INVALID_HANDLE_VALUE) remember_handle(h);
        log_open("CreateFileA", name, h, h != INVALID_HANDLE_VALUE, h != INVALID_HANDLE_VALUE ? 0 : err);
    }
    SetLastError(err);
    return h;
}

static HANDLE WINAPI hook_CreateFileW(LPCWSTR name, DWORD acc, DWORD share, LPSECURITY_ATTRIBUTES sa,
                                     DWORD disp, DWORD flags, HANDLE tmpl)
{
    HANDLE h = CALL_CreateFileW(name, acc, share, sa, disp, flags, tmpl);
    DWORD err = GetLastError();
    if (name && contains_secdrv_w(name, wcslen(name))) {
        char path[300];
        wide_to_utf8(name, wcslen(name), path, sizeof path);
        if (h != INVALID_HANDLE_VALUE) remember_handle(h);
        log_open("CreateFileW", path, h, h != INVALID_HANDLE_VALUE, h != INVALID_HANDLE_VALUE ? 0 : err);
    }
    SetLastError(err);
    return h;
}

static void log_native_open(const char *api, OBJATTR_ *oa, PHANDLE out, NTSTATUS_ st)
{
    if (!oa || !oa->ObjectName || !oa->ObjectName->Buffer) return;
    if (contains_secdrv_w(oa->ObjectName->Buffer, oa->ObjectName->Length / sizeof(WCHAR))) {
        char path[300];
        HANDLE h = (st >= 0 && out) ? *out : NULL;
        wide_to_utf8(oa->ObjectName->Buffer, oa->ObjectName->Length / sizeof(WCHAR), path, sizeof path);
        if (h) remember_handle(h);
        log_open(api, path, h, st >= 0, (DWORD)st);
    }
}

static NTSTATUS_ NTAPI hook_NtCreateFile(PHANDLE out, ACCESS_MASK acc, OBJATTR_ *oa, IO_STATUS_BLOCK_ *iosb,
                                        PLARGE_INTEGER as, ULONG fa, ULONG share, ULONG disp, ULONG opt,
                                        PVOID ea, ULONG ealen)
{
    NTSTATUS_ st = CALL_NtCreateFile(out, acc, oa, iosb, as, fa, share, disp, opt, ea, ealen);
    DWORD err = GetLastError();
    log_native_open("NtCreateFile", oa, out, st);
    SetLastError(err);
    return st;
}

static NTSTATUS_ NTAPI hook_NtOpenFile(PHANDLE out, ACCESS_MASK acc, OBJATTR_ *oa, IO_STATUS_BLOCK_ *iosb,
                                      ULONG share, ULONG opt)
{
    NTSTATUS_ st = CALL_NtOpenFile(out, acc, oa, iosb, share, opt);
    DWORD err = GetLastError();
    log_native_open("NtOpenFile", oa, out, st);
    SetLastError(err);
    return st;
}

static BOOL WINAPI hook_CloseHandle(HANDLE h)
{
    if (is_sec_handle(h)) {
        char line[160];
        LONG n = InterlockedIncrement(&seq);
        snprintf(line, sizeof line, "#%ld CloseHandle handle=%p secdrv_handle=1", (long)n, (void *)h);
        log_line(line);
        forget_handle(h);
    }
    return CALL_CloseHandle(h);
}

/* ----- GetProcAddress hook: hand out our wrappers for calls resolved at run time ----- */

static FARPROC WINAPI hook_GetProcAddress(HMODULE m, LPCSTR name)
{
    FARPROC p = real_GetProcAddress(m, name);
    DWORD err = GetLastError();
    if (p && name && ((ULONG_PTR)name >> 16) != 0) {
        FARPROC w = NULL;
        if (strcmp(name, "DeviceIoControl") == 0 && real_DeviceIoControl) {
            if ((void *)p == (void *)real_DeviceIoControl || (void *)p == (void *)hook_DeviceIoControl)
                w = (FARPROC)(void *)hook_DeviceIoControl;
        } else if (strcmp(name, "NtDeviceIoControlFile") == 0 || strcmp(name, "ZwDeviceIoControlFile") == 0) {
            if (!real_NtDeviceIoControlFile) real_NtDeviceIoControlFile = (NtDeviceIoControlFile_fn)(void *)p;
            w = (FARPROC)(void *)hook_NtDeviceIoControlFile;
        } else if (strcmp(name, "CreateFileA") == 0 && real_CreateFileA) {
            w = (FARPROC)(void *)hook_CreateFileA;
        } else if (strcmp(name, "CreateFileW") == 0 && real_CreateFileW) {
            w = (FARPROC)(void *)hook_CreateFileW;
        } else if (follow_children && strcmp(name, "CreateProcessA") == 0 && real_CreateProcessA) {
            w = (FARPROC)(void *)hook_CreateProcessA;
        } else if (follow_children && strcmp(name, "CreateProcessW") == 0 && real_CreateProcessW) {
            w = (FARPROC)(void *)hook_CreateProcessW;
        } else if (strcmp(name, "NtCreateFile") == 0 || strcmp(name, "ZwCreateFile") == 0) {
            if (!real_NtCreateFile) real_NtCreateFile = (NtCreateFile_fn)(void *)p;
            w = (FARPROC)(void *)hook_NtCreateFile;
        } else if (strcmp(name, "NtOpenFile") == 0 || strcmp(name, "ZwOpenFile") == 0) {
            if (!real_NtOpenFile) real_NtOpenFile = (NtOpenFile_fn)(void *)p;
            w = (FARPROC)(void *)hook_NtOpenFile;
        }
        if (w) {
            /* If another hook already replaced this function, call that hook. */
            if (strcmp(name, "DeviceIoControl") == 0) chain_DeviceIoControl((ULONG_PTR)p);
            else if (strcmp(name, "NtDeviceIoControlFile") == 0 || strcmp(name, "ZwDeviceIoControlFile") == 0) chain_NtDeviceIoControlFile((ULONG_PTR)p);
            else if (strcmp(name, "CreateFileA") == 0) chain_CreateFileA((ULONG_PTR)p);
            else if (strcmp(name, "CreateFileW") == 0) chain_CreateFileW((ULONG_PTR)p);
            else if (strcmp(name, "CreateProcessA") == 0) chain_CreateProcessA((ULONG_PTR)p);
            else if (strcmp(name, "CreateProcessW") == 0) chain_CreateProcessW((ULONG_PTR)p);
            else if (strcmp(name, "NtCreateFile") == 0 || strcmp(name, "ZwCreateFile") == 0) chain_NtCreateFile((ULONG_PTR)p);
            else if (strcmp(name, "NtOpenFile") == 0 || strcmp(name, "ZwOpenFile") == 0) chain_NtOpenFile((ULONG_PTR)p);
            char line[200];
            LONG n = InterlockedIncrement(&seq);
            snprintf(line, sizeof line, "#%ld GetProcAddress %s -> observer wrapper", (long)n, name);
            log_line(line);
            SetLastError(err);
            return w;
        }
    }
    SetLastError(err);
    return p;
}

/* ---------- chaining with other hooks ---------- */
/* Hook functions, defined below. */
static BOOL WINAPI hook_DeviceIoControl(HANDLE h, DWORD code, LPVOID in, DWORD in_len,
                                        LPVOID out, DWORD out_len, LPDWORD ret, LPOVERLAPPED ov);
static NTSTATUS_ NTAPI hook_NtDeviceIoControlFile(HANDLE h, HANDLE ev, PVOID apc, PVOID ctx, IO_STATUS_BLOCK_ *iosb,
                                                 ULONG code, PVOID in, ULONG in_len, PVOID out, ULONG out_len);
static HANDLE WINAPI hook_CreateFileA(LPCSTR name, DWORD acc, DWORD share, LPSECURITY_ATTRIBUTES sa,
                                     DWORD disp, DWORD flags, HANDLE tmpl);
static HANDLE WINAPI hook_CreateFileW(LPCWSTR name, DWORD acc, DWORD share, LPSECURITY_ATTRIBUTES sa,
                                     DWORD disp, DWORD flags, HANDLE tmpl);
static BOOL WINAPI hook_CloseHandle(HANDLE h);
static NTSTATUS_ NTAPI hook_NtCreateFile(PHANDLE out, ACCESS_MASK acc, OBJATTR_ *oa, IO_STATUS_BLOCK_ *iosb,
                                        PLARGE_INTEGER as, ULONG fa, ULONG share, ULONG disp, ULONG opt,
                                        PVOID ea, ULONG ealen);
static NTSTATUS_ NTAPI hook_NtOpenFile(PHANDLE out, ACCESS_MASK acc, OBJATTR_ *oa, IO_STATUS_BLOCK_ *iosb,
                                      ULONG share, ULONG opt);
static BOOL WINAPI hook_CreateProcessA(LPCSTR app, LPSTR cmd, LPSECURITY_ATTRIBUTES pa, LPSECURITY_ATTRIBUTES ta,
                                      BOOL inh, DWORD flags, LPVOID env, LPCSTR dir, LPSTARTUPINFOA si, LPPROCESS_INFORMATION pi);
static BOOL WINAPI hook_CreateProcessW(LPCWSTR app, LPWSTR cmd, LPSECURITY_ATTRIBUTES pa, LPSECURITY_ATTRIBUTES ta,
                                      BOOL inh, DWORD flags, LPVOID env, LPCWSTR dir, LPSTARTUPINFOW si, LPPROCESS_INFORMATION pi);

/* If an import slot or a GetProcAddress result points neither to the system
 * function nor to our wrapper, another hook (for example SafeDiscShim) is
 * already there. Our wrapper then calls that hook instead of the system
 * function, so the other hook still sees the call and answers it. The
 * observer never removes another hook from the chain. */
static void chain_DeviceIoControl(ULONG_PTR prev)
{
    if (prev && (void *)prev != (void *)hook_DeviceIoControl && real_DeviceIoControl && (void *)prev != (void *)real_DeviceIoControl)
        next_DeviceIoControl = (DeviceIoControl_fn)prev;
}
static void chain_NtDeviceIoControlFile(ULONG_PTR prev)
{
    if (prev && (void *)prev != (void *)hook_NtDeviceIoControlFile && real_NtDeviceIoControlFile && (void *)prev != (void *)real_NtDeviceIoControlFile)
        next_NtDeviceIoControlFile = (NtDeviceIoControlFile_fn)prev;
}
static void chain_CreateFileA(ULONG_PTR prev)
{
    if (prev && (void *)prev != (void *)hook_CreateFileA && real_CreateFileA && (void *)prev != (void *)real_CreateFileA)
        next_CreateFileA = (CreateFileA_fn)prev;
}
static void chain_CreateFileW(ULONG_PTR prev)
{
    if (prev && (void *)prev != (void *)hook_CreateFileW && real_CreateFileW && (void *)prev != (void *)real_CreateFileW)
        next_CreateFileW = (CreateFileW_fn)prev;
}
static void chain_CloseHandle(ULONG_PTR prev)
{
    if (prev && (void *)prev != (void *)hook_CloseHandle && real_CloseHandle && (void *)prev != (void *)real_CloseHandle)
        next_CloseHandle = (CloseHandle_fn)prev;
}
static void chain_NtCreateFile(ULONG_PTR prev)
{
    if (prev && (void *)prev != (void *)hook_NtCreateFile && real_NtCreateFile && (void *)prev != (void *)real_NtCreateFile)
        next_NtCreateFile = (NtCreateFile_fn)prev;
}
static void chain_NtOpenFile(ULONG_PTR prev)
{
    if (prev && (void *)prev != (void *)hook_NtOpenFile && real_NtOpenFile && (void *)prev != (void *)real_NtOpenFile)
        next_NtOpenFile = (NtOpenFile_fn)prev;
}
static void chain_CreateProcessA(ULONG_PTR prev)
{
    if (prev && (void *)prev != (void *)hook_CreateProcessA && real_CreateProcessA && (void *)prev != (void *)real_CreateProcessA)
        next_CreateProcessA = (CreateProcessA_fn)prev;
}
static void chain_CreateProcessW(ULONG_PTR prev)
{
    if (prev && (void *)prev != (void *)hook_CreateProcessW && real_CreateProcessW && (void *)prev != (void *)real_CreateProcessW)
        next_CreateProcessW = (CreateProcessW_fn)prev;
}


static int strieq(const char *a, const char *b)
{
    for (; *a && *b; a++, b++) {
        char x = *a, y = *b;
        if (x >= 'A' && x <= 'Z') x = (char)(x + 32);
        if (y >= 'A' && y <= 'Z') y = (char)(y + 32);
        if (x != y) return 0;
    }
    return *a == *b;
}

/* Replace one IAT slot. Returns 1 if replaced. */
static int patch_slot(ULONG_PTR *slot, void *hook)
{
    DWORD old;
    if (*slot == (ULONG_PTR)hook) return 0;
    if (!VirtualProtect(slot, sizeof *slot, PAGE_READWRITE, &old)) return 0;
    *slot = (ULONG_PTR)hook;
    VirtualProtect(slot, sizeof *slot, old, &old);
    return 1;
}

static int hook_module(HMODULE mod, HMODULE self)
{
    unsigned char *base = (unsigned char *)mod;
    IMAGE_DOS_HEADER *dos = (IMAGE_DOS_HEADER *)base;
    IMAGE_NT_HEADERS *nt;
    IMAGE_DATA_DIRECTORY dir;
    IMAGE_IMPORT_DESCRIPTOR *imp;
    int patched = 0;

    if (!mod || mod == self) return 0;
    if (dos->e_magic != IMAGE_DOS_SIGNATURE) return 0;
    nt = (IMAGE_NT_HEADERS *)(base + dos->e_lfanew);
    if (nt->Signature != IMAGE_NT_SIGNATURE) return 0;
    dir = nt->OptionalHeader.DataDirectory[IMAGE_DIRECTORY_ENTRY_IMPORT];
    if (!dir.VirtualAddress || !dir.Size) return 0;

    for (imp = (IMAGE_IMPORT_DESCRIPTOR *)(base + dir.VirtualAddress); imp->Name; imp++) {
        IMAGE_THUNK_DATA *names, *iat;
        const char *dll = (const char *)(base + imp->Name);
        int is_k32 = strieq(dll, "kernel32.dll") || strieq(dll, "kernelbase.dll");
        int is_ntdll = strieq(dll, "ntdll.dll");
        if (!is_k32 && !is_ntdll) continue;
        if (!imp->OriginalFirstThunk) continue; /* cannot match names without it */
        names = (IMAGE_THUNK_DATA *)(base + imp->OriginalFirstThunk);
        iat = (IMAGE_THUNK_DATA *)(base + imp->FirstThunk);
        for (; names->u1.AddressOfData; names++, iat++) {
            IMAGE_IMPORT_BY_NAME *bn;
            if (IMAGE_SNAP_BY_ORDINAL(names->u1.Ordinal)) continue;
            bn = (IMAGE_IMPORT_BY_NAME *)(base + names->u1.AddressOfData);
            const char *nm = (const char *)bn->Name;
            ULONG_PTR *slot = (ULONG_PTR *)&iat->u1.Function;
            if (is_k32 && strcmp(nm, "DeviceIoControl") == 0) {
                chain_DeviceIoControl(*slot);
                patched += patch_slot(slot, (void *)hook_DeviceIoControl);
            } else if (is_ntdll && (strcmp(nm, "NtDeviceIoControlFile") == 0 || strcmp(nm, "ZwDeviceIoControlFile") == 0)) {
                chain_NtDeviceIoControlFile(*slot);
                patched += patch_slot(slot, (void *)hook_NtDeviceIoControlFile);
            } else if (is_k32 && strcmp(nm, "CreateFileA") == 0) {
                chain_CreateFileA(*slot);
                patched += patch_slot(slot, (void *)hook_CreateFileA);
            } else if (is_k32 && strcmp(nm, "CreateFileW") == 0) {
                chain_CreateFileW(*slot);
                patched += patch_slot(slot, (void *)hook_CreateFileW);
            } else if (is_k32 && strcmp(nm, "GetProcAddress") == 0) {
                if (!real_GetProcAddress) real_GetProcAddress = (GetProcAddress_fn)*slot;
                patched += patch_slot(slot, (void *)hook_GetProcAddress);
            } else if (follow_children && is_k32 && strcmp(nm, "CreateProcessA") == 0) {
                chain_CreateProcessA(*slot);
                patched += patch_slot(slot, (void *)hook_CreateProcessA);
            } else if (follow_children && is_k32 && strcmp(nm, "CreateProcessW") == 0) {
                chain_CreateProcessW(*slot);
                patched += patch_slot(slot, (void *)hook_CreateProcessW);
            } else if (is_k32 && strcmp(nm, "CloseHandle") == 0) {
                chain_CloseHandle(*slot);
                patched += patch_slot(slot, (void *)hook_CloseHandle);
            } else if (is_ntdll && (strcmp(nm, "NtCreateFile") == 0 || strcmp(nm, "ZwCreateFile") == 0)) {
                chain_NtCreateFile(*slot);
                patched += patch_slot(slot, (void *)hook_NtCreateFile);
            } else if (is_ntdll && (strcmp(nm, "NtOpenFile") == 0 || strcmp(nm, "ZwOpenFile") == 0)) {
                chain_NtOpenFile(*slot);
                patched += patch_slot(slot, (void *)hook_NtOpenFile);
            }
        }
    }
    return patched;
}

static int hook_all_modules(HMODULE self)
{
    HANDLE snap = CreateToolhelp32Snapshot(TH32CS_SNAPMODULE, GetCurrentProcessId());
    MODULEENTRY32 me;
    int patched = 0;
    if (snap == INVALID_HANDLE_VALUE) return 0;
    me.dwSize = sizeof me;
    if (Module32First(snap, &me)) {
        do { patched += hook_module(me.hModule, self); } while (Module32Next(snap, &me));
    }
    CloseHandle(snap);
    return patched;
}

/* Kernel32 forwards DeviceIoControl to KernelBase on Windows 7+, and some
 * callers use GetProcAddress. Resolve the real functions directly too. */
static void resolve_real(void)
{
    HMODULE k = GetModuleHandleA("kernel32.dll");
    HMODULE n = GetModuleHandleA("ntdll.dll");
    if (!real_DeviceIoControl && k) real_DeviceIoControl = (DeviceIoControl_fn)(void *)GetProcAddress(k, "DeviceIoControl");
    if (!real_NtDeviceIoControlFile && n) real_NtDeviceIoControlFile = (NtDeviceIoControlFile_fn)(void *)GetProcAddress(n, "NtDeviceIoControlFile");
    if (!real_CreateFileA && k) real_CreateFileA = (CreateFileA_fn)(void *)GetProcAddress(k, "CreateFileA");
    if (!real_CreateFileW && k) real_CreateFileW = (CreateFileW_fn)(void *)GetProcAddress(k, "CreateFileW");
    if (!real_CloseHandle && k) real_CloseHandle = (CloseHandle_fn)(void *)GetProcAddress(k, "CloseHandle");
    if (!real_GetProcAddress && k) real_GetProcAddress = (GetProcAddress_fn)(void *)GetProcAddress(k, "GetProcAddress");
    if (!real_NtCreateFile && n) real_NtCreateFile = (NtCreateFile_fn)(void *)GetProcAddress(n, "NtCreateFile");
    if (!real_NtOpenFile && n) real_NtOpenFile = (NtOpenFile_fn)(void *)GetProcAddress(n, "NtOpenFile");
    if (!real_CreateProcessA && k) real_CreateProcessA = (CreateProcessA_fn)(void *)GetProcAddress(k, "CreateProcessA");
    if (!real_CreateProcessW && k) real_CreateProcessW = (CreateProcessW_fn)(void *)GetProcAddress(k, "CreateProcessW");
}

static DWORD WINAPI worker(LPVOID param)
{
    HMODULE self = (HMODULE)param;
    char line[256];
    int patched;
    sdc_mode m = detect_mode();
    if (m == SDC_MODE_PASSIVE) {
        /* SafeDiscShim showed up: stop recording. The hooks stay in place
         * but only call the original function and log nothing. */
        InterlockedExchange(&mode, m);
        return 0;
    }
    /* Pick up modules loaded after start (outside the loader lock). */
    patched = hook_all_modules(self);
    InterlockedExchangeAdd(&hooks_installed, patched);
    snprintf(line, sizeof line, "landisc-sdc %s observe mode, %d import slots hooked, pointer size %u. Results are never changed.",
             SDC_VERSION, patched, (unsigned)sizeof(void *));
    log_line(line);
    return 0;
}

static HMODULE g_self;

BOOL WINAPI DllMain(HINSTANCE inst, DWORD reason, LPVOID reserved)
{
    (void)reserved;
    if (reason == DLL_PROCESS_ATTACH) {
        HANDLE t;
        g_self = inst;
        DisableThreadLibraryCalls(inst);
        InitializeCriticalSection(&log_lock);
        InitializeCriticalSection(&handle_lock);
        setup_log_path(inst);
        setup_capture(inst);
        setup_follow(inst);
        /* Hook the program's own import table now, before its first
         * instruction runs, so early requests are not missed. Walking one
         * module's import table does not take the loader lock. The
         * launcher decides coexistence before loading us; the worker
         * re-checks for SafeDiscShim afterwards. */
        resolve_real();
        InterlockedExchange(&hooks_installed, hook_module(GetModuleHandleA(NULL), inst));
        {
            char line[200];
            snprintf(line, sizeof line, "landisc-sdc %s started, %ld import slots hooked in the program, pointer size %u. Results are never changed.",
                     SDC_VERSION, (long)hooks_installed, (unsigned)sizeof(void *));
            log_line(line);
        }
        if (capture_full) {
            char line[MAX_PATH + 120];
            snprintf(line, sizeof line, "landisc-sdc %s full-buffer capture ON (private folder %s). Results are never changed.",
                     SDC_VERSION, capture_dir);
            log_line(line);
        }
        /* Registry and module-list checks run outside the loader lock. */
        t = CreateThread(NULL, 0, worker, inst, 0, NULL);
        if (t) CloseHandle(t);
    }
    return TRUE;
}

/* For tests: how many import slots were hooked. */
__declspec(dllexport) LONG SdcHooksInstalled(void) { return hooks_installed; }
__declspec(dllexport) LONG SdcMode(void) { return mode; }
