/* Optional SafeDiscShim offer. Windows 10/11 only; newer APIs are loaded dynamically. */
#include <windows.h>
#include <shellapi.h>
#include <tlhelp32.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include "http_client.h"
#include "safedisc_core.h"
#include "safedisc_win.h"

#define SD_KEY64 0x0100
#define SD_KEY32 0x0200
#define SD_UNINSTALL "SOFTWARE\\Microsoft\\Windows\\CurrentVersion\\Uninstall"
#define SD_MAX_PIDS 1024

typedef LONG (WINAPI *PFN_RtlGetVersion)(OSVERSIONINFOW *);
typedef HANDLE (WINAPI *PFN_Snap)(DWORD, DWORD);
typedef BOOL (WINAPI *PFN_Proc)(HANDLE, LPPROCESSENTRY32);
typedef BOOL (WINAPI *PFN_QueryPath)(HANDLE, DWORD, LPSTR, PDWORD);

typedef struct {
    char found[MAX_PATH];
    int visited;
    DWORD start;
} SdScan;

typedef struct {
    const char *server;
    const char *found;
    char dir[MAX_PATH];
    char file[MAX_PATH];
    HANDLE lock;
    HANDLE process;
    DWORD error;
} SdInstall;

static int sd_busy = 0;
static int sd_declined = 0;
static int sd_inited = 0;
static char sd_found[MAX_PATH];
static DWORD sd_pids[SD_MAX_PIDS];
static int sd_pid_count = 0;
static DWORD sd_last_disc_check = 0;
static HANDLE sd_pending_process = NULL;
static char sd_pending_file[MAX_PATH];
static char sd_pending_dir[MAX_PATH];
static char sd_windows[MAX_PATH];

int sd_windows_supported(void) {
    HMODULE nt = GetModuleHandleA("ntdll.dll");
    PFN_RtlGetVersion fn;
    OSVERSIONINFOW v;
    if (!nt) return 0;
    fn = (PFN_RtlGetVersion)(void *)GetProcAddress(nt, "RtlGetVersion");
    if (!fn) return 0;
    memset(&v, 0, sizeof(v));
    v.dwOSVersionInfoSize = sizeof(v);
    if (fn(&v) != 0) return 0;
    return sd_supported_windows(v.dwMajorVersion);
}

static int key_exists(HKEY root, const char *name, REGSAM view) {
    HKEY k;
    if (RegOpenKeyExA(root, name, 0, KEY_READ | view, &k) != ERROR_SUCCESS) return 0;
    RegCloseKey(k);
    return 1;
}

static int reg_string(HKEY k, const char *name, char *out, DWORD size) {
    char raw[MAX_PATH * 2];
    DWORD type = 0, n = sizeof(raw) - 1;
    if (RegQueryValueExA(k, name, NULL, &type, (LPBYTE)raw, &n) != ERROR_SUCCESS) return 0;
    if (type != REG_SZ && type != REG_EXPAND_SZ) return 0;
    raw[n] = 0;
    if (type == REG_EXPAND_SZ) {
        DWORD m = ExpandEnvironmentStringsA(raw, out, size);
        return m > 0 && m <= size && out[0];
    }
    if (strlen(raw) >= size) return 0;
    strcpy(out, raw);
    return out[0] != 0;
}

int sd_installed(void) {
    static const REGSAM views[] = { SD_KEY64, SD_KEY32 };
    HKEY roots[2];
    int v, r;
    roots[0] = HKEY_LOCAL_MACHINE;
    roots[1] = HKEY_CURRENT_USER;
    for (v = 0; v < 2; v++) {
        if (key_exists(HKEY_LOCAL_MACHINE,
            "SOFTWARE\\Microsoft\\Windows NT\\CurrentVersion\\AppCompatFlags\\InstalledSDB\\{001827e2-fa73-4907-81de-5596bc8e3d37}",
            views[v])) return 1;
        for (r = 0; r < 2; r++) {
            HKEY k;
            DWORD i;
            if (key_exists(roots[r], SD_UNINSTALL "\\{97FE301F-3933-4406-97C0-480C21D61118}_is1", views[v]))
                return 1;
            if (RegOpenKeyExA(roots[r], SD_UNINSTALL, 0, KEY_READ | views[v], &k) != ERROR_SUCCESS)
                continue;
            for (i = 0; ; i++) {
                char sub[256], display[128];
                DWORD n = sizeof(sub);
                HKEY app;
                LONG rc = RegEnumKeyExA(k, i, sub, &n, NULL, NULL, NULL, NULL);
                if (rc == ERROR_NO_MORE_ITEMS) break;
                if (rc != ERROR_SUCCESS) continue;
                if (RegOpenKeyExA(k, sub, 0, KEY_READ | views[v], &app) == ERROR_SUCCESS) {
                    int match = reg_string(app, "DisplayName", display, sizeof(display)) &&
                                _stricmp(display, "SafeDiscShim") == 0;
                    RegCloseKey(app);
                    if (match) { RegCloseKey(k); return 1; }
                }
            }
            RegCloseKey(k);
        }
    }
    return 0;
}

