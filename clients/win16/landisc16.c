/*
 * LANDISC16.EXE - LanDisc Windows 3.1 Win16 Controller & App Launcher
 *
 * Native 16-bit Windows (NE) application talking to LanDisc via the _LANDISC
 * control share (STATUS.TXT, LIBRARY.TXT, COMMAND.TXT, RESULT.TXT) - works on
 * Windows 3.1 and Windows for Workgroups 3.11 without Winsock.
 *
 * CLI Launcher Mode (for Program Manager icons):
 *   LANDISC16.EXE /LOAD disc1 MYST.ISO /RUN C:\MYST\MYST.EXE
 *
 * Build with Open Watcom:
 *   wcl -ml -os -bt=windows -zq -wx -zu -l=windows -fe=LANDISC16.EXE landisc16.c
 *   wrc -q -bt=windows -i=$WATCOM/h/win landisc16.rc LANDISC16.EXE
 */

#include <windows.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <ctype.h>
#include <dos.h>
#include "resource.h"

#ifndef DRIVE_CDROM
#define DRIVE_CDROM 5
#endif

#define MAX_SLOTS   16
#define MAX_IMAGES  128
#define MAX_PATHLEN 96
#define MAX_LINE    160

typedef struct {
    int  number;
    char name[16];
    char label[20];
    char image[64];
} SlotInfo;

typedef struct {
    int  index;
    char path[64];
    char label[24];
} LibItem;

static HINSTANCE g_hInst;
static HWND      g_hMain = NULL;
static HWND      g_hSlots = NULL;
static HWND      g_hLib = NULL;
static HWND      g_hStatus = NULL;

static char     g_dir[MAX_PATHLEN] = "Z:\\";
static SlotInfo g_slots[MAX_SLOTS];
static int      g_slot_count = 0;
static LibItem  g_lib[MAX_IMAGES];
static int      g_lib_count = 0;

static char     g_launch_slot[20] = "disc1";
static char     g_launch_img[64]  = "";
static char     g_launch_exe[128] = "";

/* ---- String & path helpers ---- */

static void trim_crlf(char *s) {
    int n = (int)strlen(s);
    while (n > 0 && (s[n - 1] == '\r' || s[n - 1] == '\n' || s[n - 1] == ' ' || s[n - 1] == '\t')) {
        s[--n] = '\0';
    }
}

static void join_path(char *out, int outsz, const char *dir, const char *file) {
    int len = (int)strlen(dir);
    if (len > 0 && (dir[len - 1] == '\\' || dir[len - 1] == '/')) {
        _snprintf(out, outsz, "%s%s", dir, file);
    } else {
        _snprintf(out, outsz, "%s\\%s", dir, file);
    }
    out[outsz - 1] = '\0';
}

static int file_exists(const char *path) {
    FILE *f = fopen(path, "rb");
    if (!f) return 0;
    fclose(f);
    return 1;
}

static int is_control_dir(const char *dir) {
    char p1[MAX_PATHLEN], p2[MAX_PATHLEN];
    join_path(p1, sizeof(p1), dir, "STATUS.TXT");
    join_path(p2, sizeof(p2), dir, "COMMAND.TXT");
    return file_exists(p1) && file_exists(p2);
}

static void find_control_dir(void) {
    char buf[MAX_PATHLEN];
    const char *env;
    char probe[8];
    int d;

    GetPrivateProfileString("LanDisc", "ControlDir", "", buf, sizeof(buf), "LANDISC.INI");
    if (buf[0] && is_control_dir(buf)) {
        strncpy(g_dir, buf, sizeof(g_dir) - 1);
        g_dir[sizeof(g_dir) - 1] = '\0';
        return;
    }
    env = getenv("LANDISC_DIR");
    if (env && env[0] && is_control_dir(env)) {
        strncpy(g_dir, env, sizeof(g_dir) - 1);
        g_dir[sizeof(g_dir) - 1] = '\0';
        return;
    }
    if (is_control_dir(".")) {
        strcpy(g_dir, ".");
        return;
    }
    for (d = 'Z'; d >= 'D'; d--) {
        probe[0] = (char)d;
        probe[1] = ':';
        probe[2] = '\\';
        probe[3] = '\0';
        if (is_control_dir(probe)) {
            strcpy(g_dir, probe);
            return;
        }
    }
    if (buf[0]) {
        strncpy(g_dir, buf, sizeof(g_dir) - 1);
        g_dir[sizeof(g_dir) - 1] = '\0';
    }
}

