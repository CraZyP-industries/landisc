/*
 * LanDiscTray.exe - LanDisc Windows 95 / 98 / ME / 2000 / XP System Tray App
 *
 * Strictly Win95-compatible Win32 APIs (WINVER=0x0400, PE subsystem 4.00):
 *   - System tray icon (Shell_NotifyIconA) with right-click quick-swap menu
 *     for disc1..discN and install slots
 *   - HTTP REST client talking to /api/v1/status, /api/v1/slots, /api/v1/library,
 *     /api/v1/slots/<slot>/load, /api/v1/slots/<slot>/eject, and optional
 *     /api/v1/apps/match + /api/v1/apps/launch (with graceful 404 fallback)
 *   - Automatic background process watcher via ToolHelp32 (CreateToolhelp32Snapshot)
 *     loaded dynamically from kernel32.dll for Win95/98/ME/2000/XP compatibility
 *   - CLI launcher mode:
 *       LanDiscTray.exe --mount disc1 simcity.iso --run "C:\SC2000\SC2000.EXE"
 *   - Startup OS, CD-ROM, Daemon Tools 3.47 / MS iSCSI, and UDF check dialog
 */

#include <windows.h>
#include <shellapi.h>
#include <tlhelp32.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <ctype.h>
#include "http_client.h"
#include "resource.h"
#include "safedisc_win.h"

#define MAX_SLOTS    16
#define MAX_IMAGES   256
#define MAX_RULES    128
#define MAX_SEEN_PID 256

typedef struct {
    int  number;
    char name[24];
    char image[128];
    char label[48];
} SlotInfo;

typedef struct {
    int  index;
    char path[128];
    char label[48];
} LibItem;

typedef struct {
    char exe[64];
    char iso[128];
} AppRule;

/* Dynamic ToolHelp32 function pointers (Win95/98/ME/2000/XP compatible) */
typedef HANDLE (WINAPI *PFN_CreateToolhelp32Snapshot)(DWORD, DWORD);
typedef BOOL   (WINAPI *PFN_Process32First)(HANDLE, LPPROCESSENTRY32);
typedef BOOL   (WINAPI *PFN_Process32Next)(HANDLE, LPPROCESSENTRY32);

static HINSTANCE g_hInst = NULL;
static HWND      g_hTrayWnd = NULL;
static HWND      g_hMainDlg = NULL;
static HICON     g_hTrayIcon = NULL;

static char      g_ini_path[MAX_PATH] = "landisc.ini";
static char      g_server_url[256]    = "http://landisc.local:8080";
static char      g_password[64]       = "";
static char      g_default_slot[24]   = "disc1";
static int       g_poll_ms            = 3000;
static int       g_auto_watch         = 1;
static int       g_server_online      = 0;
static int       g_apps_api_404       = 0;

static SlotInfo  g_slots[MAX_SLOTS];
static int       g_slot_count = 0;
static LibItem   g_lib[MAX_IMAGES];
static int       g_lib_count = 0;
static int       g_filtered_idx[MAX_IMAGES];
static int       g_filtered_count = 0;

static AppRule   g_rules[MAX_RULES];
static int       g_rule_count = 0;

static DWORD     g_seen_pids[MAX_SEEN_PID];
static int       g_seen_pid_count = 0;
static int       g_watcher_primed = 0;

static PFN_CreateToolhelp32Snapshot pCreateToolhelp32Snapshot = NULL;
static PFN_Process32First           pProcess32First = NULL;
static PFN_Process32Next            pProcess32Next = NULL;

/* ---- Programmatic 16x16 CD-ROM tray icon (zero binary blobs in git) ---- */

static HICON create_cd_icon(void) {
    /* 16x16 1-bit monochrome disc icon (clean ring + spindle hole) */
    static const BYTE and_mask[32] = {
        0xF8, 0x1F, 0xE0, 0x07, 0xC0, 0x03, 0x80, 0x01,
        0x80, 0x01, 0x00, 0x00, 0x00, 0x00, 0x01, 0x80,
        0x01, 0x80, 0x00, 0x00, 0x00, 0x00, 0x80, 0x01,
        0x80, 0x01, 0xC0, 0x03, 0xE0, 0x07, 0xF8, 0x1F
    };
    static const BYTE xor_mask[32] = {
        0x00, 0x00, 0x07, 0xE0, 0x1F, 0xF8, 0x3F, 0xFC,
        0x3F, 0x7C, 0x7E, 0x7E, 0x7C, 0x3E, 0x7C, 0x3E,
        0x7C, 0x3E, 0x7C, 0x3E, 0x7E, 0x7E, 0x3F, 0xFC,
        0x3F, 0xFC, 0x1F, 0xF8, 0x07, 0xE0, 0x00, 0x00
    };
    HICON h = CreateIcon(g_hInst, 16, 16, 1, 1, and_mask, xor_mask);
    if (!h) h = LoadIcon(NULL, IDI_APPLICATION);
    return h;
}

/* ---- INI configuration ---- */

static void init_ini_path(void) {
    char exe[MAX_PATH];
    char *slash;
    if (GetModuleFileNameA(NULL, exe, sizeof(exe)) > 0) {
        slash = strrchr(exe, '\\');
        if (slash) {
            strcpy(slash + 1, "landisc.ini");
            strncpy(g_ini_path, exe, sizeof(g_ini_path) - 1);
            g_ini_path[sizeof(g_ini_path) - 1] = '\0';
        }
    }
}