static int join(char *out, const char *dir, const char *name) {
    size_t n = strlen(dir);
    const char *sep = (n && dir[n-1] == '\\') ? "" : "\\";
    if (n + strlen(sep) + strlen(name) >= MAX_PATH) return 0;
    strcpy(out, dir);
    strcat(out, sep);
    strcat(out, name);
    return 1;
}

static int prefix_dir(const char *path, const char *dir) {
    size_t n = strlen(dir);
    return n > 0 && _strnicmp(path, dir, (int)n) == 0 &&
           (path[n] == 0 || path[n] == '\\');
}

static void normalize(char *p) {
    size_t n;
    while (p[0] == '"' ) memmove(p, p+1, strlen(p));
    n = strlen(p);
    while (n > 3 && (p[n-1] == '\\' || p[n-1] == '"' || p[n-1] == ' ')) p[--n] = 0;
}

static int parent(char *p) {
    char *s = strrchr(p, '\\');
    if (!s) return 0;
    if (s == p + 2 && p[1] == ':') s[1] = 0;
    else *s = 0;
    return p[0] != 0;
}

/* Scan a bounded tree. Do not treat the Windows folder, where SafeDiscShim
 * itself installs drvmgt.dll, as a game. */
static int scan_tree(SdScan *s, const char *dir, int depth) {
    WIN32_FIND_DATAA fd;
    HANDLE h;
    char pattern[MAX_PATH], child[MAX_PATH];
    size_t n = strlen(dir);

    if (!dir[0] || prefix_dir(dir, sd_windows)) return 0;
    if (++s->visited > 1200 || GetTickCount() - s->start > 2000) return 0;

    if (!join(pattern, dir, "*")) return 0;
    h = FindFirstFileA(pattern, &fd);
    if (h == INVALID_HANDLE_VALUE) return 0;
    do {
        if (!(fd.dwFileAttributes & FILE_ATTRIBUTE_DIRECTORY)) {
            if (sd_is_marker(fd.cFileName)) {
                strcpy(s->found, dir);
                FindClose(h);
                return 1;
            }
        }
    } while (FindNextFileA(h, &fd));
    FindClose(h);

    if (depth <= 0) return 0;
    /* Don't walk the whole of a shared installation folder. */
    if (n <= 3 && depth < 2) return 0;
    if (n >= 13 && (_stricmp(dir + n - 13, "\\Program Files") == 0)) return 0;
    if (n >= 20 && _stricmp(dir + n - 20, "\\Program Files (x86)") == 0) return 0;

    h = FindFirstFileA(pattern, &fd);
    if (h == INVALID_HANDLE_VALUE) return 0;
    do {
        if ((fd.dwFileAttributes & FILE_ATTRIBUTE_DIRECTORY) &&
            !(fd.dwFileAttributes & FILE_ATTRIBUTE_REPARSE_POINT) &&
            strcmp(fd.cFileName, ".") != 0 && strcmp(fd.cFileName, "..") != 0) {
            if (join(child, dir, fd.cFileName) && scan_tree(s, child, depth - 1)) {
                FindClose(h);
                return 1;
            }
        }
        if (s->visited > 1200 || GetTickCount() - s->start > 2000) break;
    } while (FindNextFileA(h, &fd));
    FindClose(h);
    return 0;
}

static void reset_scan(SdScan *s) {
    memset(s, 0, sizeof(*s));
    s->start = GetTickCount();
    if (!GetWindowsDirectoryA(sd_windows, sizeof(sd_windows))) strcpy(sd_windows, "C:\\Windows");
}

static int scan_discs(SdScan *s) {
    int i;
    DWORD mask = GetLogicalDrives();
    for (i = 0; i < 26; i++) {
        char drv[4];
        drv[0] = (char)('A' + i); drv[1] = ':'; drv[2] = '\\'; drv[3] = 0;
        if ((mask & (1UL << i)) && GetDriveTypeA(drv) == DRIVE_CDROM) {
            if (scan_tree(s, drv, 2)) return 1;
        }
    }
    return 0;
}