/* ---- CD-ROM driver check (GetDriveType + INT 2Fh MSCDEX/SHSUCDX) ---- */

static int detect_cdrom_drives(char *letters_out, int outsz) {
    int count = 0;
    int i;
    union REGS r;

    letters_out[0] = '\0';

    /* 1. Win16/Win32 GetDriveType check for DRIVE_CDROM */
    for (i = 0; i < 26; i++) {
        UINT dt = GetDriveType(i);
        if (dt == DRIVE_CDROM) {
            char tmp[8];
            _snprintf(tmp, sizeof(tmp), "%s%c:", count ? ", " : "", 'A' + i);
            strncat(letters_out, tmp, outsz - strlen(letters_out) - 1);
            count++;
        }
    }

    /* 2. MSCDEX / SHSUCDX check via INT 2Fh AX=1500h (Windows 3.1 reports
          MSCDEX drives as DRIVE_REMOTE in GetDriveType, so check INT 2Fh too) */
    if (count == 0) {
        r.x.ax = 0x1500;
        r.x.bx = 0x0000;
        int86(0x2F, &r, &r);
        if (r.x.bx > 0) {
            int first = (int)r.x.cx;
            int n = (int)r.x.bx;
            for (i = 0; i < n && i < 8; i++) {
                char tmp[8];
                _snprintf(tmp, sizeof(tmp), "%s%c:", count ? ", " : "", 'A' + first + i);
                strncat(letters_out, tmp, outsz - strlen(letters_out) - 1);
                count++;
            }
        }
    }
    return count;
}

static void show_driver_check_dialog(HWND hWnd, int only_if_missing) {
    char letters[64];
    char msg[512];
    int n = detect_cdrom_drives(letters, sizeof(letters));

    if (n > 0) {
        if (only_if_missing) return;
        _snprintf(msg, sizeof(msg),
            "CD-ROM Driver Check: OK\r\n\r\n"
            "Detected %d CD-ROM drive(s): %s\r\n\r\n"
            "Control Share: %s\r\n"
            "MSCDEX / SHSUCDX is active for Windows 3.1.",
            n, letters, g_dir);
        MessageBox(hWnd, msg, "LanDisc Driver Check", MB_OK | MB_ICONINFORMATION);
    } else {
        _snprintf(msg, sizeof(msg),
            "No CD-ROM drive (MSCDEX / SHSUCDX) was detected.\r\n\r\n"
            "For real CD-ROM access in Windows 3.1 with low DOS RAM usage,\r\n"
            "load the lean LanDisc stack before starting Windows:\r\n\r\n"
            "CONFIG.SYS:\r\n"
            "  DEVICEHIGH=C:\\LANDISC\\NETDRIVE.SYS\r\n\r\n"
            "AUTOEXEC.BAT:\r\n"
            "  LH C:\\LANDISC\\PKTDRV.COM 0x60\r\n"
            "  LH C:\\LANDISC\\SHSUCDX.COM /D:NETCD001\r\n\r\n"
            "(Control share swaps still work over mapped network drives.)");
        MessageBox(hWnd, msg, "LanDisc - CD-ROM Driver Missing", MB_OK | MB_ICONEXCLAMATION);
    }
}

/* ---- Control share I/O ---- */