static void load_config(void) {
    char buf[4096];
    DWORD n;
    char *p;

    GetPrivateProfileStringA("Server", "Url", "http://landisc.local:8080",
                             g_server_url, sizeof(g_server_url), g_ini_path);
    GetPrivateProfileStringA("Server", "Password", "",
                             g_password, sizeof(g_password), g_ini_path);
    GetPrivateProfileStringA("Server", "DefaultSlot", "disc1",
                             g_default_slot, sizeof(g_default_slot), g_ini_path);
    g_poll_ms    = GetPrivateProfileIntA("Server", "PollMs", 3000, g_ini_path);
    g_auto_watch = GetPrivateProfileIntA("Server", "AutoWatch", 1, g_ini_path);
    if (g_poll_ms < 1000) g_poll_ms = 1000;

    g_rule_count = 0;
    n = GetPrivateProfileSectionA("Rules", buf, sizeof(buf), g_ini_path);
    p = buf;
    while (n > 0 && *p && g_rule_count < MAX_RULES) {
        char *eq = strchr(p, '=');
        if (eq && eq > p && eq[1]) {
            AppRule *r = &g_rules[g_rule_count++];
            int elen = (int)(eq - p);
            if (elen >= (int)sizeof(r->exe)) elen = (int)sizeof(r->exe) - 1;
            memcpy(r->exe, p, elen);
            r->exe[elen] = '\0';
            strncpy(r->iso, eq + 1, sizeof(r->iso) - 1);
            r->iso[sizeof(r->iso) - 1] = '\0';
        }
        p += strlen(p) + 1;
    }
}

static void save_config(void) {
    char num[16];
    int i;

    WritePrivateProfileStringA("Server", "Url", g_server_url, g_ini_path);
    WritePrivateProfileStringA("Server", "DefaultSlot", g_default_slot, g_ini_path);
    _snprintf(num, sizeof(num), "%d", g_poll_ms);
    WritePrivateProfileStringA("Server", "PollMs", num, g_ini_path);
    _snprintf(num, sizeof(num), "%d", g_auto_watch ? 1 : 0);
    WritePrivateProfileStringA("Server", "AutoWatch", num, g_ini_path);

    /* Rewrite [Rules] cleanly */
    WritePrivateProfileStringA("Rules", NULL, NULL, g_ini_path);
    for (i = 0; i < g_rule_count; i++) {
        WritePrivateProfileStringA("Rules", g_rules[i].exe, g_rules[i].iso, g_ini_path);
    }
}

/* ---- LanDisc HTTP API calls ---- */

static int api_refresh_slots(void) {
    HttpResponse resp;
    const char *p, *end;
    g_slot_count = 0;

    if (!http_request("GET", g_server_url, "/api/v1/slots", g_password, NULL, &resp)) {
        g_server_online = 0;
        return 0;
    }
    if (resp.status_code != 200 || !resp.body) {
        g_server_online = 0;
        http_free_response(&resp);
        return 0;
    }
    g_server_online = 1;
    p = resp.body;
    end = resp.body + resp.body_len;
    while (p < end && g_slot_count < MAX_SLOTS) {
        const char *ob = strchr(p, '{');
        const char *cb;
        SlotInfo *s;
        if (!ob || ob >= end) break;
        cb = strchr(ob, '}');
        if (!cb || cb >= end) break;
        s = &g_slots[g_slot_count];
        memset(s, 0, sizeof(*s));
        json_get_int(ob, cb, "number", &s->number);
        json_get_string(ob, cb, "name", s->name, sizeof(s->name));
        json_get_string(ob, cb, "image", s->image, sizeof(s->image));
        json_get_string(ob, cb, "label", s->label, sizeof(s->label));
        if (s->name[0]) g_slot_count++;
        p = cb + 1;
    }
    http_free_response(&resp);
    return 1;
}

static int api_refresh_library(void) {
    HttpResponse resp;
    const char *p, *end;
    g_lib_count = 0;

    if (!http_request("GET", g_server_url, "/api/v1/library", g_password, NULL, &resp)) {
        return 0;
    }
    if (resp.status_code != 200 || !resp.body) {
        http_free_response(&resp);
        return 0;
    }
    p = resp.body;
    end = resp.body + resp.body_len;
    while (p < end && g_lib_count < MAX_IMAGES) {
        const char *ob = strchr(p, '{');
        const char *cb;
        LibItem *it;
        if (!ob || ob >= end) break;
        cb = strchr(ob, '}');
        if (!cb || cb >= end) break;
        it = &g_lib[g_lib_count];
        memset(it, 0, sizeof(*it));
        json_get_int(ob, cb, "index", &it->index);
        json_get_string(ob, cb, "path", it->path, sizeof(it->path));
        json_get_string(ob, cb, "label", it->label, sizeof(it->label));
        if (it->path[0]) g_lib_count++;
        p = cb + 1;
    }
    http_free_response(&resp);
    return 1;
}

static int api_load_slot(const char *slot, const char *image) {
    char path[96], esc[256], body[320];
    HttpResponse resp;
    int ok = 0;

    _snprintf(path, sizeof(path), "/api/v1/slots/%s/load", slot);
    json_escape(image, esc, sizeof(esc));
    _snprintf(body, sizeof(body), "{\"image\":\"%s\"}", esc);
    if (http_request("POST", g_server_url, path, g_password, body, &resp)) {
        ok = (resp.status_code >= 200 && resp.status_code < 300);
        http_free_response(&resp);
    }
    return ok;
}

