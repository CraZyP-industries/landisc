/*
 * LANDISC.EXE - LanDisc MS-DOS TUI Controller & CLI App Launcher
 *
 * Talks to LanDisc via the _LANDISC control share (STATUS.TXT, LIBRARY.TXT,
 * COMMAND.TXT, RESULT.TXT, SLOTS\<SLOT>\EJECT.TXT) - zero TCP/IP stack needed.
 *
 * Build with Open Watcom:
 *   wcl -ms -os -0 -bt=dos -zq -fe=LANDISC.EXE landisc.c
 *
 * Usage:
 *   LANDISC [/D:Z:\]
 *   LANDISC LOAD <slot> <image> [/RUN <program> [args...]]
 *   LANDISC EJECT <slot>
 *   LANDISC STATUS
 *   LANDISC LIST
 *   LANDISC CHECK
 */

#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <ctype.h>
#include <conio.h>
#include <dos.h>
#include <direct.h>
#include <process.h>
#include <time.h>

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

static char     g_dir[MAX_PATHLEN];
static SlotInfo g_slots[MAX_SLOTS];
static int      g_slot_count = 0;
static LibItem  g_lib[MAX_IMAGES];
static int      g_lib_count = 0;
static char     g_status_msg[80] = "Ready.";

/* ---- BIOS screen helpers (no ANSI.SYS needed) ---- */

static void bios_cls(unsigned char attr) {
    union REGS r;
    r.h.ah = 0x06;
    r.h.al = 0x00;
    r.h.bh = attr;
    r.h.ch = 0;
    r.h.cl = 0;
    r.h.dh = 24;
    r.h.dl = 79;
    int86(0x10, &r, &r);
    r.h.ah = 0x02;
    r.h.bh = 0;
    r.h.dh = 0;
    r.h.dl = 0;
    int86(0x10, &r, &r);
}

static void bios_goto(int row, int col) {
    union REGS r;
    r.h.ah = 0x02;
    r.h.bh = 0;
    r.h.dh = (unsigned char)row;
    r.h.dl = (unsigned char)col;
    int86(0x10, &r, &r);
}

static void bios_puts_attr(int row, int col, const char *s, unsigned char attr, int width) {
    union REGS r;
    int i;
    int len = (int)strlen(s);
    for (i = 0; i < width && (col + i) < 80; i++) {
        char ch = (i < len) ? s[i] : ' ';
        bios_goto(row, col + i);
        r.h.ah = 0x09;
        r.h.al = (unsigned char)ch;
        r.h.bh = 0;
        r.h.bl = attr;
        r.x.cx = 1;
        int86(0x10, &r, &r);
    }
}

/* ---- DOS driver & 640 KB conventional memory checks ---- */

static unsigned int get_free_conv_kb(void) {
    unsigned int max_para = 0;
    _dos_allocmem(0xFFFF, &max_para);
    /* Each paragraph is 16 bytes -> 64 paragraphs = 1 KB */
    return max_para / 64U;
}

static int check_mscdex(int *first_drive, int *ver_major, int *ver_minor) {
    union REGS r;
    r.x.ax = 0x1500;
    r.x.bx = 0x0000;
    int86(0x2F, &r, &r);
    if (r.x.bx == 0) {
        if (first_drive) *first_drive = -1;
        if (ver_major)   *ver_major = 0;
        if (ver_minor)   *ver_minor = 0;
        return 0;
    }
    if (first_drive) *first_drive = (int)r.x.cx;
    if (ver_major || ver_minor) {
        union REGS rv;
        rv.x.ax = 0x150C;
        rv.x.bx = 0x0000;
        int86(0x2F, &rv, &rv);
        if (ver_major) *ver_major = (int)rv.h.bh;
        if (ver_minor) *ver_minor = (int)rv.h.bl;
    }
    return (int)r.x.bx;
}