static int load_slots(void) {
    char path[MAX_PATHLEN], line[MAX_LINE];
    FILE *f;
    g_slot_count = 0;
    join_path(path, sizeof(path), g_dir, "STATUS.TXT");
    f = fopen(path, "r");
    if (!f) return 0;

    while (fgets(line, sizeof(line), f) && g_slot_count < MAX_SLOTS) {
        int num = 0;
        char name[16], disc[20], img[64];
        trim_crlf(line);
        if (!isdigit((unsigned char)line[0])) continue;
        name[0] = disc[0] = img[0] = '\0';
        if (sscanf(line, "%d %15s %19s %63[^\r\n]", &num, name, disc, img) >= 3) {
            SlotInfo *s = &g_slots[g_slot_count++];
            s->number = num;
            strncpy(s->name, name, sizeof(s->name) - 1);
            s->name[sizeof(s->name) - 1] = '\0';
            strncpy(s->label, disc, sizeof(s->label) - 1);
            s->label[sizeof(s->label) - 1] = '\0';
            strncpy(s->image, img[0] ? img : "-", sizeof(s->image) - 1);
            s->image[sizeof(s->image) - 1] = '\0';
        }
    }
    fclose(f);
    return g_slot_count;
}

static int load_library(void) {
    char path[MAX_PATHLEN], line[MAX_LINE];
    FILE *f;
    g_lib_count = 0;
    join_path(path, sizeof(path), g_dir, "LIBRARY.TXT");
    f = fopen(path, "r");
    if (!f) return 0;

    while (fgets(line, sizeof(line), f) && g_lib_count < MAX_IMAGES) {
        int idx = 0;
        char imgpath[64], label[24];
        char *p = line;
        trim_crlf(line);
        while (*p == ' ' || *p == '\t') p++;
        if (!isdigit((unsigned char)*p)) continue;
        imgpath[0] = label[0] = '\0';
        if (sscanf(p, "%d %63s %23[^\r\n]", &idx, imgpath, label) >= 2) {
            LibItem *it = &g_lib[g_lib_count++];
            it->index = idx;
            strncpy(it->path, imgpath, sizeof(it->path) - 1);
            it->path[sizeof(it->path) - 1] = '\0';
            strncpy(it->label, label, sizeof(it->label) - 1);
            it->label[sizeof(it->label) - 1] = '\0';
        }
    }
    fclose(f);
    return g_lib_count;
}

static int command_is_cleared(const char *cmdpath) {
    FILE *f = fopen(cmdpath, "r");
    char line[MAX_LINE];
    int cleared = 1;
    if (!f) return 0;
    while (fgets(line, sizeof(line), f)) {
        char *p = line;
        trim_crlf(line);
        while (*p == ' ' || *p == '\t') p++;
        if (*p == '\0' || *p == '#') continue;
        cleared = 0;
        break;
    }
    fclose(f);
    return cleared;
}

static void read_last_result(char *out, int outsz) {
    char path[MAX_PATHLEN], line[MAX_LINE];
    FILE *f;
    out[0] = '\0';
    join_path(path, sizeof(path), g_dir, "RESULT.TXT");
    f = fopen(path, "r");
    if (!f) return;
    while (fgets(line, sizeof(line), f)) {
        trim_crlf(line);
        if (strncmp(line, "OK ", 3) == 0 || strncmp(line, "ERR ", 4) == 0) {
            strncpy(out, line, outsz - 1);
            out[outsz - 1] = '\0';
        }
    }
    fclose(f);
}

static int send_command(const char *cmdline, char *res_out, int res_sz) {
    char path[MAX_PATHLEN];
    FILE *f;
    DWORD start;

    join_path(path, sizeof(path), g_dir, "COMMAND.TXT");
    f = fopen(path, "wb");
    if (!f) {
        _snprintf(res_out, res_sz, "ERR cannot write %s", path);
        return 0;
    }
    fprintf(f, "%s\r\n", cmdline);
    fclose(f);

    start = GetTickCount();
    while ((GetTickCount() - start) < 10000UL) {
        MSG msg;
        if (PeekMessage(&msg, NULL, 0, 0, PM_REMOVE)) {
            TranslateMessage(&msg);
            DispatchMessage(&msg);
        }
        if (command_is_cleared(path)) {
            read_last_result(res_out, res_sz);
            if (!res_out[0]) strncpy(res_out, "OK command completed.", res_sz - 1);
            return (strncmp(res_out, "ERR ", 4) != 0);
        }
    }
    strncpy(res_out, "WARN sent; timed out waiting for server.", res_sz - 1);
    return 1;
}