static int api_eject_slot(const char *slot) {
    char path[96];
    HttpResponse resp;
    int ok = 0;

    _snprintf(path, sizeof(path), "/api/v1/slots/%s/eject", slot);
    if (http_request("POST", g_server_url, path, g_password, NULL, &resp)) {
        ok = (resp.status_code >= 200 && resp.status_code < 300);
        http_free_response(&resp);
    }
    return ok;
}

/* Optional /api/v1/apps/match + /api/v1/apps/launch with graceful 404 fallback */
static int api_match_app(const char *exe_name, char *iso_out, int iso_sz) {
    char enc[128], path[192];
    HttpResponse resp;
    int found = 0;

    iso_out[0] = '\0';
    if (g_apps_api_404) return 0;

    url_encode(exe_name, enc, sizeof(enc));
    _snprintf(path, sizeof(path), "/api/v1/apps/match?exe=%s", enc);
    if (!http_request("GET", g_server_url, path, g_password, NULL, &resp)) {
        return 0;
    }
    if (resp.status_code == 404) {
        g_apps_api_404 = 1;
    } else if (resp.status_code == 200 && resp.body) {
        if (json_get_string(resp.body, resp.body + resp.body_len, "image", iso_out, iso_sz) && iso_out[0]) {
            found = 1;
        } else if (json_get_string(resp.body, resp.body + resp.body_len, "iso", iso_out, iso_sz) && iso_out[0]) {
            found = 1;
        }
    }
    http_free_response(&resp);
    return found;
}

static int api_launch_app_or_load(const char *exe_name, const char *slot, const char *image) {
    if (!g_apps_api_404) {
        char esc_exe[128], esc_img[256], body[440];
        HttpResponse resp;
        json_escape(exe_name, esc_exe, sizeof(esc_exe));
        json_escape(image, esc_img, sizeof(esc_img));
        _snprintf(body, sizeof(body), "{\"exe\":\"%s\",\"slot\":\"%s\",\"image\":\"%s\"}",
                  esc_exe, slot, esc_img);
        if (http_request("POST", g_server_url, "/api/v1/apps/launch", g_password, body, &resp)) {
            int code = resp.status_code;
            http_free_response(&resp);
            if (code >= 200 && code < 300) return 1;
            if (code == 404) g_apps_api_404 = 1;
        }
    }
    return api_load_slot(slot, image);
}

/* ---- Background Process Watcher (ToolHelp32) ---- */

static void init_toolhelp(void) {
    HMODULE hk = GetModuleHandleA("kernel32.dll");
    if (!hk) return;
    pCreateToolhelp32Snapshot = (PFN_CreateToolhelp32Snapshot)(void *)GetProcAddress(hk, "CreateToolhelp32Snapshot");
    pProcess32First           = (PFN_Process32First)(void *)GetProcAddress(hk, "Process32First");
    pProcess32Next            = (PFN_Process32Next)(void *)GetProcAddress(hk, "Process32Next");
}

static int pid_is_seen(DWORD pid) {
    int i;
    for (i = 0; i < g_seen_pid_count; i++) {
        if (g_seen_pids[i] == pid) return 1;
    }
    return 0;
}

static const char *match_local_rule(const char *exe_name) {
    int i;
    for (i = 0; i < g_rule_count; i++) {
        if (_stricmp(g_rules[i].exe, exe_name) == 0) {
            return g_rules[i].iso;
        }
    }
    return NULL;
}

static void poll_processes(void) {
    HANDLE snap;
    PROCESSENTRY32 pe;
    DWORD next_pids[MAX_SEEN_PID];
    int next_count = 0;

    if (!g_auto_watch || !pCreateToolhelp32Snapshot || !pProcess32First || !pProcess32Next) return;

    snap = pCreateToolhelp32Snapshot(TH32CS_SNAPPROCESS, 0);
    if (snap == INVALID_HANDLE_VALUE) return;

    pe.dwSize = sizeof(pe);
    if (pProcess32First(snap, &pe)) {
        do {
            const char *base = strrchr(pe.szExeFile, '\\');
            base = base ? (base + 1) : pe.szExeFile;

            if (next_count < MAX_SEEN_PID) {
                next_pids[next_count++] = pe.th32ProcessID;
            }
            if (g_watcher_primed && !pid_is_seen(pe.th32ProcessID)) {
                const char *iso = match_local_rule(base);
                char remote_iso[128];
                if (iso && iso[0]) {
                    api_launch_app_or_load(base, g_default_slot, iso);
                } else if (g_server_online && api_match_app(base, remote_iso, sizeof(remote_iso))) {
                    api_launch_app_or_load(base, g_default_slot, remote_iso);
                }
            }
        } while (pProcess32Next(snap, &pe));
    }
    CloseHandle(snap);

    memcpy(g_seen_pids, next_pids, next_count * sizeof(DWORD));
    g_seen_pid_count = next_count;
    g_watcher_primed = 1;
}

/* ---- OS, CD-ROM, Daemon Tools / iSCSI, and UDF Driver Check ---- */

static int reg_key_exists(HKEY root, const char *subkey) {
    HKEY hk = NULL;
    if (RegOpenKeyExA(root, subkey, 0, KEY_READ, &hk) == ERROR_SUCCESS) {
        RegCloseKey(hk);
        return 1;
    }
    return 0;
}

static int file_exists_win32(const char *path) {
    DWORD attr = GetFileAttributesA(path);
    return (attr != 0xFFFFFFFF && !(attr & FILE_ATTRIBUTE_DIRECTORY));
}