static int scan_installed_programs(SdScan *s) {
    static const REGSAM views[] = { SD_KEY64, SD_KEY32 };
    int r, v;
    for (r = 0; r < 2; r++) {
        for (v = 0; v < 2; v++) {
            HKEY k;
            DWORD i;
            if (RegOpenKeyExA(r ? HKEY_CURRENT_USER : HKEY_LOCAL_MACHINE,
                              SD_UNINSTALL, 0, KEY_READ | views[v], &k) != ERROR_SUCCESS) continue;
            for (i = 0; ; i++) {
                char sub[256], dir[MAX_PATH], comma_dir[MAX_PATH];
                DWORD n = sizeof(sub);
                HKEY app;
                int found = 0;
                LONG rc = RegEnumKeyExA(k, i, sub, &n, NULL, NULL, NULL, NULL);
                if (rc == ERROR_NO_MORE_ITEMS) break;
                if (rc != ERROR_SUCCESS) continue;
                if (RegOpenKeyExA(k, sub, 0, KEY_READ | views[v], &app) == ERROR_SUCCESS) {
                    if (reg_string(app, "InstallLocation", dir, sizeof(dir))) {
                        normalize(dir);
                        if (strlen(dir) > 3) found = scan_tree(s, dir, 1);
                    }
                    if (!found && reg_string(app, "DisplayIcon", comma_dir, sizeof(comma_dir))) {
                        char *comma;
                        if (comma_dir[0] == '"') {
                            char *q = strchr(comma_dir + 1, '"');
                            if (q) *q = 0;
                            memmove(comma_dir, comma_dir + 1, strlen(comma_dir));
                        } else {
                            comma = strrchr(comma_dir, ',');
                            if (comma) *comma = 0;
                        }
                        if (parent(comma_dir) && strlen(comma_dir) > 3)
                            found = scan_tree(s, comma_dir, 1);
                    }
                    RegCloseKey(app);
                }
                if (found) { RegCloseKey(k); return 1; }
                if (s->visited > 1200 || GetTickCount() - s->start > 2000) {
                    RegCloseKey(k);
                    return 0;
                }
            }
            RegCloseKey(k);
        }
    }
    return 0;
}

static int scan_processes(SdScan *s, int only_new) {
    HMODULE k = GetModuleHandleA("kernel32.dll");
    PFN_Snap snapfn;
    PFN_Proc first, next;
    PFN_QueryPath query;
    HANDLE snap;
    PROCESSENTRY32 pe;
    static DWORD current[SD_MAX_PIDS];
    int count = 0, found = 0;

    if (!k) return 0;
    snapfn = (PFN_Snap)(void *)GetProcAddress(k, "CreateToolhelp32Snapshot");
    first = (PFN_Proc)(void *)GetProcAddress(k, "Process32First");
    next = (PFN_Proc)(void *)GetProcAddress(k, "Process32Next");
    query = (PFN_QueryPath)(void *)GetProcAddress(k, "QueryFullProcessImageNameA");
    if (!snapfn || !first || !next || !query) return 0;
    snap = snapfn(TH32CS_SNAPPROCESS, 0);
    if (snap == INVALID_HANDLE_VALUE) return 0;
    memset(&pe, 0, sizeof(pe));
    pe.dwSize = sizeof(pe);
    if (first(snap, &pe)) {
        do {
            int i, seen = 0;
            if (count < SD_MAX_PIDS) current[count++] = pe.th32ProcessID;
            if (found || pe.th32ProcessID == 0) continue;
            if (only_new) {
                for (i = 0; i < sd_pid_count; i++) {
                    if (sd_pids[i] == pe.th32ProcessID) { seen = 1; break; }
                }
            }
            if (!seen) {
                HANDLE p = OpenProcess(0x1000 /* PROCESS_QUERY_LIMITED_INFORMATION */, FALSE, pe.th32ProcessID);
                if (p) {
                    char path[MAX_PATH];
                    DWORD n = sizeof(path);
                    if (query(p, 0, path, &n) && parent(path)) {
                        /* A game's executable folder, without descending further. */
                        found = scan_tree(s, path, 0);
                    }
                    CloseHandle(p);
                }
            }
        } while (next(snap, &pe));
    }
    CloseHandle(snap);
    memcpy(sd_pids, current, count * sizeof(DWORD));
    sd_pid_count = count;
    return found;
}

static void remove_files(const char *file, const char *dir) {
    if (file[0]) DeleteFileA(file);
    if (dir[0]) RemoveDirectoryA(dir);
}