/* ---- GUI Refresh ---- */

static void set_status(const char *s) {
    if (g_hStatus) SetWindowText(g_hStatus, s);
}

static void refresh_lists(void) {
    int i;
    char buf[120];

    SendMessage(g_hSlots, LB_RESETCONTENT, 0, 0L);
    SendMessage(g_hLib, LB_RESETCONTENT, 0, 0L);

    load_slots();
    load_library();

    for (i = 0; i < g_slot_count; i++) {
        _snprintf(buf, sizeof(buf), "%-8s  %-16s  %s",
                  g_slots[i].name, g_slots[i].label, g_slots[i].image);
        SendMessage(g_hSlots, LB_ADDSTRING, 0, (LPARAM)(LPSTR)buf);
    }
    if (g_slot_count > 0) SendMessage(g_hSlots, LB_SETCURSEL, 0, 0L);

    for (i = 0; i < g_lib_count; i++) {
        _snprintf(buf, sizeof(buf), "%3d  %-36s  %s",
                  g_lib[i].index, g_lib[i].path, g_lib[i].label);
        SendMessage(g_hLib, LB_ADDSTRING, 0, (LPARAM)(LPSTR)buf);
    }
    if (g_lib_count > 0) SendMessage(g_hLib, LB_SETCURSEL, 0, 0L);

    if (g_slot_count == 0) {
        _snprintf(buf, sizeof(buf), "No STATUS.TXT at %s (click Set Folder...)", g_dir);
    } else {
        _snprintf(buf, sizeof(buf), "Connected to %s (%d slots, %d images)",
                  g_dir, g_slot_count, g_lib_count);
    }
    set_status(buf);
}

/* ---- Dialogs ---- */

static void update_launcher_cmdline(HWND hDlg) {
    char slot[24], img[64], exe[128], cmd[256];
    GetDlgItemText(hDlg, IDC_L_SLOT, slot, sizeof(slot));
    GetDlgItemText(hDlg, IDC_L_IMAGE, img, sizeof(img));
    GetDlgItemText(hDlg, IDC_L_EXE, exe, sizeof(exe));
    _snprintf(cmd, sizeof(cmd), "LANDISC16.EXE /LOAD %s %s /RUN %s",
              slot[0] ? slot : "disc1",
              img[0] ? img : "MYST.ISO",
              exe[0] ? exe : "C:\\MYST\\MYST.EXE");
    SetDlgItemText(hDlg, IDC_L_CMDLINE, cmd);
}

BOOL CALLBACK _export LauncherDlgProc(HWND hDlg, UINT msg, WPARAM wParam, LPARAM lParam) {
    (void)lParam;
    switch (msg) {
    case WM_INITDIALOG:
        SetDlgItemText(hDlg, IDC_L_SLOT, g_launch_slot);
        SetDlgItemText(hDlg, IDC_L_IMAGE, g_launch_img);
        SetDlgItemText(hDlg, IDC_L_EXE, g_launch_exe[0] ? g_launch_exe : "C:\\MYST\\MYST.EXE");
        update_launcher_cmdline(hDlg);
        return TRUE;
    case WM_COMMAND:
        if (HIWORD(lParam) == EN_CHANGE &&
            (wParam == IDC_L_SLOT || wParam == IDC_L_IMAGE || wParam == IDC_L_EXE)) {
            update_launcher_cmdline(hDlg);
            return TRUE;
        }
        if (wParam == IDC_L_RUN) {
            char slot[24], img[64], exe[128], cmd[128], res[120];
            GetDlgItemText(hDlg, IDC_L_SLOT, slot, sizeof(slot));
            GetDlgItemText(hDlg, IDC_L_IMAGE, img, sizeof(img));
            GetDlgItemText(hDlg, IDC_L_EXE, exe, sizeof(exe));
            if (!slot[0] || !img[0]) {
                MessageBox(hDlg, "Please specify both a slot and disc image.", "LanDisc", MB_OK | MB_ICONEXCLAMATION);
                return TRUE;
            }
            _snprintf(cmd, sizeof(cmd), "LOAD %s %s", slot, img);
            if (!send_command(cmd, res, sizeof(res))) {
                MessageBox(hDlg, res, "LanDisc Load Error", MB_OK | MB_ICONSTOP);
                return TRUE;
            }
            if (exe[0]) {
                UINT rc = WinExec(exe, SW_SHOWNORMAL);
                if (rc < 32) {
                    MessageBox(hDlg, "Disc mounted, but failed to start program.", "LanDisc", MB_OK | MB_ICONEXCLAMATION);
                }
            }
            EndDialog(hDlg, IDOK);
            return TRUE;
        }
        if (wParam == IDCANCEL) {
            EndDialog(hDlg, IDCANCEL);
            return TRUE;
        }
        break;
    }
    return FALSE;
}