static void print_driver_report_stdout(void) {
    int first_drv = -1, vmaj = 0, vmin = 0;
    int cd_count = check_mscdex(&first_drv, &vmaj, &vmin);
    unsigned int free_kb = get_free_conv_kb();

    printf("LanDisc MS-DOS Driver & Memory Check\n");
    printf("====================================\n");
    printf("Free conventional RAM : %u KB (of 640 KB)%s\n",
           free_kb, (free_kb < 560) ? "  [TIGHT - load drivers high!]" : "  [OK]");
    if (cd_count > 0) {
        printf("MSCDEX / SHSUCDX      : PRESENT (%d drive(s), starting at %c:)\n",
               cd_count, 'A' + first_drv);
        if (vmaj > 0) {
            printf("CD-ROM Redirector Ver : %d.%02d\n", vmaj, vmin);
        }
        printf("Status                : Ready for real DRIVE_CDROM access.\n");
    } else {
        printf("MSCDEX / SHSUCDX      : NOT DETECTED (INT 2Fh AX=1500h returned 0)\n");
        printf("\nGuided Setup (Lean LanDisc DOS Stack - ~19.8 KB low, ~0 KB in UMB):\n");
        printf("  1. Add to CONFIG.SYS:\n");
        printf("       DOS=HIGH,UMB\n");
        printf("       DEVICE=C:\\DOS\\HIMEM.SYS\n");
        printf("       DEVICE=C:\\DOS\\EMM386.EXE NOEMS\n");
        printf("       DEVICEHIGH=C:\\LANDISC\\NETDRIVE.SYS\n");
        printf("  2. Add to AUTOEXEC.BAT:\n");
        printf("       LH C:\\LANDISC\\PKTDRV.COM 0x60\n");
        printf("       LH C:\\LANDISC\\SHSUCDX.COM /D:NETCD001\n");
        printf("  Tip: Prefer SHSUCDX (6.1 KB) over MSCDEX (27 KB) and avoid\n");
        printf("       Microsoft SMB client (88+ KB) / WINUDF (~70 KB) under 640 KB.\n");
    }
}

/* ---- Control share file helpers ---- */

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

static int find_control_dir(const char *explicit_dir) {
    const char *env;
    char probe[8];
    int d;

    if (explicit_dir && explicit_dir[0]) {
        strncpy(g_dir, explicit_dir, sizeof(g_dir) - 1);
        g_dir[sizeof(g_dir) - 1] = '\0';
        return 1;
    }
    env = getenv("LANDISC_DIR");
    if (env && env[0] && is_control_dir(env)) {
        strncpy(g_dir, env, sizeof(g_dir) - 1);
        g_dir[sizeof(g_dir) - 1] = '\0';
        return 1;
    }
    if (is_control_dir(".")) {
        strcpy(g_dir, ".");
        return 1;
    }
    for (d = 'Z'; d >= 'D'; d--) {
        probe[0] = (char)d;
        probe[1] = ':';
        probe[2] = '\\';
        probe[3] = '\0';
        if (is_control_dir(probe)) {
            strcpy(g_dir, probe);
            return 1;
        }
    }
    strcpy(g_dir, "Z:\\");
    return 0;
}