static int build_driver_report(char *out, int out_sz) {
    OSVERSIONINFOA osv;
    const char *os_name = "Windows";
    int is_win9x = 0, is_win95 = 0, is_win98me = 0, is_win2kxp = 0;
    char cd_letters[64];
    int cd_count = 0;
    int missing = 0;
    char drv[4];
    int i;

    memset(&osv, 0, sizeof(osv));
    osv.dwOSVersionInfoSize = sizeof(osv);
    GetVersionExA(&osv);

    if (osv.dwPlatformId == VER_PLATFORM_WIN32_WINDOWS) {
        is_win9x = 1;
        if (osv.dwMinorVersion == 0) { os_name = "Windows 95"; is_win95 = 1; }
        else if (osv.dwMinorVersion < 90) { os_name = "Windows 98"; is_win98me = 1; }
        else { os_name = "Windows ME"; is_win98me = 1; }
    } else if (osv.dwPlatformId == VER_PLATFORM_WIN32_NT) {
        if (osv.dwMajorVersion == 5 && osv.dwMinorVersion == 0) { os_name = "Windows 2000"; is_win2kxp = 1; }
        else if (osv.dwMajorVersion == 5 && osv.dwMinorVersion >= 1) { os_name = "Windows XP"; is_win2kxp = 1; }
        else if (osv.dwMajorVersion == 4) { os_name = "Windows NT 4.0"; }
        else { os_name = "Windows (NT 6+)"; }
    }

    cd_letters[0] = '\0';
    for (i = 0; i < 26; i++) {
        drv[0] = (char)('A' + i);
        drv[1] = ':';
        drv[2] = '\\';
        drv[3] = '\0';
        if (GetDriveTypeA(drv) == DRIVE_CDROM) {
            char tmp[8];
            _snprintf(tmp, sizeof(tmp), "%s%c:", cd_count ? ", " : "", 'A' + i);
            strncat(cd_letters, tmp, sizeof(cd_letters) - strlen(cd_letters) - 1);
            cd_count++;
        }
    }

    out[0] = '\0';
    _snprintf(out, out_sz,
        "Operating System : %s (%lu.%lu build %lu)\r\n"
        "CD-ROM Drives    : %s%s\r\n\r\n",
        os_name, osv.dwMajorVersion, osv.dwMinorVersion, osv.dwBuildNumber & 0xFFFF,
        cd_count ? cd_letters : "NONE DETECTED",
        cd_count ? " [OK]" : " [MISSING]");
    if (cd_count == 0) missing = 1;

    if (is_win9x) {
        int has_dt = reg_key_exists(HKEY_LOCAL_MACHINE, "SOFTWARE\\DT Soft\\DAEMON Tools") ||
                     reg_key_exists(HKEY_LOCAL_MACHINE, "SOFTWARE\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\DAEMON Tools") ||
                     file_exists_win32("C:\\Program Files\\D-Tools\\daemon.exe");
        int has_udf = reg_key_exists(HKEY_LOCAL_MACHINE, "SOFTWARE\\Adaptec\\UDF Reader") ||
                      reg_key_exists(HKEY_LOCAL_MACHINE, "SOFTWARE\\Roxio\\UDF Reader");

        strncat(out, "Virtual CD-ROM (Win9x): ", out_sz - strlen(out) - 1);
        if (has_dt) {
            strncat(out, "DAEMON Tools detected [OK]\r\n", out_sz - strlen(out) - 1);
        } else {
            strncat(out, "DAEMON Tools 3.47 NOT detected [RECOMMENDED]\r\n"
                         "  Install DAEMON Tools 3.47 to mount ISOs from LanDisc's SMB\r\n"
                         "  images share as a real DRIVE_CDROM with AutoRun & CD audio.\r\n",
                    out_sz - strlen(out) - 1);
            missing = 1;
        }

        strncat(out, "\r\nDVD / UDF Support: ", out_sz - strlen(out) - 1);
        if (is_win95) {
            if (has_udf) {
                strncat(out, "Adaptec/Roxio UDF Reader detected [OK]\r\n", out_sz - strlen(out) - 1);
            } else {
                strncat(out, "Windows 95 has NO native UDF support [MISSING]\r\n"
                             "  Install Adaptec/Roxio UDF Reader to read DVD-ROM images.\r\n",
                        out_sz - strlen(out) - 1);
                missing = 1;
            }
        } else if (is_win98me) {
            if (has_udf) {
                strncat(out, "Native UDF 1.02 + Adaptec/Roxio UDF Reader [OK]\r\n", out_sz - strlen(out) - 1);
            } else {
                strncat(out, "Native UDF 1.02 only (install Roxio/Adaptec UDF Reader for UDF 1.50+ DVDs).\r\n",
                        out_sz - strlen(out) - 1);
            }
        }
    } else if (is_win2kxp) {
        char sysdir[MAX_PATH], iscsicpl[MAX_PATH];
        int has_iscsi;
        GetSystemDirectoryA(sysdir, sizeof(sysdir));
        _snprintf(iscsicpl, sizeof(iscsicpl), "%s\\iscsicpl.exe", sysdir);
        has_iscsi = reg_key_exists(HKEY_LOCAL_MACHINE, "SYSTEM\\CurrentControlSet\\Services\\MSiSCSI") ||
                    file_exists_win32(iscsicpl);

        strncat(out, "Virtual CD-ROM (Win2000/XP): ", out_sz - strlen(out) - 1);
        if (has_iscsi) {
            strncat(out, "Microsoft iSCSI Initiator detected [OK]\r\n"
                         "  Connect directly to LanDisc's iSCSI CD-ROM LUN (port 3260).\r\n",
                    out_sz - strlen(out) - 1);
        } else {
            strncat(out, "Microsoft iSCSI Initiator 2.08 NOT detected [RECOMMENDED]\r\n"
                         "  Install Microsoft iSCSI Initiator 2.08 to attach LanDisc's\r\n"
                         "  native TYPE_ROM iSCSI target with live media-change events.\r\n",
                    out_sz - strlen(out) - 1);
            missing = 1;
        }
        strncat(out, "\r\nDVD / UDF Support: Native Windows 2000/XP UDF [OK]\r\n",
                out_sz - strlen(out) - 1);
    } else {
        strncat(out, "Virtual CD-ROM: Use built-in iSCSI Initiator -> LanDisc port 3260.\r\n",
                out_sz - strlen(out) - 1);
    }

    strncat(out, "\r\nClick 'Open LanDisc /clients/ Guide' to download drivers or view setup steps.",
            out_sz - strlen(out) - 1);
    return missing;
}