static void cleanup_pending(void) {
    if (sd_pending_process && WaitForSingleObject(sd_pending_process, 0) == WAIT_OBJECT_0) {
        CloseHandle(sd_pending_process);
        sd_pending_process = NULL;
        remove_files(sd_pending_file, sd_pending_dir);
        sd_pending_file[0] = sd_pending_dir[0] = 0;
    }
}

static int flow_installed(void *ctx) { (void)ctx; return sd_installed(); }

static int flow_ask(void *ctx) {
    SdInstall *in = (SdInstall *)ctx;
    char msg[2048];
    _snprintf(msg, sizeof(msg),
        "LanDisc found SafeDisc files in:\r\n%s\r\n\r\n"
        "SafeDiscShim 0.9.0 is a free, separate program by RibShark. "
        "It lets SafeDisc games start on Windows 10 and 11, which no longer load the old SafeDisc driver. "
        "The game will still check for its original disc.\r\n\r\n"
        "This is a pre-release that LanDisc has not tested with a real game. "
        "Your antivirus program may flag it. Plain ISO images do not pass the SafeDisc disc check yet.\r\n\r\n"
        "Download and verify the installer, then open it? Windows will ask for administrator permission.",
        in->found);
    msg[sizeof(msg)-1] = 0;
    return MessageBoxA(NULL, msg, "LanDisc - SafeDisc game found",
        MB_YESNO | MB_ICONINFORMATION | MB_DEFBUTTON2 | MB_SETFOREGROUND) == IDYES;
}

static int flow_download(void *ctx) {
    SdInstall *in = (SdInstall *)ctx;
    HttpResponse resp;
    char temp[MAX_PATH], hash[65];
    HANDLE f;
    DWORD written = 0;
    int ok = 0;

    if (_strnicmp(in->server, "http://", 7) != 0) {
        if (strstr(in->server, "://")) { in->error = ERROR_NOT_SUPPORTED; return 0; }
    }
    if (!http_download_installer(in->server, SD_INSTALLER_PATH, &resp)) return 0;
    if (resp.status_code != 200 || !resp.body) {
        http_free_response(&resp);
        return 0;
    }
    sd_sha256(resp.body, (size_t)resp.body_len, hash);
    if (resp.body_len != SD_INSTALLER_SIZE || strcmp(hash, SD_INSTALLER_SHA256) != 0) {
        in->error = ERROR_CRC;
        http_free_response(&resp);
        return 0;
    }

    if (!GetTempPathA(sizeof(temp), temp) ||
        !GetTempFileNameA(temp, "LDS", 0, in->dir)) {
        http_free_response(&resp);
        in->dir[0] = 0;
        return 0;
    }
    DeleteFileA(in->dir);
    if (!CreateDirectoryA(in->dir, NULL)) {
        in->dir[0] = 0;
        http_free_response(&resp);
        return 0;
    }
    if (!join(in->file, in->dir, SD_INSTALLER_NAME)) {
        http_free_response(&resp);
        return 0;
    }
    f = CreateFileA(in->file, GENERIC_WRITE, 0, NULL, CREATE_NEW, FILE_ATTRIBUTE_NORMAL, NULL);
    if (f != INVALID_HANDLE_VALUE) {
        ok = WriteFile(f, resp.body, (DWORD)resp.body_len, &written, NULL) &&
             written == (DWORD)resp.body_len && FlushFileBuffers(f);
        if (!CloseHandle(f)) ok = 0;
    }
    http_free_response(&resp);
    return ok;
}

static int flow_verify(void *ctx) {
    SdInstall *in = (SdInstall *)ctx;
    unsigned char buf[16384];
    SdSha256 s;
    char hash[65];
    DWORD n;
    unsigned long long total = 0;

    /* Deny writes and deletion from verification until the installer has started. */
    in->lock = CreateFileA(in->file, GENERIC_READ, FILE_SHARE_READ, NULL,
                           OPEN_EXISTING, FILE_ATTRIBUTE_NORMAL, NULL);
    if (in->lock == INVALID_HANDLE_VALUE) {
        in->lock = NULL;
        return 0;
    }
    sd_sha256_init(&s);
    for (;;) {
        if (!ReadFile(in->lock, buf, sizeof(buf), &n, NULL)) return 0;
        if (!n) break;
        total += n;
        sd_sha256_update(&s, buf, n);
    }
    sd_sha256_final(&s, hash);
    return total == SD_INSTALLER_SIZE && strcmp(hash, SD_INSTALLER_SHA256) == 0;
}

