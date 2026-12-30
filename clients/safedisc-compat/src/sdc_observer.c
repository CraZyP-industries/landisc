/*
 * LanDisc SafeDisc compatibility shim (EXPERIMENTAL) - observer DLL.
 *
 * Loaded into a game process by landisc-sdc-launch.exe, only after the user
 * agrees. It watches calls to DeviceIoControl and NtDeviceIoControlFile by
 * patching import tables (IAT) of modules loaded in the process, and writes
 * a log of the requests it sees.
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
 * MIT License. Copyright (c) 2026 CraZyP Industries LLC.
 */
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <tlhelp32.h>
#include <stdio.h>
#include <string.h>

#include "sdc_protocol.h"
#include "sdc_policy.h"

#define SDC_VERSION "0.0.1-experimental"
#define SDC_MAX_DUMP 64u

typedef BOOL(WINAPI *DeviceIoControl_fn)(HANDLE, DWORD, LPVOID, DWORD, LPVOID, DWORD, LPDWORD, LPOVERLAPPED);

typedef LONG NTSTATUS_;
typedef struct { union { NTSTATUS_ Status; PVOID Pointer; } u; ULONG_PTR Information; } IO_STATUS_BLOCK_;
typedef NTSTATUS_(NTAPI *NtDeviceIoControlFile_fn)(HANDLE, HANDLE, PVOID, PVOID, IO_STATUS_BLOCK_ *,
                                                  ULONG, PVOID, ULONG, PVOID, ULONG);

static DeviceIoControl_fn real_DeviceIoControl = NULL;
static NtDeviceIoControlFile_fn real_NtDeviceIoControlFile = NULL;
static CRITICAL_SECTION log_lock;
static char log_path[MAX_PATH];
static volatile LONG mode = SDC_MODE_OBSERVE;
static volatile LONG seq = 0;
static volatile LONG hooks_installed = 0;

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

/* ---------- hooks ---------- */

static void record(const char *api, DWORD code, const void *in, DWORD in_len,
                   const void *out, DWORD out_len, int ok, DWORD err, ULONG_PTR info)
{
    sdc_request r;
    char inhex[SDC_MAX_DUMP * 2 + 8], outhex[SDC_MAX_DUMP * 2 + 8], line[512];
    LONG n;
    if (mode == SDC_MODE_PASSIVE) return;
    sdc_classify(code, in, in_len, &r);
    /* Log every secdrv request, plus any other IOCTL code, so unknown
     * secdrv codes (if any exist) are not missed. Other codes are logged
     * without buffer contents. */
    n = InterlockedIncrement(&seq);
    if (sdc_is_secdrv_request(r.kind)) {
        hex_dump(inhex, sizeof inhex, in, in_len);
        hex_dump(outhex, sizeof outhex, out, out_len);
        snprintf(line, sizeof line, "#%ld %s ioctl=0x%08lx kind=%s type=%s0x%08lx in_len=%lu out_len=%lu ok=%d err=%lu info=%lu in=%s out_after=%s",
                 (long)n, api, (unsigned long)code, sdc_kind_name(r.kind), r.type_present ? "" : "n/a:",
                 (unsigned long)r.type, (unsigned long)in_len, (unsigned long)out_len, ok,
                 (unsigned long)err, (unsigned long)info, inhex, outhex);
    } else {
        snprintf(line, sizeof line, "#%ld %s ioctl=0x%08lx kind=not-secdrv in_len=%lu out_len=%lu ok=%d err=%lu",
                 (long)n, api, (unsigned long)code, (unsigned long)in_len, (unsigned long)out_len, ok, (unsigned long)err);
    }
    log_line(line);
}

static BOOL WINAPI hook_DeviceIoControl(HANDLE h, DWORD code, LPVOID in, DWORD in_len,
                                        LPVOID out, DWORD out_len, LPDWORD ret, LPOVERLAPPED ov)
{
    BOOL ok = real_DeviceIoControl(h, code, in, in_len, out, out_len, ret, ov);
    DWORD err = GetLastError();
    /* Overlapped calls may not have finished; record what is there. */
    record("DeviceIoControl", code, in, in_len, out, out_len, ok ? 1 : 0, ok ? 0 : err, ret ? *ret : 0);
    SetLastError(err);
    return ok;
}

static NTSTATUS_ NTAPI hook_NtDeviceIoControlFile(HANDLE h, HANDLE ev, PVOID apc, PVOID ctx, IO_STATUS_BLOCK_ *iosb,
                                                 ULONG code, PVOID in, ULONG in_len, PVOID out, ULONG out_len)
{
    NTSTATUS_ st = real_NtDeviceIoControlFile(h, ev, apc, ctx, iosb, code, in, in_len, out, out_len);
    DWORD err = GetLastError();
    record("NtDeviceIoControlFile", code, in, in_len, out, out_len, st >= 0 ? 1 : 0, (DWORD)st,
           iosb ? iosb->Information : 0);
    SetLastError(err);
    return st;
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
            if (is_k32 && strcmp((const char *)bn->Name, "DeviceIoControl") == 0) {
                if (!real_DeviceIoControl) real_DeviceIoControl = (DeviceIoControl_fn)iat->u1.Function;
                patched += patch_slot((ULONG_PTR *)&iat->u1.Function, (void *)hook_DeviceIoControl);
            } else if (is_ntdll && strcmp((const char *)bn->Name, "NtDeviceIoControlFile") == 0) {
                if (!real_NtDeviceIoControlFile) real_NtDeviceIoControlFile = (NtDeviceIoControlFile_fn)iat->u1.Function;
                patched += patch_slot((ULONG_PTR *)&iat->u1.Function, (void *)hook_NtDeviceIoControlFile);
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
        setup_log_path(inst);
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
        /* Registry and module-list checks run outside the loader lock. */
        t = CreateThread(NULL, 0, worker, inst, 0, NULL);
        if (t) CloseHandle(t);
    }
    return TRUE;
}

/* For tests: how many import slots were hooked. */
__declspec(dllexport) LONG SdcHooksInstalled(void) { return hooks_installed; }
__declspec(dllexport) LONG SdcMode(void) { return mode; }
