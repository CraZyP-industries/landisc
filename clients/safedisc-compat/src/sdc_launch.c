/*
 * LanDisc SafeDisc compatibility shim (EXPERIMENTAL) - launcher.
 *
 *   landisc-sdc-launch.exe [--yes] [--observe-anyway] [--capture-full [dir]] <game.exe> [args...]
 *   landisc-sdc-launch.exe --status
 *
 * Starts one game with the observer DLL loaded into it, after asking the
 * user. It makes no system-wide changes: no drivers, services, registry
 * writes or files outside its own folder. Closing the game unloads the DLL.
 * Deleting this folder removes everything.
 *
 * If SafeDiscShim is installed, the launcher stays out of the way and starts
 * the game without the observer, unless the explicit observe-only override
 * --observe-anyway is given. The override only records; results are never
 * changed.
 *
 * --capture-full [dir] also saves the complete input and output buffers of
 * each recorded secdrv request to a private local folder (default: a
 * "landisc-sdc-private-captures" folder next to the launcher). Off by
 * default.
 *
 * MIT License. Copyright (c) 2026 CraZyP Industries LLC.
 */
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <stdio.h>
#include <string.h>
#include <wchar.h>

#include "sdc_policy.h"

#define SDC_VERSION "0.0.3-experimental"

static int uninstall_has_safediscshim(HKEY root, REGSAM extra)
{
    HKEY un;
    DWORD i;
    int found = 0;
    if (RegOpenKeyExW(root, L"SOFTWARE\\Microsoft\\Windows\\CurrentVersion\\Uninstall", 0,
                      KEY_READ | extra, &un) != ERROR_SUCCESS)
        return 0;
    for (i = 0; !found; i++) {
        wchar_t sub[256], name[256];
        char narrow[256];
        DWORD sub_len = 256, name_len = sizeof name, type = 0;
        HKEY k;
        LONG rc = RegEnumKeyExW(un, i, sub, &sub_len, NULL, NULL, NULL, NULL);
        if (rc == ERROR_NO_MORE_ITEMS) break;
        if (rc != ERROR_SUCCESS) continue;
        if (RegOpenKeyExW(un, sub, 0, KEY_READ | extra, &k) != ERROR_SUCCESS) continue;
        if (RegQueryValueExW(k, L"DisplayName", NULL, &type, (LPBYTE)name, &name_len) == ERROR_SUCCESS &&
            type == REG_SZ) {
            name[255] = 0;
            WideCharToMultiByte(CP_ACP, 0, name, -1, narrow, sizeof narrow, NULL, NULL);
            narrow[sizeof narrow - 1] = 0;
            if (sdc_name_is_safediscshim(narrow)) found = 1;
        }
        RegCloseKey(k);
    }
    RegCloseKey(un);
    return found;
}

static int safediscshim_installed(void)
{
    return uninstall_has_safediscshim(HKEY_LOCAL_MACHINE, KEY_WOW64_32KEY) ||
           uninstall_has_safediscshim(HKEY_LOCAL_MACHINE, KEY_WOW64_64KEY) ||
           uninstall_has_safediscshim(HKEY_CURRENT_USER, 0);
}

/* Read the PE machine type of an executable. Returns 0 on failure. */
static WORD pe_machine(const wchar_t *path)
{
    HANDLE f = CreateFileW(path, GENERIC_READ, FILE_SHARE_READ | FILE_SHARE_WRITE, NULL, OPEN_EXISTING, 0, NULL);
    IMAGE_DOS_HEADER dos;
    DWORD got = 0, sig;
    WORD machine = 0;
    LONG lfanew;
    if (f == INVALID_HANDLE_VALUE) return 0;
    if (ReadFile(f, &dos, sizeof dos, &got, NULL) && got == sizeof dos && dos.e_magic == IMAGE_DOS_SIGNATURE) {
        lfanew = dos.e_lfanew;
        if (SetFilePointer(f, lfanew, NULL, FILE_BEGIN) != INVALID_SET_FILE_POINTER &&
            ReadFile(f, &sig, sizeof sig, &got, NULL) && sig == IMAGE_NT_SIGNATURE &&
            ReadFile(f, &machine, sizeof machine, &got, NULL)) {
            /* ok */
        } else {
            machine = 0;
        }
    }
    CloseHandle(f);
    return machine;
}

static const char *machine_name(WORD m)
{
    switch (m) {
    case IMAGE_FILE_MACHINE_I386: return "32-bit x86";
    case IMAGE_FILE_MACHINE_AMD64: return "64-bit x64";
    default: return "other/unknown";
    }
}

static void own_dir(wchar_t *dir, size_t n)
{
    DWORD len = GetModuleFileNameW(NULL, dir, (DWORD)n);
    wchar_t *slash;
    if (len == 0 || len >= n) { dir[0] = 0; return; }
    slash = wcsrchr(dir, L'\\');
    if (slash) *(slash + 1) = 0;
}