static INT_PTR CALLBACK DriversDlgProc(HWND hDlg, UINT msg, WPARAM wParam, LPARAM lParam) {
    (void)lParam;
    switch (msg) {
    case WM_INITDIALOG: {
        char report[2048];
        build_driver_report(report, sizeof(report));
        SetDlgItemTextA(hDlg, IDC_DRV_REPORT, report);
        return TRUE;
    }
    case WM_COMMAND:
        if (LOWORD(wParam) == IDC_BTN_OPEN_GUIDE) {
            char url[320];
            _snprintf(url, sizeof(url), "%s/clients/", g_server_url);
            ShellExecuteA(hDlg, "open", url, NULL, NULL, SW_SHOWNORMAL);
            return TRUE;
        }
        if (LOWORD(wParam) == IDCANCEL || LOWORD(wParam) == IDOK) {
            EndDialog(hDlg, 0);
            return TRUE;
        }
        break;
    }
    return FALSE;
}

/* ---- Main Dialog (Library Search, Slot Control, Rules) ---- */

static void set_main_status(const char *msg) {
    if (g_hMainDlg) SetDlgItemTextA(g_hMainDlg, IDC_MAIN_STATUS, msg);
}

static void populate_filtered_library(HWND hDlg) {
    char q[128], qlow[128];
    int i, j;

    GetDlgItemTextA(hDlg, IDC_SEARCH_EDIT, q, sizeof(q));
    for (i = 0; q[i] && i < (int)sizeof(qlow) - 1; i++) qlow[i] = (char)tolower((unsigned char)q[i]);
    qlow[i] = '\0';

    SendDlgItemMessageA(hDlg, IDC_LIB_LIST, LB_RESETCONTENT, 0, 0);
    g_filtered_count = 0;

    for (i = 0; i < g_lib_count; i++) {
        char hay[200], line[200];
        _snprintf(hay, sizeof(hay), "%s %s", g_lib[i].path, g_lib[i].label);
        for (j = 0; hay[j]; j++) hay[j] = (char)tolower((unsigned char)hay[j]);
        if (qlow[0] && !strstr(hay, qlow)) continue;

        g_filtered_idx[g_filtered_count++] = i;
        _snprintf(line, sizeof(line), "%3d  %s  [%s]",
                  g_lib[i].index, g_lib[i].path, g_lib[i].label);
        SendDlgItemMessageA(hDlg, IDC_LIB_LIST, LB_ADDSTRING, 0, (LPARAM)line);
    }
}

static void populate_rules_list(HWND hDlg) {
    int i;
    char line[220];
    SendDlgItemMessageA(hDlg, IDC_RULES_LIST, LB_RESETCONTENT, 0, 0);
    for (i = 0; i < g_rule_count; i++) {
        _snprintf(line, sizeof(line), "%s  ->  %s", g_rules[i].exe, g_rules[i].iso);
        SendDlgItemMessageA(hDlg, IDC_RULES_LIST, LB_ADDSTRING, 0, (LPARAM)line);
    }
}

static void refresh_main_dialog(HWND hDlg) {
    int i;
    char buf[160];

    api_refresh_slots();
    api_refresh_library();

    SendDlgItemMessageA(hDlg, IDC_SLOT_COMBO, CB_RESETCONTENT, 0, 0);
    for (i = 0; i < g_slot_count; i++) {
        _snprintf(buf, sizeof(buf), "%s: %s",
                  g_slots[i].name, g_slots[i].image[0] ? g_slots[i].image : "(empty)");
        SendDlgItemMessageA(hDlg, IDC_SLOT_COMBO, CB_ADDSTRING, 0, (LPARAM)buf);
    }
    if (g_slot_count > 0) SendDlgItemMessageA(hDlg, IDC_SLOT_COMBO, CB_SETCURSEL, 0, 0);

    populate_filtered_library(hDlg);
    populate_rules_list(hDlg);

    if (g_server_online) {
        _snprintf(buf, sizeof(buf), "Connected to %s (%d slots, %d images)",
                  g_server_url, g_slot_count, g_lib_count);
    } else {
        _snprintf(buf, sizeof(buf), "Offline - cannot reach %s", g_server_url);
    }
    set_main_status(buf);
}