BOOL CALLBACK _export FolderDlgProc(HWND hDlg, UINT msg, WPARAM wParam, LPARAM lParam) {
    (void)lParam;
    switch (msg) {
    case WM_INITDIALOG:
        SetDlgItemText(hDlg, IDC_F_PATH, g_dir);
        return TRUE;
    case WM_COMMAND:
        if (wParam == IDOK) {
            GetDlgItemText(hDlg, IDC_F_PATH, g_dir, sizeof(g_dir));
            WritePrivateProfileString("LanDisc", "ControlDir", g_dir, "LANDISC.INI");
            EndDialog(hDlg, IDOK);
            return TRUE;
        }
        if (wParam == IDCANCEL) {
            EndDialog(hDlg, IDCANCEL);
            return TRUE;
        }
        break;
    }
    return FALSE;
}

/* ---- Main Window ---- */

LRESULT CALLBACK _export MainWndProc(HWND hWnd, UINT msg, WPARAM wParam, LPARAM lParam) {
    switch (msg) {
    case WM_CREATE: {
        HFONT hFont = (HFONT)GetStockObject(SYSTEM_FIXED_FONT);
        CreateWindow("STATIC", "Slots:", WS_CHILD | WS_VISIBLE, 10, 8, 200, 16, hWnd, NULL, g_hInst, NULL);
        g_hSlots = CreateWindow("LISTBOX", "", WS_CHILD | WS_VISIBLE | WS_BORDER | WS_VSCROLL | LBS_NOTIFY,
                                10, 26, 460, 72, hWnd, (HMENU)IDC_SLOT_LIST, g_hInst, NULL);

        CreateWindow("STATIC", "Disc Library:", WS_CHILD | WS_VISIBLE, 10, 104, 200, 16, hWnd, NULL, g_hInst, NULL);
        g_hLib = CreateWindow("LISTBOX", "", WS_CHILD | WS_VISIBLE | WS_BORDER | WS_VSCROLL | LBS_NOTIFY,
                              10, 122, 460, 148, hWnd, (HMENU)IDC_LIB_LIST, g_hInst, NULL);

        SendMessage(g_hSlots, WM_SETFONT, (WPARAM)hFont, 0L);
        SendMessage(g_hLib, WM_SETFONT, (WPARAM)hFont, 0L);

        CreateWindow("BUTTON", "Load", WS_CHILD | WS_VISIBLE | BS_DEFPUSHBUTTON,
                     10, 278, 66, 24, hWnd, (HMENU)IDC_BTN_LOAD, g_hInst, NULL);
        CreateWindow("BUTTON", "Eject", WS_CHILD | WS_VISIBLE | BS_PUSHBUTTON,
                     82, 278, 66, 24, hWnd, (HMENU)IDC_BTN_EJECT, g_hInst, NULL);
        CreateWindow("BUTTON", "Refresh", WS_CHILD | WS_VISIBLE | BS_PUSHBUTTON,
                     154, 278, 66, 24, hWnd, (HMENU)IDC_BTN_REFRESH, g_hInst, NULL);
        CreateWindow("BUTTON", "App Launcher...", WS_CHILD | WS_VISIBLE | BS_PUSHBUTTON,
                     226, 278, 92, 24, hWnd, (HMENU)IDC_BTN_LAUNCHER, g_hInst, NULL);
        CreateWindow("BUTTON", "Drivers", WS_CHILD | WS_VISIBLE | BS_PUSHBUTTON,
                     324, 278, 68, 24, hWnd, (HMENU)IDC_BTN_DRIVERS, g_hInst, NULL);
        CreateWindow("BUTTON", "Folder...", WS_CHILD | WS_VISIBLE | BS_PUSHBUTTON,
                     398, 278, 72, 24, hWnd, (HMENU)IDC_BTN_FOLDER, g_hInst, NULL);

        g_hStatus = CreateWindow("STATIC", "Ready.", WS_CHILD | WS_VISIBLE | SS_LEFT,
                                 10, 310, 460, 18, hWnd, (HMENU)IDC_STATUS_TEXT, g_hInst, NULL);
        refresh_lists();
        return 0;
    }
    case WM_COMMAND: {
        int id = (int)wParam;
        if (id == IDC_BTN_REFRESH) {
            refresh_lists();
            return 0;
        }
        if (id == IDC_BTN_LOAD || (id == IDC_LIB_LIST && HIWORD(lParam) == LBN_DBLCLK)) {
            int si = (int)SendMessage(g_hSlots, LB_GETCURSEL, 0, 0L);
            int li = (int)SendMessage(g_hLib, LB_GETCURSEL, 0, 0L);
            char cmd[128], res[120];
            if (si < 0 || si >= g_slot_count || li < 0 || li >= g_lib_count) {
                set_status("Select both a slot and a library image.");
                return 0;
            }
            set_status("Loading disc...");
            _snprintf(cmd, sizeof(cmd), "LOAD %s %s", g_slots[si].name, g_lib[li].path);
            send_command(cmd, res, sizeof(res));
            refresh_lists();
            set_status(res);
            return 0;
        }
        if (id == IDC_BTN_EJECT) {
            int si = (int)SendMessage(g_hSlots, LB_GETCURSEL, 0, 0L);
            char cmd[64], res[120];
            if (si < 0 || si >= g_slot_count) return 0;
            set_status("Ejecting...");
            _snprintf(cmd, sizeof(cmd), "EJECT %s", g_slots[si].name);
            send_command(cmd, res, sizeof(res));
            refresh_lists();
            set_status(res);
            return 0;
        }
        if (id == IDC_BTN_LAUNCHER) {
            int si = (int)SendMessage(g_hSlots, LB_GETCURSEL, 0, 0L);
            int li = (int)SendMessage(g_hLib, LB_GETCURSEL, 0, 0L);
            FARPROC lpfn;
            if (si >= 0 && si < g_slot_count) strcpy(g_launch_slot, g_slots[si].name);
            if (li >= 0 && li < g_lib_count) strcpy(g_launch_img, g_lib[li].path);
            lpfn = MakeProcInstance((FARPROC)LauncherDlgProc, g_hInst);
            DialogBox(g_hInst, MAKEINTRESOURCE(IDD_LAUNCHER), hWnd, (DLGPROC)lpfn);
            FreeProcInstance(lpfn);
            refresh_lists();
            return 0;
        }
        if (id == IDC_BTN_DRIVERS) {
            show_driver_check_dialog(hWnd, 0);
            return 0;
        }
        if (id == IDC_BTN_FOLDER) {
            FARPROC lpfn = MakeProcInstance((FARPROC)FolderDlgProc, g_hInst);
            if (DialogBox(g_hInst, MAKEINTRESOURCE(IDD_FOLDER), hWnd, (DLGPROC)lpfn) == IDOK) {
                refresh_lists();
            }
            FreeProcInstance(lpfn);
            return 0;
        }
        break;
    }
    case WM_DESTROY:
        PostQuitMessage(0);
        return 0;
    }
    return DefWindowProc(hWnd, msg, wParam, lParam);
}