static void usage(void)
{
    printf("LanDisc SafeDisc compatibility observer %s\n", SDC_VERSION);
    printf("EXPERIMENTAL. It records what a game asks the SafeDisc driver for.\n");
    printf("It does not answer those requests, so it does not make a game start yet.\n\n");
    printf("Usage:\n");
    printf("  landisc-sdc-launch.exe [--yes] [--observe-anyway] [--capture-full [dir]] <game.exe> [args...]\n");
    printf("  landisc-sdc-launch.exe --status\n\n");
    printf("  --yes             skip the consent question (for scripts)\n");
    printf("  --observe-anyway  observe-only override: load the observer even if\n");
    printf("                    SafeDiscShim is installed. It only records and never\n");
    printf("                    changes a result.\n");
    printf("  --capture-full    also save complete request and reply buffers to a\n");
    printf("                    private local folder (optional absolute path dir)\n");
    printf("  --follow-children also load the observer into programs the game starts,\n");
    printf("                    such as game.ICD. Off by default; only records.\n");
    printf("  --status          report whether SafeDiscShim is installed\n");
}

/* Ask the user. Returns 1 if they agree. */
static int ask_consent(const wchar_t *game)
{
    char answer[16];
    printf("LanDisc SafeDisc compatibility observer %s (EXPERIMENTAL)\n\n", SDC_VERSION);
    wprintf(L"Game: %ls\n\n", game);
    printf("This will start the game with a small LanDisc DLL loaded into it.\n");
    printf("The DLL only writes down the requests the game sends to the SafeDisc\n");
    printf("driver (secdrv.sys). It does not change any answer, and it does not\n");
    printf("change the game, its files, or its disc check.\n");
    printf("Nothing is installed system-wide. It only affects this one launch.\n");
    printf("Antivirus software may warn about programs that load a DLL into another\n");
    printf("program. This build is not code-signed.\n\n");
    printf("Continue? [y/N] ");
    fflush(stdout);
    if (!fgets(answer, sizeof answer, stdin)) return 0;
    return answer[0] == 'y' || answer[0] == 'Y';
}

static int inject(HANDLE proc, const wchar_t *dll)
{
    SIZE_T bytes = (wcslen(dll) + 1) * sizeof(wchar_t);
    LPVOID remote = VirtualAllocEx(proc, NULL, bytes, MEM_COMMIT | MEM_RESERVE, PAGE_READWRITE);
    HMODULE k32 = GetModuleHandleW(L"kernel32.dll");
    LPTHREAD_START_ROUTINE load = k32 ? (LPTHREAD_START_ROUTINE)(void *)GetProcAddress(k32, "LoadLibraryW") : NULL;
    HANDLE th;
    DWORD code = 0;
    if (!remote || !load) return 0;
    if (!WriteProcessMemory(proc, remote, dll, bytes, NULL)) { VirtualFreeEx(proc, remote, 0, MEM_RELEASE); return 0; }
    th = CreateRemoteThread(proc, NULL, 0, load, remote, 0, NULL);
    if (!th) { VirtualFreeEx(proc, remote, 0, MEM_RELEASE); return 0; }
    WaitForSingleObject(th, 15000);
    GetExitCodeThread(th, &code);
    CloseHandle(th);
    VirtualFreeEx(proc, remote, 0, MEM_RELEASE);
    /* On 64-bit the thread exit code is only the low 32 bits of the module
     * handle, so a nonzero value means loaded. */
    return code != 0;
}