static INT_PTR CALLBACK MainDlgProc(HWND hDlg, UINT msg, WPARAM wParam, LPARAM lParam) {
    (void)lParam;
    switch (msg) {
    case WM_INITDIALOG:
        g_hMainDlg = hDlg;
        SetDlgItemTextA(hDlg, IDC_SERVER_URL, g_server_url);
        CheckDlgButton(hDlg, IDC_CHK_WATCH, g_auto_watch ? BST_CHECKED : BST_UNCHECKED);
        refresh_main_dialog(hDlg);
        return TRUE;

    case WM_COMMAND: {
        int id = LOWORD(wParam);
        int code = HIWORD(wParam);

        if (id == IDC_SEARCH_EDIT && code == EN_CHANGE) {
            populate_filtered_library(hDlg);
            return TRUE;
        }
        if (id == IDC_BTN_CONNECT) {
            GetDlgItemTextA(hDlg, IDC_SERVER_URL, g_server_url, sizeof(g_server_url));
            g_apps_api_404 = 0;
            save_config();
            refresh_main_dialog(hDlg);
            return TRUE;
        }
        if (id == IDC_BTN_LOAD || (id == IDC_LIB_LIST && code == LBN_DBLCLK)) {
            int si = (int)SendDlgItemMessageA(hDlg, IDC_SLOT_COMBO, CB_GETCURSEL, 0, 0);
            int li = (int)SendDlgItemMessageA(hDlg, IDC_LIB_LIST, LB_GETCURSEL, 0, 0);
            if (si < 0 || si >= g_slot_count || li < 0 || li >= g_filtered_count) {
                set_main_status("Select both a slot and a library image.");
                return TRUE;
            }
            {
                const char *img = g_lib[g_filtered_idx[li]].path;
                if (api_load_slot(g_slots[si].name, img)) {
                    refresh_main_dialog(hDlg);
                    set_main_status("Loaded disc successfully.");
                } else {
                    set_main_status("Failed to load disc.");
                }
            }
            return TRUE;
        }
        if (id == IDC_BTN_EJECT) {
            int si = (int)SendDlgItemMessageA(hDlg, IDC_SLOT_COMBO, CB_GETCURSEL, 0, 0);
            if (si >= 0 && si < g_slot_count) {
                if (api_eject_slot(g_slots[si].name)) {
                    refresh_main_dialog(hDlg);
                    set_main_status("Ejected slot.");
                } else {
                    set_main_status("Failed to eject slot.");
                }
            }
            return TRUE;
        }
        if (id == IDC_BTN_RULE_ADD) {
            char exe[64], iso[128];
            GetDlgItemTextA(hDlg, IDC_RULE_EXE, exe, sizeof(exe));
            GetDlgItemTextA(hDlg, IDC_RULE_ISO, iso, sizeof(iso));
            if (!iso[0]) {
                int li = (int)SendDlgItemMessageA(hDlg, IDC_LIB_LIST, LB_GETCURSEL, 0, 0);
                if (li >= 0 && li < g_filtered_count) {
                    strncpy(iso, g_lib[g_filtered_idx[li]].path, sizeof(iso) - 1);
                    iso[sizeof(iso) - 1] = '\0';
                }
            }
            if (exe[0] && iso[0] && g_rule_count < MAX_RULES) {
                strncpy(g_rules[g_rule_count].exe, exe, sizeof(g_rules[0].exe) - 1);
                strncpy(g_rules[g_rule_count].iso, iso, sizeof(g_rules[0].iso) - 1);
                g_rule_count++;
                save_config();
                populate_rules_list(hDlg);
                SetDlgItemTextA(hDlg, IDC_RULE_EXE, "");
                SetDlgItemTextA(hDlg, IDC_RULE_ISO, "");
                set_main_status("Added auto-mount rule.");
            }
            return TRUE;
        }
        if (id == IDC_BTN_RULE_DEL) {
            int ri = (int)SendDlgItemMessageA(hDlg, IDC_RULES_LIST, LB_GETCURSEL, 0, 0);
            if (ri >= 0 && ri < g_rule_count) {
                int j;
                for (j = ri; j + 1 < g_rule_count; j++) g_rules[j] = g_rules[j + 1];
                g_rule_count--;
                save_config();
                populate_rules_list(hDlg);
                set_main_status("Removed rule.");
            }
            return TRUE;
        }
        if (id == IDC_CHK_WATCH) {
            g_auto_watch = (IsDlgButtonChecked(hDlg, IDC_CHK_WATCH) == BST_CHECKED) ? 1 : 0;
            save_config();
            return TRUE;
        }
        if (id == IDC_BTN_DRIVERS) {
            DialogBoxA(g_hInst, MAKEINTRESOURCEA(IDD_DRIVERS), hDlg, DriversDlgProc);
            return TRUE;
        }
        if (id == IDCANCEL) {
            ShowWindow(hDlg, SW_HIDE);
            return TRUE;
        }
        break;
    }
    case WM_CLOSE:
        ShowWindow(hDlg, SW_HIDE);
        return TRUE;
    }
    return FALSE;
}

static void show_main_dialog(void) {
    if (!g_hMainDlg) {
        g_hMainDlg = CreateDialogA(g_hInst, MAKEINTRESOURCEA(IDD_MAIN), g_hTrayWnd, MainDlgProc);
    }
    if (g_hMainDlg) {
        refresh_main_dialog(g_hMainDlg);
        ShowWindow(g_hMainDlg, SW_SHOW);
        SetForegroundWindow(g_hMainDlg);
    }
}

/* ---- Tray Context Menu ---- */