/* ---- CLI Launcher Mode: /LOAD <slot> <image> /RUN <exe> ---- */

static int try_cli_launcher(LPSTR cmdline) {
    char buf[256];
    char *p, *tok;
    char slot[24], img[64], runcmd[160];
    int have_load = 0;

    if (!cmdline || !cmdline[0]) return 0;
    _fstrncpy(buf, cmdline, sizeof(buf) - 1);
    buf[sizeof(buf) - 1] = '\0';

    slot[0] = img[0] = runcmd[0] = '\0';
    p = buf;
    while (*p == ' ' || *p == '\t') p++;
    if (strnicmp(p, "/LOAD", 5) != 0 && strnicmp(p, "-LOAD", 5) != 0) {
        return 0;
    }
    p += 5;
    while (*p == ' ' || *p == '\t') p++;
    tok = p;
    while (*p && *p != ' ' && *p != '\t') p++;
    if (*p) *p++ = '\0';
    strncpy(slot, tok, sizeof(slot) - 1);

    while (*p == ' ' || *p == '\t') p++;
    tok = p;
    while (*p && *p != ' ' && *p != '\t') p++;
    if (*p) *p++ = '\0';
    strncpy(img, tok, sizeof(img) - 1);

    while (*p == ' ' || *p == '\t') p++;
    if (strnicmp(p, "/RUN", 4) == 0 || strnicmp(p, "-RUN", 4) == 0) {
        p += 4;
        while (*p == ' ' || *p == '\t') p++;
        strncpy(runcmd, p, sizeof(runcmd) - 1);
    }

    if (slot[0] && img[0]) {
        char cmd[128], res[120];
        have_load = 1;
        _snprintf(cmd, sizeof(cmd), "LOAD %s %s", slot, img);
        if (!send_command(cmd, res, sizeof(res))) {
            MessageBox(NULL, res, "LanDisc Launcher", MB_OK | MB_ICONSTOP);
            return 1;
        }
        if (runcmd[0]) {
            UINT rc = WinExec(runcmd, SW_SHOWNORMAL);
            if (rc < 32) {
                MessageBox(NULL, "Disc mounted, but failed to launch program.", "LanDisc Launcher", MB_OK | MB_ICONEXCLAMATION);
            }
        }
    }
    return have_load;
}