static int flow_launch(void *ctx) {
    SdInstall *in = (SdInstall *)ctx;
    SHELLEXECUTEINFOA ei;
    memset(&ei, 0, sizeof(ei));
    ei.cbSize = sizeof(ei);
    ei.fMask = SEE_MASK_NOCLOSEPROCESS | SEE_MASK_NOASYNC;
    ei.lpVerb = "runas";
    ei.lpFile = in->file;
    ei.lpDirectory = in->dir;
    ei.nShow = SW_SHOWNORMAL;
    if (!ShellExecuteExA(&ei)) {
        in->error = GetLastError();
        return 0;
    }
    in->process = ei.hProcess;
    return 1;
}

static void flow_cleanup(void *ctx, int launched) {
    SdInstall *in = (SdInstall *)ctx;
    if (in->lock) { CloseHandle(in->lock); in->lock = NULL; }
    if (launched && in->process) {
        sd_pending_process = in->process;
        strcpy(sd_pending_file, in->file);
        strcpy(sd_pending_dir, in->dir);
    } else if (!launched) {
        remove_files(in->file, in->dir);
    }
}

static void offer(const char *server, const char *ini, const char *found) {
    SdInstall in;
    SdFlow f;
    SdResult result;

    if (sd_pending_process) return;
    memset(&in, 0, sizeof(in));
    in.server = server;
    in.found = found;
    f.ctx = &in;
    f.installed = flow_installed;
    f.ask = flow_ask;
    f.download = flow_download;
    f.verify = flow_verify;
    f.launch = flow_launch;
    f.cleanup = flow_cleanup;

    result = sd_run_flow(&f);
    if (result == SD_DECLINED) {
        sd_declined = 1;
        WritePrivateProfileStringA("SafeDisc", "Declined", "1", ini);
    } else {
        /* Ask only once automatically per session if the user accepted. */
        sd_declined = 1;
    }

    switch (result) {
    case SD_DOWNLOAD_FAILED:
        if (in.error == ERROR_CRC) {
            MessageBoxA(NULL, "The downloaded SafeDiscShim installer did not match the expected SHA-256 checksum. LanDisc did not run it.",
                        "LanDisc", MB_OK | MB_ICONSTOP);
        } else {
            MessageBoxA(NULL, "LanDisc could not download SafeDiscShim from your LanDisc server over HTTP. Nothing was installed.\r\n\r\n"
                        "You can see whether the server has the installer on its /clients/ download page.",
                        "LanDisc", MB_OK | MB_ICONWARNING);
        }
        break;
    case SD_HASH_FAILED:
        MessageBoxA(NULL, "LanDisc could not verify the saved SafeDiscShim installer. It was not run.",
                    "LanDisc", MB_OK | MB_ICONSTOP);
        break;
    case SD_LAUNCH_FAILED:
        MessageBoxA(NULL, "The SafeDiscShim installer did not start. Installation may have been cancelled, or an antivirus program may have blocked it.",
                    "LanDisc", MB_OK | MB_ICONWARNING);
        break;
    default:
        break;
    }
}

void sd_check(const char *server, const char *ini, int mode) {
    SdScan s;
    int found = 0;
    int manual = mode == SD_CHECK_MANUAL;
    if (!sd_windows_supported() || sd_busy) return;
    sd_busy = 1;
    cleanup_pending();
    if (!sd_inited) {
        sd_declined = GetPrivateProfileIntA("SafeDisc", "Declined", 0, ini) != 0;
        sd_inited = 1;
    }
    if ((!manual && sd_declined) || sd_pending_process) {
        sd_busy = 0;
        return;
    }
    if (mode != SD_CHECK_POLL && sd_installed()) {
        if (manual) MessageBoxA(NULL, "SafeDiscShim is already installed.", "LanDisc", MB_OK | MB_ICONINFORMATION);
        sd_busy = 0;
        return;
    }

    reset_scan(&s);
    if (mode == SD_CHECK_POLL) {
        found = scan_processes(&s, 1);
        if (!found && GetTickCount() - sd_last_disc_check >= 30000) {
            sd_last_disc_check = GetTickCount();
            found = scan_discs(&s);
        }
    } else {
        found = scan_discs(&s);
        if (!found) found = scan_processes(&s, 0);
        if (!found) found = scan_installed_programs(&s);
        sd_last_disc_check = GetTickCount();
    }
    if (found) strcpy(sd_found, s.found);
    if (sd_should_offer(1, found, found ? sd_installed() : 0, sd_declined, manual)) {
        offer(server, ini, sd_found);
    } else if (manual) {
        MessageBoxA(NULL, "LanDisc did not find a SafeDisc game on a mounted disc, in running programs, or among installed programs.",
                    "LanDisc", MB_OK | MB_ICONINFORMATION);
    }
    sd_busy = 0;
}

void sd_shutdown(void) {
    cleanup_pending();
}