static void show_tray_menu(HWND hWnd) {
    HMENU hMenu = CreatePopupMenu();
    POINT pt;
    int i, j;
    char label[160];

    api_refresh_slots();
    if (g_lib_count == 0 && g_server_online) api_refresh_library();

    _snprintf(label, sizeof(label), "LanDisc (%s)", g_server_online ? "Connected" : "Offline");
    AppendMenuA(hMenu, MF_STRING | MF_GRAYED, 0, label);
    AppendMenuA(hMenu, MF_SEPARATOR, 0, NULL);

    for (i = 0; i < g_slot_count && i < 12; i++) {
        HMENU hSub = CreatePopupMenu();
        int max_items = (g_lib_count < 24) ? g_lib_count : 24;

        _snprintf(label, sizeof(label), "Current: %s",
                  g_slots[i].image[0] ? g_slots[i].image : "(empty)");
        AppendMenuA(hSub, MF_STRING | MF_GRAYED, 0, label);
        AppendMenuA(hSub, MF_STRING, IDM_EJECT_BASE + i, "Eject");
        if (max_items > 0) {
            AppendMenuA(hSub, MF_SEPARATOR, 0, NULL);
            for (j = 0; j < max_items; j++) {
                AppendMenuA(hSub, MF_STRING, IDM_LOAD_BASE + i * IDM_LOAD_STRIDE + j, g_lib[j].path);
            }
        }
        _snprintf(label, sizeof(label), "%s  [%s]",
                  g_slots[i].name, g_slots[i].label[0] ? g_slots[i].label : "empty");
        AppendMenuA(hMenu, MF_POPUP, (UINT_PTR)hSub, label);
    }

    if (g_slot_count > 0) AppendMenuA(hMenu, MF_SEPARATOR, 0, NULL);

    AppendMenuA(hMenu, MF_STRING, IDM_OPEN_MAIN, "Open Library && Rules...");
    AppendMenuA(hMenu, MF_STRING | (g_auto_watch ? MF_CHECKED : 0), IDM_TOGGLE_WATCH, "Process Auto-Mount Watcher");
    AppendMenuA(hMenu, MF_STRING, IDM_DRIVER_CHECK, "Driver && UDF Check...");
    if (sd_windows_supported() && !sd_installed())
        AppendMenuA(hMenu, MF_STRING, IDM_SAFEDISC_CHECK, "Check for SafeDisc Games...");
    AppendMenuA(hMenu, MF_STRING, IDM_REFRESH, "Refresh");
    AppendMenuA(hMenu, MF_SEPARATOR, 0, NULL);
    AppendMenuA(hMenu, MF_STRING, IDM_EXIT, "Exit");

    GetCursorPos(&pt);
    SetForegroundWindow(hWnd);
    TrackPopupMenu(hMenu, TPM_RIGHTBUTTON | TPM_BOTTOMALIGN, pt.x, pt.y, 0, hWnd, NULL);
    PostMessageA(hWnd, WM_NULL, 0, 0);
    DestroyMenu(hMenu);
}

/* ---- Hidden Tray Window Proc ---- */

static LRESULT CALLBACK TrayWndProc(HWND hWnd, UINT msg, WPARAM wParam, LPARAM lParam) {
    switch (msg) {
    case WM_TRAYICON:
        if (lParam == WM_RBUTTONUP) {
            show_tray_menu(hWnd);
            return 0;
        }
        if (lParam == WM_LBUTTONDBLCLK) {
            show_main_dialog();
            return 0;
        }
        break;

    case WM_TIMER:
        if (wParam == TIMER_WATCHER) {
            poll_processes();
            sd_check(g_server_url, g_ini_path, SD_CHECK_POLL);
            return 0;
        }
        break;

    case WM_COMMAND: {
        int id = LOWORD(wParam);
        if (id == IDM_OPEN_MAIN) {
            show_main_dialog();
            return 0;
        }
        if (id == IDM_TOGGLE_WATCH) {
            g_auto_watch = !g_auto_watch;
            save_config();
            return 0;
        }
        if (id == IDM_DRIVER_CHECK) {
            DialogBoxA(g_hInst, MAKEINTRESOURCEA(IDD_DRIVERS), hWnd, DriversDlgProc);
            return 0;
        }
        if (id == IDM_SAFEDISC_CHECK) {
            sd_check(g_server_url, g_ini_path, SD_CHECK_MANUAL);
            return 0;
        }
        if (id == IDM_REFRESH) {
            api_refresh_slots();
            api_refresh_library();
            return 0;
        }
        if (id == IDM_EXIT) {
            DestroyWindow(hWnd);
            return 0;
        }
        if (id >= IDM_EJECT_BASE && id < IDM_EJECT_BASE + MAX_SLOTS) {
            int si = id - IDM_EJECT_BASE;
            if (si >= 0 && si < g_slot_count) api_eject_slot(g_slots[si].name);
            return 0;
        }
        if (id >= IDM_LOAD_BASE && id < IDM_LOAD_BASE + MAX_SLOTS * IDM_LOAD_STRIDE) {
            int off = id - IDM_LOAD_BASE;
            int si = off / IDM_LOAD_STRIDE;
            int li = off % IDM_LOAD_STRIDE;
            if (si >= 0 && si < g_slot_count && li >= 0 && li < g_lib_count) {
                api_load_slot(g_slots[si].name, g_lib[li].path);
            }
            return 0;
        }
        break;
    }

    case WM_DESTROY: {
        sd_shutdown();
        NOTIFYICONDATAA nid;
        memset(&nid, 0, sizeof(nid));
        nid.cbSize = sizeof(nid);
        nid.hWnd = hWnd;
        nid.uID = 1;
        Shell_NotifyIconA(NIM_DELETE, &nid);
        KillTimer(hWnd, TIMER_WATCHER);
        PostQuitMessage(0);
        return 0;
    }
    }
    return DefWindowProcA(hWnd, msg, wParam, lParam);
}