static int load_slots(void) {
    char path[MAX_PATHLEN];
    char line[MAX_LINE];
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
    char path[MAX_PATHLEN];
    char line[MAX_LINE];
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
    char path[MAX_PATHLEN];
    char line[MAX_LINE];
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

static int send_command(const char *cmdline, char *result_out, int result_sz) {
    char path[MAX_PATHLEN];
    FILE *f;
    time_t start;

    join_path(path, sizeof(path), g_dir, "COMMAND.TXT");
    f = fopen(path, "wb");
    if (!f) {
        _snprintf(result_out, result_sz, "ERR cannot open %s", path);
        return 0;
    }
    fprintf(f, "%s\r\n", cmdline);
    fclose(f);

    /* Wait up to 10 seconds for landiscd to process and clear COMMAND.TXT */
    start = time(NULL);
    while ((time(NULL) - start) < 10) {
        delay(250);
        if (command_is_cleared(path)) {
            read_last_result(result_out, result_sz);
            if (!result_out[0]) {
                strncpy(result_out, "OK command sent.", result_sz - 1);
            }
            return (strncmp(result_out, "ERR ", 4) != 0);
        }
    }
    strncpy(result_out, "WARN sent; timed out waiting for server", result_sz - 1);
    return 1;
}

/* ---- Interactive TUI ---- */

static void show_driver_screen(void) {
    int first_drv = -1, vmaj = 0, vmin = 0;
    int cd_count = check_mscdex(&first_drv, &vmaj, &vmin);
    unsigned int free_kb = get_free_conv_kb();
    char buf[80];

    bios_cls(0x17);
    bios_puts_attr(0, 0, " LanDisc MS-DOS - Driver & 640 KB Memory Check", 0x70, 80);

    _snprintf(buf, sizeof(buf), " Free Conventional RAM : %u KB / 640 KB %s",
              free_kb, (free_kb < 560) ? "[TIGHT]" : "[OK]");
    bios_puts_attr(2, 1, buf, 0x1F, 78);

    if (cd_count > 0) {
        _snprintf(buf, sizeof(buf), " MSCDEX / SHSUCDX      : PRESENT (%d drive(s), %c:, v%d.%02d)",
                  cd_count, 'A' + first_drv, vmaj, vmin);
        bios_puts_attr(3, 1, buf, 0x1A, 78);
    } else {
        bios_puts_attr(3, 1, " MSCDEX / SHSUCDX      : NOT DETECTED (no DOS CD-ROM drive)", 0x1E, 78);
    }

    bios_puts_attr(5, 1, " Recommended Lean LanDisc DOS Stack (~19.8 KB low / ~0 KB in UMB):", 0x1F, 78);
    bios_puts_attr(7, 3, "CONFIG.SYS:", 0x1E, 74);
    bios_puts_attr(8, 5, "DOS=HIGH,UMB", 0x17, 72);
    bios_puts_attr(9, 5, "DEVICE=C:\\DOS\\HIMEM.SYS", 0x17, 72);
    bios_puts_attr(10, 5, "DEVICE=C:\\DOS\\EMM386.EXE NOEMS", 0x17, 72);
    bios_puts_attr(11, 5, "DEVICEHIGH=C:\\LANDISC\\NETDRIVE.SYS", 0x17, 72);

    bios_puts_attr(13, 3, "AUTOEXEC.BAT:", 0x1E, 74);
    bios_puts_attr(14, 5, "LH C:\\LANDISC\\PKTDRV.COM 0x60", 0x17, 72);
    bios_puts_attr(15, 5, "LH C:\\LANDISC\\SHSUCDX.COM /D:NETCD001", 0x17, 72);

    bios_puts_attr(17, 1, " Tips: SHSUCDX uses 6.1 KB vs MSCDEX 27 KB. Avoid MS SMB (88+ KB)", 0x17, 78);
    bios_puts_attr(18, 1, "       and WINUDF (~70 KB) when running games under 640 KB.", 0x17, 78);

    bios_puts_attr(24, 0, " Press any key to return to LanDisc...", 0x70, 80);
    getch();
}

static void draw_tui(int sel_slot, int sel_lib, int lib_top) {
    char buf[84];
    int first_drv = -1;
    int cd_count = check_mscdex(&first_drv, NULL, NULL);
    unsigned int free_kb = get_free_conv_kb();
    int i, row;

    bios_cls(0x17);

    /* Title bar */
    _snprintf(buf, sizeof(buf), " LanDisc DOS  [%s]   RAM:%uKB   CD:%s",
              g_dir, free_kb, cd_count > 0 ? "OK" : "NONE (press D)");
    bios_puts_attr(0, 0, buf, 0x70, 80);

    /* Slots header */
    bios_puts_attr(1, 0, " SLOTS (Tab to switch active slot):", 0x1E, 80);
    for (i = 0; i < 4; i++) {
        row = 2 + i;
        if (i < g_slot_count) {
            _snprintf(buf, sizeof(buf), " %c %-7s  %-16s  %s",
                      (i == sel_slot) ? '>' : ' ',
                      g_slots[i].name, g_slots[i].label, g_slots[i].image);
            bios_puts_attr(row, 0, buf, (i == sel_slot) ? 0x30 : 0x17, 80);
        } else if (i == 0 && g_slot_count == 0) {
            bios_puts_attr(row, 0, "   (No STATUS.TXT found - map _LANDISC share or pass /D:path)", 0x1C, 80);
        }
    }

    /* Library header */
    _snprintf(buf, sizeof(buf), " LIBRARY (%d images) - Up/Down to select, Enter to load into %s:",
              g_lib_count, (g_slot_count > 0) ? g_slots[sel_slot].name : "disc1");
    bios_puts_attr(7, 0, buf, 0x1E, 80);

    /* Library list: rows 8..21 (14 visible rows) */
    for (i = 0; i < 14; i++) {
        int idx = lib_top + i;
        row = 8 + i;
        if (idx < g_lib_count) {
            _snprintf(buf, sizeof(buf), " %3d  %-44s  %s",
                      g_lib[idx].index, g_lib[idx].path, g_lib[idx].label);
            bios_puts_attr(row, 0, buf, (idx == sel_lib) ? 0x70 : 0x17, 80);
        }
    }

    /* Status & keybar */
    _snprintf(buf, sizeof(buf), " %s", g_status_msg);
    bios_puts_attr(23, 0, buf, 0x1F, 80);
    bios_puts_attr(24, 0, " Up/Dn:Pick  Tab:Slot  Enter:Load  E:Eject  R:Refresh  D:Drivers  Q:Quit", 0x70, 80);
}

static int run_tui(void) {
    int sel_slot = 0, sel_lib = 0, lib_top = 0;
    int cd_count = check_mscdex(NULL, NULL, NULL);

    load_slots();
    load_library();
    if (cd_count == 0) {
        strcpy(g_status_msg, "Note: No MSCDEX/SHSUCDX CD-ROM driver detected. Press D for setup guide.");
    }

    for (;;) {
        int ch;
        if (sel_slot >= g_slot_count && g_slot_count > 0) sel_slot = 0;
        if (sel_lib >= g_lib_count && g_lib_count > 0) sel_lib = g_lib_count - 1;
        if (sel_lib < 0) sel_lib = 0;
        if (sel_lib < lib_top) lib_top = sel_lib;
        if (sel_lib >= lib_top + 14) lib_top = sel_lib - 13;

        draw_tui(sel_slot, sel_lib, lib_top);
        ch = getch();
        if (ch == 0 || ch == 0xE0) {
            int ext = getch();
            if (ext == 72 && sel_lib > 0) sel_lib--;           /* Up */
            else if (ext == 80 && sel_lib + 1 < g_lib_count) sel_lib++; /* Down */
            else if (ext == 73) { sel_lib -= 10; if (sel_lib < 0) sel_lib = 0; } /* PgUp */
            else if (ext == 81) { sel_lib += 10; if (sel_lib >= g_lib_count) sel_lib = g_lib_count - 1; } /* PgDn */
        } else if (ch == 'q' || ch == 'Q' || ch == 27) {
            break;
        } else if (ch == 9 && g_slot_count > 0) { /* Tab */
            sel_slot = (sel_slot + 1) % g_slot_count;
        } else if (ch == 'r' || ch == 'R') {
            load_slots();
            load_library();
            strcpy(g_status_msg, "Refreshed STATUS.TXT and LIBRARY.TXT.");
        } else if (ch == 'd' || ch == 'D') {
            show_driver_screen();
        } else if ((ch == 'e' || ch == 'E') && g_slot_count > 0) {
            char cmd[64];
            _snprintf(cmd, sizeof(cmd), "EJECT %s", g_slots[sel_slot].name);
            strcpy(g_status_msg, "Ejecting...");
            draw_tui(sel_slot, sel_lib, lib_top);
            send_command(cmd, g_status_msg, sizeof(g_status_msg));
            load_slots();
        } else if (ch == 13 && g_slot_count > 0 && g_lib_count > 0) { /* Enter */
            char cmd[112];
            _snprintf(cmd, sizeof(cmd), "LOAD %s %s", g_slots[sel_slot].name, g_lib[sel_lib].path);
            strcpy(g_status_msg, "Loading disc...");
            draw_tui(sel_slot, sel_lib, lib_top);
            send_command(cmd, g_status_msg, sizeof(g_status_msg));
            load_slots();
        }
    }
    bios_cls(0x07);
    return 0;
}


/* ---- LANDRV.SYS private IOCTL control via INT 2Fh AX=1510h ---- */

#pragma pack(1)
typedef struct {
    unsigned char  len;
    unsigned char  unit;
    unsigned char  cmd;
    unsigned short status;
    unsigned char  reserved[8];
    unsigned char  media;
    unsigned short buf_off;
    unsigned short buf_seg;
    unsigned short count;
    unsigned short start;
    unsigned long  vol_ptr;
} CdIoctlReq;

typedef struct {
    unsigned char  subcmd;
    unsigned char  sig[2];      /* 'L', 'D' */
    unsigned char  ver_major;
    unsigned char  ver_minor;
    unsigned char  server_ip[4];
    unsigned short session;
    unsigned long  generation;
    unsigned char  media_state; /* 0=NONE, 1=LOADED, 2=EMPTY */
    unsigned char  flags;       /* bit0=bound, bit1=op9, bit2=ejected, bit3=valid */
    unsigned char  pkt_int;
    char           slot_name[14];
} LanDrvStatus;
#pragma pack()

static int cd_send_ioctl(int drive_num, unsigned char cmd, void *buf, unsigned short len) {
    CdIoctlReq req;
    union REGS r;
    struct SREGS sr;
    void far *fp_buf = (void far *)buf;
    void far *fp_req = (void far *)&req;

    memset(&req, 0, sizeof(req));
    req.len     = sizeof(req);
    req.unit    = 0;
    req.cmd     = cmd;
    req.buf_off = FP_OFF(fp_buf);
    req.buf_seg = FP_SEG(fp_buf);
    req.count   = len;

    segread(&sr);
    sr.es   = FP_SEG(fp_req);
    r.x.bx  = FP_OFF(fp_req);
    r.x.ax  = 0x1510;
    r.x.cx  = (unsigned short)drive_num;
    int86x(0x2F, &r, &r, &sr);

    return (req.status & 0x8000) ? 0 : 1;
}

static int find_landrv_drive(int *out_drive, LanDrvStatus *out_st) {
    int first_drive = 0;
    int count = check_mscdex(&first_drive, NULL, NULL);
    int i;

    if (count <= 0) {
        return -1; /* No MSCDEX/SHSUCDX */
    }
    for (i = 0; i < count; i++) {
        LanDrvStatus st;
        memset(&st, 0, sizeof(st));
        st.subcmd = 0xE0;
        if (cd_send_ioctl(first_drive + i, 3, &st, sizeof(st)) &&
            st.sig[0] == 'L' && st.sig[1] == 'D') {
            if (out_drive) *out_drive = first_drive + i;
            if (out_st) *out_st = st;
            return 1;
        }
    }
    return 0; /* Redirector loaded, but no LANDRV.SYS drive */
}

static void cd_notify_media_changed(int drive_num) {
    unsigned char mc[2];
    mc[0] = 9; /* IOCTL Input 9: Media Changed */
    mc[1] = 0;
    cd_send_ioctl(drive_num, 3, mc, sizeof(mc));
}

static const char *media_state_name(unsigned char st, unsigned char flags) {
    if (flags & 0x04) return "DETACHED";
    if (st == 1) return "LOADED";
    if (st == 2) return "EMPTY";
    return "NONE";
}

static void print_landrv_status(int drive_num, const LanDrvStatus *st) {
    char slot[15];
    memcpy(slot, st->slot_name, 14);
    slot[14] = '\0';

    printf("Drive:         %c:\n", 'A' + drive_num);
    printf("Driver:        LANDRV.SYS v%u.%u\n", st->ver_major, st->ver_minor);
    printf("Server:        %u.%u.%u.%u\n",
           st->server_ip[0], st->server_ip[1], st->server_ip[2], st->server_ip[3]);
    printf("Slot:          %s\n", slot[0] ? slot : "(none)");
    if (st->session) {
        printf("Session:       %u\n", st->session);
    } else {
        printf("Session:       none\n");
    }
    printf("Generation:    %lu\n", st->generation);
    printf("Media state:   %s\n", media_state_name(st->media_state, st->flags));
    if (st->flags & 0x01) {
        printf("Packet driver: INT 0x%02X (bound)\n", st->pkt_int);
    } else if (st->pkt_int) {
        printf("Packet driver: INT 0x%02X (not yet bound)\n", st->pkt_int);
    } else {
        printf("Packet driver: auto-scan (not yet bound)\n");
    }
    printf("Media status:  %s\n", (st->flags & 0x02) ? "op 9 (v0.4.0)" : "fallback probe (v0.3.0)");
}

static int cmd_landrv_drive(void) {
    int drv = 0;
    LanDrvStatus st;
    int rc = find_landrv_drive(&drv, &st);
    if (rc < 0) {
        printf("No MSCDEX/SHSUCDX CD-ROM redirector detected.\n");
        return 1;
    }
    if (rc == 0) {
        printf("No LANDRV.SYS drive found.\n");
        return 1;
    }
    print_landrv_status(drv, &st);
    return 0;
}

static int cmd_landrv_attach(const char *slot_name) {
    int drv = 0;
    LanDrvStatus st;
    unsigned char buf[17];
    int rc = find_landrv_drive(&drv, &st);
    if (rc < 0) {
        printf("No MSCDEX/SHSUCDX CD-ROM redirector detected.\n");
        return 1;
    }
    if (rc == 0) {
        printf("No LANDRV.SYS drive found.\n");
        return 1;
    }
    memset(buf, 0, sizeof(buf));
    buf[0] = 0xE1;
    strncpy((char *)(buf + 1), slot_name, 15);
    if (!cd_send_ioctl(drv, 12, buf, sizeof(buf))) {
        printf("LANDRV.SYS attach failed on %c:.\n", 'A' + drv);
        return 1;
    }
    cd_notify_media_changed(drv);
    memset(&st, 0, sizeof(st));
    st.subcmd = 0xE0;
    cd_send_ioctl(drv, 3, &st, sizeof(st));
    printf("Attached %c: to slot '%s' (%s, session %u, gen %lu).\n",
           'A' + drv, st.slot_name, media_state_name(st.media_state, st.flags),
           st.session, st.generation);
    return 0;
}

static int cmd_landrv_detach(void) {
    int drv = 0;
    LanDrvStatus st;
    unsigned char cmd = 0xE2;
    int rc = find_landrv_drive(&drv, &st);
    if (rc < 0) {
        printf("No MSCDEX/SHSUCDX CD-ROM redirector detected.\n");
        return 1;
    }
    if (rc == 0) {
        printf("No LANDRV.SYS drive found.\n");
        return 1;
    }
    if (!cd_send_ioctl(drv, 12, &cmd, 1)) {
        printf("LANDRV.SYS detach failed on %c:.\n", 'A' + drv);
        return 1;
    }
    cd_notify_media_changed(drv);
    printf("Detached LANDRV.SYS drive %c:.\n", 'A' + drv);
    return 0;
}

static int cmd_landrv_refresh(void) {
    int drv = 0;
    LanDrvStatus st;
    unsigned char cmd = 0xE3;
    int rc = find_landrv_drive(&drv, &st);
    if (rc < 0) {
        printf("No MSCDEX/SHSUCDX CD-ROM redirector detected.\n");
        return 1;
    }
    if (rc == 0) {
        printf("No LANDRV.SYS drive found.\n");
        return 1;
    }
    if (!cd_send_ioctl(drv, 12, &cmd, 1)) {
        printf("LANDRV.SYS refresh failed on %c:.\n", 'A' + drv);
        return 1;
    }
    cd_notify_media_changed(drv);
    memset(&st, 0, sizeof(st));
    st.subcmd = 0xE0;
    cd_send_ioctl(drv, 3, &st, sizeof(st));
    printf("Refreshed %c: slot '%s' (%s, session %u, gen %lu).\n",
           'A' + drv, st.slot_name, media_state_name(st.media_state, st.flags),
           st.session, st.generation);
    return 0;
}

/* ---- CLI entry point ---- */

static void usage(void) {
    printf("LanDisc MS-DOS Controller\n");
    printf("Usage:\n");
    printf("  LANDISC [/D:<dir>]                                 Interactive TUI\n");
    printf("  LANDISC LOAD <slot> <image> [/RUN <exe> [args...]] Mount & optional launch\n");
    printf("  LANDISC EJECT <slot>                               Eject a slot\n");
    printf("  LANDISC STATUS                                     Show slot status\n");
    printf("  LANDISC LIST                                       Show library\n");
    printf("  LANDISC CHECK                                      Driver & RAM check\n");
    printf("  LANDISC DRIVE                                      Show LANDRV.SYS status\n");
    printf("  LANDISC ATTACH <slot>                              Switch LANDRV.SYS slot\n");
    printf("  LANDISC DETACH                                     Disconnect LANDRV.SYS\n");
    printf("  LANDISC REFRESH                                    Force media check\n");
}

int main(int argc, char **argv) {
    const char *explicit_dir = NULL;
    int argi = 1;

    while (argi < argc) {
        if ((strnicmp(argv[argi], "/D:", 3) == 0 || strnicmp(argv[argi], "-D:", 3) == 0)) {
            explicit_dir = argv[argi] + 3;
            argi++;
        } else if ((stricmp(argv[argi], "-d") == 0 || stricmp(argv[argi], "/d") == 0) && argi + 1 < argc) {
            explicit_dir = argv[argi + 1];
            argi += 2;
        } else {
            break;
        }
    }

    if (argi < argc) {
        if (stricmp(argv[argi], "/?") == 0 || stricmp(argv[argi], "-h") == 0 || stricmp(argv[argi], "HELP") == 0) {
            usage();
            return 0;
        }
        if (stricmp(argv[argi], "CHECK") == 0) {
            print_driver_report_stdout();
            return 0;
        }
        if (stricmp(argv[argi], "DRIVE") == 0) {
            return cmd_landrv_drive();
        }
        if (stricmp(argv[argi], "ATTACH") == 0) {
            if (argi + 1 >= argc) { usage(); return 1; }
            return cmd_landrv_attach(argv[argi + 1]);
        }
        if (stricmp(argv[argi], "DETACH") == 0) {
            return cmd_landrv_detach();
        }
        if (stricmp(argv[argi], "REFRESH") == 0) {
            return cmd_landrv_refresh();
        }
    }

    find_control_dir(explicit_dir);

    if (argi >= argc) {
        return run_tui();
    }
    if (stricmp(argv[argi], "STATUS") == 0) {
        int i;
        if (!load_slots()) {
            printf("Cannot read STATUS.TXT from %s\n", g_dir);
            return 1;
        }
        for (i = 0; i < g_slot_count; i++) {
            printf("%-4d %-8s %-16s %s\n",
                   g_slots[i].number, g_slots[i].name, g_slots[i].label, g_slots[i].image);
        }
        return 0;
    }
    if (stricmp(argv[argi], "LIST") == 0) {
        int i;
        if (!load_library()) {
            printf("Cannot read LIBRARY.TXT from %s\n", g_dir);
            return 1;
        }
        for (i = 0; i < g_lib_count; i++) {
            printf("%4d  %-44s %s\n", g_lib[i].index, g_lib[i].path, g_lib[i].label);
        }
        return 0;
    }
    if (stricmp(argv[argi], "EJECT") == 0) {
        char cmd[64], res[80];
        if (argi + 1 >= argc) { usage(); return 1; }
        _snprintf(cmd, sizeof(cmd), "EJECT %s", argv[argi + 1]);
        send_command(cmd, res, sizeof(res));
        printf("%s\n", res);
        return (strncmp(res, "ERR ", 4) == 0) ? 1 : 0;
    }
    if (stricmp(argv[argi], "LOAD") == 0) {
        char cmd[128], res[80];
        int run_idx = -1;
        int i;
        if (argi + 2 >= argc) { usage(); return 1; }
        _snprintf(cmd, sizeof(cmd), "LOAD %s %s", argv[argi + 1], argv[argi + 2]);
        for (i = argi + 3; i < argc; i++) {
            if (stricmp(argv[i], "/RUN") == 0 || stricmp(argv[i], "-RUN") == 0 || stricmp(argv[i], "-r") == 0) {
                run_idx = i + 1;
                break;
            }
        }
        printf("Mounting %s into %s...\n", argv[argi + 2], argv[argi + 1]);
        if (!send_command(cmd, res, sizeof(res))) {
            printf("%s\n", res);
            return 1;
        }
        printf("%s\n", res);
        if (run_idx > 0 && run_idx < argc) {
            char runline[200];
            runline[0] = '\0';
            for (i = run_idx; i < argc; i++) {
                if (i > run_idx) strncat(runline, " ", sizeof(runline) - strlen(runline) - 1);
                strncat(runline, argv[i], sizeof(runline) - strlen(runline) - 1);
            }
            printf("Launching: %s\n", runline);
            return system(runline);
        }
        return 0;
    }

    usage();
    return 1;
}