int PASCAL WinMain(HINSTANCE hInst, HINSTANCE hPrev, LPSTR lpszCmdLine, int nCmdShow) {
    WNDCLASS wc;
    MSG msg;

    g_hInst = hInst;
    find_control_dir();

    /* Program Manager / CLI launcher mode */
    if (try_cli_launcher(lpszCmdLine)) {
        return 0;
    }

    if (!hPrev) {
        wc.style         = CS_HREDRAW | CS_VREDRAW;
        wc.lpfnWndProc   = MainWndProc;
        wc.cbClsExtra    = 0;
        wc.cbWndExtra    = 0;
        wc.hInstance     = hInst;
        wc.hIcon         = LoadIcon(NULL, IDI_APPLICATION);
        wc.hCursor       = LoadCursor(NULL, IDC_ARROW);
        wc.hbrBackground = (HBRUSH)(COLOR_WINDOW + 1);
        wc.lpszMenuName  = NULL;
        wc.lpszClassName = "LanDiscWin16";
        if (!RegisterClass(&wc)) return 1;
    }

    g_hMain = CreateWindow("LanDiscWin16", "LanDisc Controller (Windows 3.1)",
                           WS_OVERLAPPED | WS_CAPTION | WS_SYSMENU | WS_MINIMIZEBOX,
                           CW_USEDEFAULT, CW_USEDEFAULT, 492, 362,
                           NULL, NULL, hInst, NULL);
    if (!g_hMain) return 1;

    ShowWindow(g_hMain, nCmdShow);
    UpdateWindow(g_hMain);

    /* Startup CD-ROM driver check (only prompts if missing) */
    show_driver_check_dialog(g_hMain, 1);

    while (GetMessage(&msg, NULL, 0, 0)) {
        TranslateMessage(&msg);
        DispatchMessage(&msg);
    }
    return (int)msg.wParam;
}