/* ---- CLI Launcher Mode: --mount <slot> <image> --run "<exe>" ---- */

static char *next_token(char **pp, char *out, int out_sz) {
    char *p = *pp;
    int o = 0;
    while (*p == ' ' || *p == '\t') p++;
    if (!*p) { *pp = p; return NULL; }
    if (*p == '"') {
        p++;
        while (*p && *p != '"' && o + 1 < out_sz) out[o++] = *p++;
        if (*p == '"') p++;
    } else {
        while (*p && *p != ' ' && *p != '\t' && o + 1 < out_sz) out[o++] = *p++;
    }
    out[o] = '\0';
    *pp = p;
    return out;
}

static int try_cli_launcher(LPSTR cmdline) {
    char buf[512], tok[256];
    char slot[32], img[128], run_cmd[320];
    char *p = buf;
    int have_mount = 0;

    if (!cmdline || !cmdline[0]) return 0;
    strncpy(buf, cmdline, sizeof(buf) - 1);
    buf[sizeof(buf) - 1] = '\0';

    slot[0] = img[0] = run_cmd[0] = '\0';
    while (next_token(&p, tok, sizeof(tok))) {
        if (_stricmp(tok, "--mount") == 0 || _stricmp(tok, "/mount") == 0) {
            if (next_token(&p, slot, sizeof(slot)) && next_token(&p, img, sizeof(img))) {
                have_mount = 1;
            }
        } else if (_stricmp(tok, "--run") == 0 || _stricmp(tok, "/run") == 0) {
            while (*p == ' ' || *p == '\t') p++;
            strncpy(run_cmd, p, sizeof(run_cmd) - 1);
            run_cmd[sizeof(run_cmd) - 1] = '\0';
            break;
        }
    }

    if (!have_mount) return 0;

    if (!api_load_slot(slot, img)) {
        char msg[256];
        _snprintf(msg, sizeof(msg), "Failed to mount %s into %s on %s.", img, slot, g_server_url);
        MessageBoxA(NULL, msg, "LanDisc Launcher", MB_OK | MB_ICONSTOP);
        return 1;
    }

    if (run_cmd[0]) {
        STARTUPINFOA si;
        PROCESS_INFORMATION pi;
        memset(&si, 0, sizeof(si));
        si.cb = sizeof(si);
        memset(&pi, 0, sizeof(pi));
        if (CreateProcessA(NULL, run_cmd, NULL, NULL, FALSE, 0, NULL, NULL, &si, &pi)) {
            CloseHandle(pi.hThread);
            CloseHandle(pi.hProcess);
        } else {
            ShellExecuteA(NULL, "open", run_cmd, NULL, NULL, SW_SHOWNORMAL);
        }
    }
    return 1;
}

int WINAPI WinMain(HINSTANCE hInst, HINSTANCE hPrev, LPSTR lpCmdLine, int nCmdShow) {
    WNDCLASSA wc;
    NOTIFYICONDATAA nid;
    MSG msg;
    char report[2048];
    (void)hPrev;
    (void)nCmdShow;

    g_hInst = hInst;
    init_ini_path();
    load_config();
    http_init();

    /* CLI launcher mode (--mount <slot> <image> --run "<exe>") */
    if (try_cli_launcher(lpCmdLine)) {
        http_cleanup();
        return 0;
    }

    init_toolhelp();
    g_hTrayIcon = create_cd_icon();

    memset(&wc, 0, sizeof(wc));
    wc.lpfnWndProc   = TrayWndProc;
    wc.hInstance     = hInst;
    wc.lpszClassName = "LanDiscTrayWnd";
    if (!RegisterClassA(&wc)) {
        http_cleanup();
        return 1;
    }

    g_hTrayWnd = CreateWindowA("LanDiscTrayWnd", "LanDisc Tray", 0,
                               0, 0, 0, 0, NULL, NULL, hInst, NULL);
    if (!g_hTrayWnd) {
        http_cleanup();
        return 1;
    }

    memset(&nid, 0, sizeof(nid));
    nid.cbSize           = sizeof(nid);
    nid.hWnd             = g_hTrayWnd;
    nid.uID              = 1;
    nid.uFlags           = NIF_MESSAGE | NIF_ICON | NIF_TIP;
    nid.uCallbackMessage = WM_TRAYICON;
    nid.hIcon            = g_hTrayIcon;
    strncpy(nid.szTip, "LanDisc Virtual CD-ROM Controller", sizeof(nid.szTip) - 1);
    Shell_NotifyIconA(NIM_ADD, &nid);

    /* Initial fetch + prime process watcher */
    api_refresh_slots();
    api_refresh_library();
    poll_processes();
    SetTimer(g_hTrayWnd, TIMER_WATCHER, (UINT)g_poll_ms, NULL);

    /* Startup driver & UDF check: prompt only if missing recommended drivers */
    if (build_driver_report(report, sizeof(report)) != 0) {
        DialogBoxA(g_hInst, MAKEINTRESOURCEA(IDD_DRIVERS), g_hTrayWnd, DriversDlgProc);
    }

    sd_check(g_server_url, g_ini_path, SD_CHECK_START);

    while (GetMessageA(&msg, NULL, 0, 0)) {
        if (g_hMainDlg && IsDialogMessageA(g_hMainDlg, &msg)) continue;
        TranslateMessage(&msg);
        DispatchMessageA(&msg);
    }

    http_cleanup();
    return (int)msg.wParam;
}