int wmain(int argc, wchar_t **argv)
{
    int i = 1, yes = 0, anyway = 0, status_only = 0, capture = 0, follow = 0;
    const wchar_t *capture_dir_arg = NULL;
    wchar_t capture_dir[MAX_PATH];
    const wchar_t *game;
    wchar_t dir[MAX_PATH], dll[MAX_PATH], cmdline[32768];
    wchar_t game_full[MAX_PATH];
    WORD gm, dm;
    STARTUPINFOW si;
    PROCESS_INFORMATION pi;
    DWORD exit_code = 1;
    sdc_env env;
    int installed;

    for (; i < argc; i++) {
        if (wcscmp(argv[i], L"--yes") == 0) yes = 1;
        else if (wcscmp(argv[i], L"--observe-anyway") == 0) anyway = 1;
        else if (wcscmp(argv[i], L"--follow-children") == 0) follow = 1;
        else if (wcscmp(argv[i], L"--capture-full") == 0) {
            capture = 1;
            /* An optional folder follows, if it is not another option and
             * not the last argument (which is the game). */
            if (i + 2 < argc && argv[i + 1][0] != L'-' &&
                (wcschr(argv[i + 1], L'\\') || wcschr(argv[i + 1], L':')))
                capture_dir_arg = argv[++i];
        }
        else if (wcscmp(argv[i], L"--status") == 0) status_only = 1;
        else if (wcscmp(argv[i], L"--help") == 0 || wcscmp(argv[i], L"/?") == 0) { usage(); return 0; }
        else break;
    }

    installed = safediscshim_installed();
    if (status_only) {
        printf("LanDisc SafeDisc compatibility observer %s\n", SDC_VERSION);
        printf("SafeDiscShim installed: %s\n", installed ? "yes" : "no");
        printf("Launcher is %u-bit.\n", (unsigned)(sizeof(void *) * 8));
        return 0;
    }
    if (i >= argc) { usage(); return 2; }
    game = argv[i];

    if (!GetFullPathNameW(game, MAX_PATH, game_full, NULL)) { fwprintf(stderr, L"Bad path: %ls\n", game); return 2; }
    gm = pe_machine(game_full);
    if (!gm) { fwprintf(stderr, L"Not a Windows program, or not found: %ls\n", game_full); return 2; }

    own_dir(dir, MAX_PATH);
    swprintf(dll, MAX_PATH, L"%lslandisc-sdc-observer.dll", dir);
    dm = pe_machine(dll);

    memset(&env, 0, sizeof env);
    env.safediscshim_installed = installed;
    env.user_force_observe = anyway;

    /* Build the command line: quoted game path plus remaining args. */
    cmdline[0] = 0;
    swprintf(cmdline, 32768, L"\"%ls\"", game_full);
    for (i++; i < argc; i++) {
        size_t used = wcslen(cmdline);
        swprintf(cmdline + used, 32768 - used, L" \"%ls\"", argv[i]);
    }

    memset(&si, 0, sizeof si);
    si.cb = sizeof si;
    memset(&pi, 0, sizeof pi);

    if (sdc_choose_mode(&env) == SDC_MODE_PASSIVE) {
        printf("SafeDiscShim is installed. LanDisc stays out of the way and starts the game normally.\n");
        printf("Use --observe-anyway to record requests as well (results are still never changed).\n");
        if (!CreateProcessW(game_full, cmdline, NULL, NULL, FALSE, 0, NULL, NULL, &si, &pi)) {
            fprintf(stderr, "Could not start the game (error %lu).\n", (unsigned long)GetLastError());
            return 1;
        }
        WaitForSingleObject(pi.hProcess, INFINITE);
        GetExitCodeProcess(pi.hProcess, &exit_code);
        CloseHandle(pi.hThread); CloseHandle(pi.hProcess);
        return (int)exit_code;
    }

    if (!dm) { fwprintf(stderr, L"Observer DLL not found next to the launcher: %ls\n", dll); return 1; }
    if (dm != gm) {
        fprintf(stderr, "The game is %s but this observer is %s. Use the matching LanDisc build.\n",
                machine_name(gm), machine_name(dm));
        return 1;
    }
    if (gm != IMAGE_FILE_MACHINE_I386 && gm != IMAGE_FILE_MACHINE_AMD64) {
        fprintf(stderr, "Unsupported program type (%s).\n", machine_name(gm));
        return 1;
    }

    if (!yes && !ask_consent(game_full)) { printf("Cancelled. Nothing was started or changed.\n"); return 3; }

    if (anyway) SetEnvironmentVariableW(L"LANDISC_SDC_OBSERVE_ANYWAY", L"1");

    if (follow) SetEnvironmentVariableW(L"LANDISC_SDC_FOLLOW_CHILDREN", L"1");
    else SetEnvironmentVariableW(L"LANDISC_SDC_FOLLOW_CHILDREN", NULL);

    if (capture) {
        if (capture_dir_arg) {
            if (!GetFullPathNameW(capture_dir_arg, MAX_PATH, capture_dir, NULL)) capture_dir[0] = 0;
        } else {
            swprintf(capture_dir, MAX_PATH, L"%lslandisc-sdc-private-captures", dir);
        }
        SetEnvironmentVariableW(L"LANDISC_SDC_FULL_CAPTURE", L"1");
        if (capture_dir[0]) SetEnvironmentVariableW(L"LANDISC_SDC_CAPTURE_DIR", capture_dir);
        wprintf(L"Full-buffer capture on. Private folder: %ls\n", capture_dir);
    } else {
        /* Make sure a setting inherited from the parent cannot turn it on. */
        SetEnvironmentVariableW(L"LANDISC_SDC_FULL_CAPTURE", NULL);
    }

    if (!CreateProcessW(game_full, cmdline, NULL, NULL, FALSE, CREATE_SUSPENDED, NULL, NULL, &si, &pi)) {
        fprintf(stderr, "Could not start the game (error %lu).\n", (unsigned long)GetLastError());
        return 1;
    }
    if (!inject(pi.hProcess, dll)) {
        fprintf(stderr, "Could not load the observer (error %lu). The game will run without it.\n",
                (unsigned long)GetLastError());
    } else {
        wprintf(L"Observer loaded. Log: %lslandisc-sdc-observe-%lu.log\n", dir, (unsigned long)pi.dwProcessId);
    }
    ResumeThread(pi.hThread);
    WaitForSingleObject(pi.hProcess, INFINITE);
    GetExitCodeProcess(pi.hProcess, &exit_code);
    CloseHandle(pi.hThread); CloseHandle(pi.hProcess);
    return (int)exit_code;
}
