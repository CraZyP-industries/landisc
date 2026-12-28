/*
 * LanDisc Classic - Classic Mac OS controller (System 7.5.5 - Mac OS 9.2.2, 68k + PowerPC)
 *
 * Talks to the mounted _LANDISC control share (AFP or SMB) with the standard
 * File Manager (PBHGetVInfo, PBGetCatInfo, FSOpen / FSRead / FSWrite).
 * No Open Transport or MacTCP is needed.
 *
 * Build with Retro68 (see README.md).
 */

#include <MacTypes.h>
#include <Quickdraw.h>
#include <Fonts.h>
#include <Windows.h>
#include <Menus.h>
#include <TextEdit.h>
#include <Dialogs.h>
#include <Controls.h>
#include <Events.h>
#include <Lists.h>
#include <Files.h>
#include <Folders.h>
#include <Memory.h>
#include <Resources.h>
#include <ToolUtils.h>
#include <Processes.h>
#include <StandardFile.h>
#include <Devices.h>
#include <OSUtils.h>
#include <Sound.h>
#include <string.h>
#include <stdio.h>
#include <stdlib.h>

#define MAX_SLOTS    16
#define MAX_IMAGES   512
#define MAX_VOLUMES  32
#define FILE_BUF     32768L
#define CMD_TIMEOUT  (15 * 60)   /* ticks */

enum {
    kMenuApple = 128, kMenuFile, kMenuControl, kMenuApps,
    kWindMain = 128,
    kAlrtAbout = 128, kAlrtMessage,
    kDlogExtensions = 128, kDlogLauncher, kDlogVolumes
};

enum { kAppleAbout = 1 };
enum { kFileChoose = 1, kFileQuit = 3 };
enum { kCtlLoad = 1, kCtlNext, kCtlEject, kCtlRefresh = 5, kCtlExtensions = 6 };
enum { kAppsLauncher = 1 };

enum { kBtnLoad = 0, kBtnNext, kBtnEject, kBtnRefresh, kBtnLauncher, kBtnExtensions, kBtnChoose, kBtnCount };

enum { kExtOK = 1, kExtText = 2 };
enum { kLaunchRun = 1, kLaunchCancel = 2, kLaunchText = 3, kLaunchOnly = 4 };
enum { kVolOK = 1, kVolCancel = 2, kVolList = 3, kVolText = 4, kVolAll = 5 };

typedef struct {
    short number;
    char  name[16];
    char  label[20];
    char  image[128];
} SlotInfo;

typedef struct {
    short index;
    char  path[128];
    char  label[40];
} LibItem;

static WindowPtr     gWin = NULL;
static ListHandle    gSlotList = NULL, gLibList = NULL;
static ControlHandle gButtons[kBtnCount];
static Boolean       gDone = false;
static Boolean       gHasShare = false;
static short         gVRef = 0;
static Str255        gVolName;
static char          gMessage[256] = "Looking for the _LANDISC share...";

static SlotInfo      gSlots[MAX_SLOTS];
static short         gSlotCount = 0;
static LibItem       gLib[MAX_IMAGES];
static short         gLibCount = 0;
static char         *gFileBuf = NULL;

/* ------------------------------------------------------------------ */
/* Small string helpers (C strings; Pascal strings only at the API)    */
/* ------------------------------------------------------------------ */

static void p2c(ConstStr255Param p, char *out, short outsz) {
    short n = p[0];
    if (n > outsz - 1) n = outsz - 1;
    memcpy(out, p + 1, n);
    out[n] = '\0';
}

static void c2p(const char *c, Str255 p) {
    short n = (short)strlen(c);
    if (n > 255) n = 255;
    p[0] = (unsigned char)n;
    memcpy(p + 1, c, n);
}

static char lower(char c) {
    return (c >= 'A' && c <= 'Z') ? (char)(c + 32) : c;
}

static Boolean ci_equal(const char *a, const char *b) {
    while (*a && *b) {
        if (lower(*a) != lower(*b)) return false;
        a++; b++;
    }
    return *a == *b;
}

static Boolean ci_prefix(const char *s, const char *prefix) {
    while (*prefix) {
        if (lower(*s) != lower(*prefix)) return false;
        s++; prefix++;
    }
    return true;
}

static Boolean ci_contains(const char *hay, const char *needle) {
    for (; *hay; hay++) {
        if (ci_prefix(hay, needle)) return true;
    }
    return false;
}

static void copy_str(char *dst, short dstsz, const char *src) {
    strncpy(dst, src, dstsz - 1);
    dst[dstsz - 1] = '\0';
}

static void trim_right(char *s) {
    int n = (int)strlen(s);
    while (n > 0 && (s[n - 1] == ' ' || s[n - 1] == '\t' || s[n - 1] == '\r' || s[n - 1] == '\n')) s[--n] = '\0';
}

typedef void (*LineFn)(char *line, void *ctx);

/* Calls fn for every line. Handles CR (Classic Mac), LF and CRLF. */
static void for_each_line(char *text, LineFn fn, void *ctx) {
    char *p = text;
    while (*p) {
        char *start = p;
        while (*p && *p != '\r' && *p != '\n') p++;
        if (*p) {
            char sep = *p;
            *p++ = '\0';
            if (sep == '\r' && *p == '\n') p++;
        }
        fn(start, ctx);
    }
}

static void set_message(const char *m) {
    copy_str(gMessage, sizeof(gMessage), m);
    if (gWin) {
        Rect r = { 250, 8, 268, 560 };
        InvalRect(&r);
    }
}

/* ------------------------------------------------------------------ */
/* File Manager access to the _LANDISC share                           */
/* ------------------------------------------------------------------ */

static Boolean file_exists(short vref, long dirID, const char *name) {
    CInfoPBRec pb;
    Str255 n;
    c2p(name, n);
    memset(&pb, 0, sizeof(pb));
    pb.hFileInfo.ioNamePtr = n;
    pb.hFileInfo.ioVRefNum = vref;
    pb.hFileInfo.ioDirID = dirID;
    pb.hFileInfo.ioFDirIndex = 0;
    return PBGetCatInfoSync(&pb) == noErr;
}

static Boolean is_control_volume(short vref) {
    return file_exists(vref, fsRtDirID, "STATUS.TXT") && file_exists(vref, fsRtDirID, "COMMAND.TXT");
}

/* Reads a whole file from the share root into gFileBuf (NUL terminated). */
static Boolean read_share_file(const char *name, char **out) {
    Str255 pname;
    short ref = 0;
    long count, eof = 0;
    OSErr err;

    *out = NULL;
    if (!gHasShare || gFileBuf == NULL) return false;
    c2p(name, pname);
    err = FSOpen(pname, gVRef, &ref);
    if (err != noErr) return false;
    GetEOF(ref, &eof);
    count = eof;
    if (count > FILE_BUF - 1) count = FILE_BUF - 1;
    SetFPos(ref, fsFromStart, 0);
    err = FSRead(ref, &count, gFileBuf);
    FSClose(ref);
    if (err != noErr && err != eofErr) return false;
    gFileBuf[count] = '\0';
    *out = gFileBuf;
    return true;
}

/* Overwrites COMMAND.TXT in the share root. */
static OSErr write_command(const char *text) {
    Str255 pname;
    short ref = 0;
    long count;
    OSErr err;

    c2p("COMMAND.TXT", pname);
    err = FSOpen(pname, gVRef, &ref);
    if (err != noErr) return err;
    err = SetEOF(ref, 0);
    if (err == noErr) err = SetFPos(ref, fsFromStart, 0);
    if (err == noErr) {
        count = (long)strlen(text);
        err = FSWrite(ref, &count, (Ptr)text);
    }
    FSClose(ref);
    FlushVol(NULL, gVRef);
    return err;
}

typedef struct {
    short  vref[MAX_VOLUMES];
    Str255 name[MAX_VOLUMES];
    short  count;
} VolumeList;

static void list_volumes(VolumeList *vl, Boolean onlyControl) {
    HParamBlockRec pb;
    short index;
    vl->count = 0;
    for (index = 1; vl->count < MAX_VOLUMES; index++) {
        Str255 nm;
        nm[0] = 0;
        memset(&pb, 0, sizeof(pb));
        pb.volumeParam.ioNamePtr = nm;
        pb.volumeParam.ioVolIndex = index;
        if (PBHGetVInfoSync(&pb) != noErr) break;
        if (onlyControl && !is_control_volume(pb.volumeParam.ioVRefNum)) continue;
        vl->vref[vl->count] = pb.volumeParam.ioVRefNum;
        memcpy(vl->name[vl->count], nm, nm[0] + 1);
        vl->count++;
    }
}

static void set_share(short vref, ConstStr255Param name) {
    gVRef = vref;
    memcpy(gVolName, name, name[0] + 1);
    gHasShare = true;
}

static Boolean find_control_share(void) {
    VolumeList vl;
    short i;
    char nm[64];

    if (gHasShare) {
        list_volumes(&vl, true);
        for (i = 0; i < vl.count; i++) {
            if (vl.vref[i] == gVRef) return true;
        }
        gHasShare = false;
    }
    list_volumes(&vl, true);
    if (vl.count == 0) return false;
    for (i = 0; i < vl.count; i++) {
        p2c(vl.name[i], nm, sizeof(nm));
        if (nm[0] == '_' && ci_contains(nm, "landisc")) {
            set_share(vl.vref[i], vl.name[i]);
            return true;
        }
    }
    set_share(vl.vref[0], vl.name[0]);
    return true;
}

/* ------------------------------------------------------------------ */
/* STATUS.TXT / LIBRARY.TXT parsing                                    */
/* ------------------------------------------------------------------ */

static void parse_slot_line(char *line, void *ctx) {
    char *p = line;
    short num = 0, i;
    SlotInfo *s;
    (void)ctx;
    if (gSlotCount >= MAX_SLOTS) return;
    if (*p < '0' || *p > '9') return;
    while (*p >= '0' && *p <= '9') num = (short)(num * 10 + (*p++ - '0'));
    while (*p == ' ') p++;
    if (*p == '\0') return;
    s = &gSlots[gSlotCount];
    memset(s, 0, sizeof(*s));
    s->number = num;
    i = 0;
    while (*p && *p != ' ' && i < 15) s->name[i++] = *p++;
    s->name[i] = '\0';
    while (*p == ' ') p++;
    i = 0;
    /* The disc label column is 16 wide; two or more spaces end it. */
    while (*p && !(p[0] == ' ' && p[1] == ' ') && i < 19) s->label[i++] = *p++;
    s->label[i] = '\0';
    trim_right(s->label);
    while (*p == ' ') p++;
    copy_str(s->image, sizeof(s->image), p);
    trim_right(s->image);
    if (s->name[0]) gSlotCount++;
}

static void parse_lib_line(char *line, void *ctx) {
    char *p = line;
    short idx = 0, i;
    LibItem *it;
    (void)ctx;
    if (gLibCount >= MAX_IMAGES) return;
    while (*p == ' ') p++;
    if (*p < '0' || *p > '9') return;
    while (*p >= '0' && *p <= '9') idx = (short)(idx * 10 + (*p++ - '0'));
    while (*p == ' ') p++;
    if (*p == '\0') return;
    it = &gLib[gLibCount];
    memset(it, 0, sizeof(*it));
    it->index = idx;
    i = 0;
    while (*p && *p != ' ' && i < 127) it->path[i++] = *p++;
    it->path[i] = '\0';
    while (*p == ' ') p++;
    copy_str(it->label, sizeof(it->label), p);
    trim_right(it->label);
    gLibCount++;
}

static Boolean slot_is_empty(const SlotInfo *s) {
    return s->image[0] == '\0' || strcmp(s->image, "-") == 0;
}

/* ------------------------------------------------------------------ */
/* Lists                                                               */
/* ------------------------------------------------------------------ */

static void fill_list(ListHandle list, short count, Boolean slots) {
    short i;
    Point cell;
    char line[220];
    if (!list) return;
    LDelRow(0, 0, list);
    for (i = 0; i < count; i++) {
        if (slots) {
            SlotInfo *s = &gSlots[i];
            snprintf(line, sizeof(line), "%s:  %s%s%s", s->name,
                     slot_is_empty(s) ? "(empty)" : s->label,
                     slot_is_empty(s) ? "" : "  -  ",
                     slot_is_empty(s) ? "" : s->image);
        } else {
            LibItem *it = &gLib[i];
            if (it->label[0]) snprintf(line, sizeof(line), "%d  %s  (%s)", (int)it->index, it->path, it->label);
            else snprintf(line, sizeof(line), "%d  %s", (int)it->index, it->path);
        }
        SetPt(&cell, 0, i);
        LAddRow(1, i, list);
        LSetCell(line, (short)strlen(line), cell, list);
    }
    if (count > 0) {
        SetPt(&cell, 0, 0);
        LSetSelect(true, cell, list);
    }
}

static short selected_row(ListHandle list) {
    Point cell;
    if (!list) return -1;
    SetPt(&cell, 0, 0);
    if (LGetSelect(true, &cell, list)) return cell.v;
    return -1;
}

static void refresh_all(void) {
    char *buf;
    char vol[64];

    if (!find_control_share()) {
        gSlotCount = 0;
        gLibCount = 0;
        fill_list(gSlotList, 0, true);
        fill_list(gLibList, 0, false);
        set_message("The _LANDISC share is not mounted. Mount it with the Chooser (AppleShare), then click Refresh.");
        return;
    }
    gSlotCount = 0;
    if (read_share_file("STATUS.TXT", &buf)) for_each_line(buf, parse_slot_line, NULL);
    gLibCount = 0;
    if (read_share_file("LIBRARY.TXT", &buf)) for_each_line(buf, parse_lib_line, NULL);
    fill_list(gSlotList, gSlotCount, true);
    fill_list(gLibList, gLibCount, false);
    p2c(gVolName, vol, sizeof(vol));
    snprintf(gMessage, sizeof(gMessage), "Connected to %s: %d slots, %d library images.", vol, (int)gSlotCount, (int)gLibCount);
    set_message(gMessage);
}

/* ------------------------------------------------------------------ */
/* Commands                                                            */
/* ------------------------------------------------------------------ */

typedef struct { Boolean cleared; } ClearCtx;

static void check_cleared_line(char *line, void *ctx) {
    ClearCtx *c = (ClearCtx *)ctx;
    char *p = line;
    while (*p == ' ' || *p == '\t') p++;
    if (*p && *p != '#') c->cleared = false;
}

typedef struct { char *out; short outsz; } ResultCtx;

static void result_line(char *line, void *ctx) {
    ResultCtx *r = (ResultCtx *)ctx;
    if (strncmp(line, "OK ", 3) == 0 || strncmp(line, "ERR ", 4) == 0) copy_str(r->out, r->outsz, line);
}

/* Writes a command to COMMAND.TXT and waits for the server to clear it. */
static Boolean send_command(const char *cmd, char *res, short ressz) {
    char text[220];
    char *buf;
    unsigned long start;
    OSErr err;
    ClearCtx cc;
    ResultCtx rc;
    CursHandle watch = GetCursor(watchCursor);

    res[0] = '\0';
    if (!gHasShare) {
        copy_str(res, ressz, "ERR the _LANDISC share is not mounted.");
        return false;
    }
    snprintf(text, sizeof(text), "%s\r", cmd);
    err = write_command(text);
    if (err != noErr) {
        snprintf(res, ressz, "ERR cannot write COMMAND.TXT (%d). Is the share writable?", (int)err);
        return false;
    }
    if (watch) SetCursor(*watch);
    start = TickCount();
    while (TickCount() - start < CMD_TIMEOUT) {
        if (read_share_file("COMMAND.TXT", &buf)) {
            cc.cleared = true;
            for_each_line(buf, check_cleared_line, &cc);
            if (cc.cleared) {
                if (read_share_file("RESULT.TXT", &buf)) {
                    rc.out = res; rc.outsz = ressz;
                    for_each_line(buf, result_line, &rc);
                }
                InitCursor();
                if (!res[0]) copy_str(res, ressz, "OK command completed.");
                return strncmp(res, "ERR ", 4) != 0;
            }
        }
        {
            unsigned long until = TickCount() + 15;
            while (TickCount() < until) { }
        }
    }
    InitCursor();
    copy_str(res, ressz, "Sent. Timed out waiting for the server; click Refresh.");
    return true;
}

static void run_command(const char *cmd) {
    char res[256];
    send_command(cmd, res, sizeof(res));
    refresh_all();
    set_message(res);
}

static void do_load(void) {
    short si = selected_row(gSlotList);
    short li = selected_row(gLibList);
    char cmd[200];
    if (si < 0 || si >= gSlotCount) { set_message("Select a slot first."); SysBeep(1); return; }
    if (li < 0 || li >= gLibCount) { set_message("Select a library image first."); SysBeep(1); return; }
    snprintf(cmd, sizeof(cmd), "LOAD %s #%d", gSlots[si].name, (int)gLib[li].index);
    run_command(cmd);
}

static void do_eject(void) {
    short si = selected_row(gSlotList);
    char cmd[64];
    if (si < 0 || si >= gSlotCount) { set_message("Select a slot first."); SysBeep(1); return; }
    snprintf(cmd, sizeof(cmd), "EJECT %s", gSlots[si].name);
    run_command(cmd);
}

/* ------------------------------------------------------------------ */
/* Multi-disc sets (Next Disc)                                         */
/* ------------------------------------------------------------------ */

static const char *base_name(const char *path) {
    const char *b = path, *p;
    for (p = path; *p; p++) if (*p == '/' || *p == ':') b = p + 1;
    return b;
}

static Boolean is_sep(char c) {
    return c == ' ' || c == '_' || c == '-' || c == '.';
}

/* Splits "Game (Disc 2).iso" into a set base and disc number. */
static Boolean parse_disc_set(const char *path, char *base, short basesz, short *num) {
    char stem[128];
    const char *b = base_name(path);
    short n = 0, end, i, digits, numStart, marker;
    static const char *words[] = { "disc", "disk", "dvd", "cd", "d", NULL };

    while (b[n] && n < 127) { stem[n] = b[n]; n++; }
    stem[n] = '\0';
    for (i = (short)(n - 1); i > 0; i--) {
        if (stem[i] == '.') { stem[i] = '\0'; n = i; break; }
    }

    end = n;
    while (end > 0 && (stem[end - 1] == ' ' || stem[end - 1] == ')' || stem[end - 1] == ']')) end--;
    /* optional "of N" or "/N" suffix */
    {
        short e = end, d = 0, k;
        while (d < e && stem[e - 1 - d] >= '0' && stem[e - 1 - d] <= '9') d++;
        if (d > 0 && d <= 2) {
            k = (short)(e - d);
            while (k > 0 && is_sep(stem[k - 1])) k--;
            if (k >= 2 && lower(stem[k - 1]) == 'f' && lower(stem[k - 2]) == 'o') {
                end = (short)(k - 2);
                while (end > 0 && is_sep(stem[end - 1])) end--;
            } else if (k > 0 && stem[k - 1] == '/') {
                end = (short)(k - 1);
            }
        }
    }
    digits = 0;
    while (digits < end && stem[end - 1 - digits] >= '0' && stem[end - 1 - digits] <= '9') digits++;
    if (digits == 0 || digits > 2) return false;
    numStart = (short)(end - digits);
    *num = 0;
    for (i = numStart; i < end; i++) *num = (short)(*num * 10 + (stem[i] - '0'));
    marker = numStart;
    while (marker > 0 && is_sep(stem[marker - 1])) marker--;
    for (i = 0; words[i]; i++) {
        short wl = (short)strlen(words[i]);
        short k, bl, dl, o, j;
        if (marker < wl) continue;
        for (k = 0; k < wl; k++) {
            if (lower(stem[marker - wl + k]) != words[i][k]) break;
        }
        if (k != wl) continue;
        /* "d" alone must be separated, otherwise "disc" words already matched earlier */
        bl = (short)(marker - wl);
        if (bl == 0) continue;
        dl = (short)(b - path);
        o = 0;
        for (j = 0; j < dl && o < basesz - 1; j++) base[o++] = lower(path[j]);
        for (j = 0; j < bl && o < basesz - 1; j++) base[o++] = lower(stem[j]);
        while (o > 0 && (is_sep(base[o - 1]) || base[o - 1] == '(' || base[o - 1] == '[')) o--;
        base[o] = '\0';
        return o > 0;
    }
    return false;
}

static const LibItem *next_disc(const char *current) {
    char curBase[200], b[200];
    short curNum, n, i, members = 0;
    const LibItem *best = NULL, *first = NULL;
    short bestNum = 0, firstNum = 0;

    if (!parse_disc_set(current, curBase, sizeof(curBase), &curNum)) return NULL;
    for (i = 0; i < gLibCount; i++) {
        if (!parse_disc_set(gLib[i].path, b, sizeof(b), &n)) continue;
        if (!ci_equal(b, curBase)) continue;
        members++;
        if (n > curNum && (best == NULL || n < bestNum)) { best = &gLib[i]; bestNum = n; }
        if (first == NULL || n < firstNum) { first = &gLib[i]; firstNum = n; }
    }
    if (members < 2) return NULL;
    return best ? best : first;
}

static void do_next(void) {
    short si = selected_row(gSlotList);
    const LibItem *nx;
    char cmd[64];
    if (si < 0 || si >= gSlotCount) { set_message("Select a slot first."); SysBeep(1); return; }
    if (slot_is_empty(&gSlots[si])) { set_message("That slot is empty."); SysBeep(1); return; }
    nx = next_disc(gSlots[si].image);
    if (!nx) {
        char m[200];
        snprintf(m, sizeof(m), "%s is not part of a multi-disc set.", base_name(gSlots[si].image));
        set_message(m);
        SysBeep(1);
        return;
    }
    snprintf(cmd, sizeof(cmd), "LOAD %s #%d", gSlots[si].name, (int)nx->index);
    run_command(cmd);
}

/* ------------------------------------------------------------------ */
/* Classic Mac Extensions Check                                        */
/* ------------------------------------------------------------------ */

typedef struct {
    const char *name;
    const char *note;
    Boolean found;
} ExtensionInfo;

static ExtensionInfo gExtensions[] = {
    { "Foreign File Access",     "reads PC and other non-Mac discs", false },
    { "ISO 9660 File Access",    "reads ISO 9660 CD-ROMs", false },
    { "High Sierra File Access", "reads older High Sierra CD-ROMs", false },
    { "Audio CD Access",         "plays audio CD tracks", false },
    { "Apple CD/DVD Driver",     "talks to the CD/DVD drive", false },
    { "UDF Volume Access",       "reads UDF DVD images", false },
    { "Joliet Volume Access",    "reads long Joliet names (2.1b5 recommended)", false }
};
#define EXT_COUNT ((short)(sizeof(gExtensions) / sizeof(gExtensions[0])))

static short   gExtFound = 0;
static Boolean gExtFolderOK = false;

static void scan_extensions(void) {
    short vref, index, i;
    long dirID;

    gExtFound = 0;
    gExtFolderOK = false;
    for (i = 0; i < EXT_COUNT; i++) gExtensions[i].found = false;
    if (FindFolder(kOnSystemDisk, kExtensionFolderType, kDontCreateFolder, &vref, &dirID) != noErr) return;
    gExtFolderOK = true;
    for (index = 1; ; index++) {
        CInfoPBRec pb;
        Str255 nm;
        char name[64];
        nm[0] = 0;
        memset(&pb, 0, sizeof(pb));
        pb.hFileInfo.ioNamePtr = nm;
        pb.hFileInfo.ioVRefNum = vref;
        pb.hFileInfo.ioDirID = dirID;
        pb.hFileInfo.ioFDirIndex = index;
        if (PBGetCatInfoSync(&pb) != noErr) break;
        p2c(nm, name, sizeof(name));
        for (i = 0; i < EXT_COUNT; i++) {
            size_t l = strlen(gExtensions[i].name);
            /* Accept the exact name or a version suffix, e.g. "Joliet Volume Access 2.1b5". */
            if (!gExtensions[i].found && ci_prefix(name, gExtensions[i].name) &&
                (name[l] == '\0' || name[l] == ' ')) {
                gExtensions[i].found = true;
                gExtFound++;
            }
        }
    }
}

static void build_extensions_report(char *text, size_t sz) {
    size_t len = 0;
    short i;
    scan_extensions();
    text[0] = '\0';
    if (!gExtFolderOK) len += snprintf(text + len, sz - len, "Could not find the Extensions folder.\r\r");
    len += snprintf(text + len, sz - len, "%d of %d optical extensions are in System Folder:Extensions:\r\r",
                    (int)gExtFound, (int)EXT_COUNT);
    for (i = 0; i < EXT_COUNT && len < sz; i++) {
        len += snprintf(text + len, sz - len, "%s  %s - %s\r",
                        gExtensions[i].found ? "[OK]     " : "[Missing]",
                        gExtensions[i].name, gExtensions[i].note);
    }
    if (gExtFound < EXT_COUNT && len < sz) {
        snprintf(text + len, sz - len,
            "\rTo install a missing extension:\r"
            "1. Open the LanDisc server's clients folder, <server>/clients/, over AFP or SMB, "
            "or download it from http://<server>:8080/clients/.\r"
            "2. Copy the extension into System Folder:Extensions:.\r"
            "3. Restart this Mac.\r"
            "If you only open LanDisc slot shares in the Finder, the server already unpacks each disc, "
            "so these extensions only matter when this Mac reads a real or virtual CD/DVD.");
    }
}

static void draw_report(const char *text, const Rect *box) {
    long len = (long)strlen(text);
    Handle th = NewHandle(len);
    if (!th) return;
    memcpy(*th, text, len);
    TextFont(kFontIDGeneva);
    TextSize(9);
    TETextBox(*th, len, box, teFlushDefault);
    DisposeHandle(th);
}

static void show_extensions_dialog(void) {
    DialogPtr dlg;
    short item, kind;
    Handle h;
    Rect box;
    static char text[1600];

    build_extensions_report(text, sizeof(text));
    dlg = GetNewDialog(kDlogExtensions, NULL, (WindowPtr)-1L);
    if (!dlg) return;
    GetDialogItem(dlg, kExtText, &kind, &h, &box);
    SetPort(dlg);
    ShowWindow(dlg);
    do {
        draw_report(text, &box);
        ModalDialog(NULL, &item);
    } while (item != kExtOK);
    DisposeDialog(dlg);
    SetPort(gWin);
    InvalRect(&gWin->portRect);
}

/* ------------------------------------------------------------------ */
/* Volume chooser                                                      */
/* ------------------------------------------------------------------ */

static ListHandle gVolPickList = NULL;

static pascal Boolean dialog_keys(DialogPtr dlg, EventRecord *ev, short *item) {
    if (ev->what == mouseDown && gVolPickList) {
        Point pt = ev->where;
        GrafPtr save;
        GetPort(&save);
        SetPort(dlg);
        GlobalToLocal(&pt);
        if (PtInRect(pt, &(*gVolPickList)->rView)) {
            LClick(pt, ev->modifiers, gVolPickList);
            SetPort(save);
            *item = kVolText;   /* not a button: keep the dialog open */
            return true;
        }
        SetPort(save);
    }
    if (ev->what == keyDown || ev->what == autoKey) {
        char c = (char)(ev->message & charCodeMask);
        if (c == '\r' || c == 3) { *item = kVolOK; return true; }
        if (c == 27 || ((ev->modifiers & cmdKey) && c == '.')) { *item = kVolCancel; return true; }
    }
    return false;
}

static void choose_volume(void) {
    DialogPtr dlg;
    short item, i, kind;
    Handle h;
    Rect box, dataBounds;
    Point cell, cellSize;
    ListHandle list = NULL;
    VolumeList vl;
    Boolean onlyControl = true;
    ModalFilterUPP filter = NewModalFilterUPP(dialog_keys);

    dlg = GetNewDialog(kDlogVolumes, NULL, (WindowPtr)-1L);
    if (!dlg) { DisposeModalFilterUPP(filter); return; }
    GetDialogItem(dlg, kVolList, &kind, &h, &box);
    SetPort(dlg);
    InsetRect(&box, 1, 1);
    SetRect(&dataBounds, 0, 0, 1, 0);
    SetPt(&cellSize, 0, 0);
    list = LNew(&box, &dataBounds, cellSize, 0, dlg, true, false, false, true);
    if (list) (*list)->selFlags = lOnlyOne;
    gVolPickList = list;
    vl.count = 0;

    for (;;) {
        list_volumes(&vl, onlyControl);
        if (list) {
            LDelRow(0, 0, list);
            for (i = 0; i < vl.count; i++) {
                LAddRow(1, i, list);
                SetPt(&cell, 0, i);
                LSetCell(vl.name[i] + 1, vl.name[i][0], cell, list);
                if (gHasShare && vl.vref[i] == gVRef) LSetSelect(true, cell, list);
            }
            if (vl.count > 0 && selected_row(list) < 0) {
                SetPt(&cell, 0, 0);
                LSetSelect(true, cell, list);
            }
        }
        GetDialogItem(dlg, kVolText, &kind, &h, &box);
        {
            Str255 t;
            c2p(onlyControl ? "Volumes that hold STATUS.TXT and COMMAND.TXT:" : "All mounted volumes:", t);
            SetDialogItemText(h, t);
        }
        GetDialogItem(dlg, kVolAll, &kind, &h, &box);
        if (h) SetControlValue((ControlHandle)h, onlyControl ? 0 : 1);
        ShowWindow(dlg);
        if (list) LUpdate(dlg->visRgn, list);
        item = 0;
        ModalDialog(filter, &item);
        if (item == kVolAll) {
            onlyControl = !onlyControl;
            continue;
        }
        if (item == kVolList || item == kVolText) continue;
        break;
    }
    if (item == kVolOK && list) {
        short row = selected_row(list);
        if (row >= 0 && row < vl.count) set_share(vl.vref[row], vl.name[row]);
    }
    gVolPickList = NULL;
    if (list) LDispose(list);
    DisposeDialog(dlg);
    DisposeModalFilterUPP(filter);
    SetPort(gWin);
    refresh_all();
}

/* ------------------------------------------------------------------ */
/* App Launcher                                                        */
/* ------------------------------------------------------------------ */

static void do_launcher(void) {
    DialogPtr dlg;
    short item, kind, si, li;
    Handle h;
    Rect box;
    char text[400];
    char cmd[200];
    char res[256];
    StandardFileReply reply;
    SFTypeList types;

    si = selected_row(gSlotList);
    li = selected_row(gLibList);
    if (si < 0 || si >= gSlotCount) { set_message("Select a slot first."); SysBeep(1); return; }
    if (li < 0 || li >= gLibCount) { set_message("Select the library image the app needs first."); SysBeep(1); return; }

    snprintf(text, sizeof(text),
             "Load #%d  %s\rinto slot %s, then choose the application to launch.\r\r"
             "Use \"Load Only\" to mount the disc without launching anything.",
             (int)gLib[li].index, gLib[li].path, gSlots[si].name);
    dlg = GetNewDialog(kDlogLauncher, NULL, (WindowPtr)-1L);
    if (!dlg) return;
    GetDialogItem(dlg, kLaunchText, &kind, &h, &box);
    SetPort(dlg);
    ShowWindow(dlg);
    item = 0;
    while (item != kLaunchRun && item != kLaunchCancel && item != kLaunchOnly) {
        draw_report(text, &box);
        ModalDialog(NULL, &item);
    }
    DisposeDialog(dlg);
    SetPort(gWin);
    InvalRect(&gWin->portRect);
    if (item == kLaunchCancel) return;

    snprintf(cmd, sizeof(cmd), "LOAD %s #%d", gSlots[si].name, (int)gLib[li].index);
    if (!send_command(cmd, res, sizeof(res))) {
        refresh_all();
        set_message(res);
        return;
    }
    refresh_all();
    set_message(res);
    if (item == kLaunchOnly) return;

    types[0] = 'APPL';
    StandardGetFile(NULL, 1, types, &reply);
    if (reply.sfGood) {
        LaunchParamBlockRec lpb;
        memset(&lpb, 0, sizeof(lpb));
        lpb.launchBlockID = extendedBlock;
        lpb.launchEPBLength = extendedBlockLen;
        lpb.launchFileFlags = 0;
        lpb.launchControlFlags = launchContinue | launchNoFileFlags;
        lpb.launchAppSpec = &reply.sfFile;
        lpb.launchAppParameters = NULL;
        if (LaunchApplication(&lpb) != noErr) {
            set_message("The disc is loaded, but the application could not be launched.");
        }
    }
}

/* ------------------------------------------------------------------ */
/* Main window                                                         */
/* ------------------------------------------------------------------ */

static ListHandle make_list(const Rect *bounds) {
    Rect dataBounds, b = *bounds;
    Point cellSize;
    ListHandle list;
    SetRect(&dataBounds, 0, 0, 1, 0);
    SetPt(&cellSize, 0, 0);
    list = LNew(&b, &dataBounds, cellSize, 0, gWin, true, false, false, true);
    if (list) (*list)->selFlags = lOnlyOne;
    return list;
}

static void draw_label(short x, short y, const char *s) {
    Str255 p;
    c2p(s, p);
    MoveTo(x, y);
    DrawString(p);
}

static void draw_window(void) {
    Rect r;
    Str255 p;
    SetPort(gWin);
    TextFont(kFontIDGeneva);
    TextSize(10);
    draw_label(10, 18, "Slots");
    draw_label(286, 18, "Library");
    /* frames around the lists */
    SetRect(&r, 9, 23, 286, 216); FrameRect(&r);
    SetRect(&r, 285, 23, 568, 216); FrameRect(&r);
    if (gSlotList) LUpdate(gWin->visRgn, gSlotList);
    if (gLibList) LUpdate(gWin->visRgn, gLibList);
    /* message line */
    SetRect(&r, 8, 250, 560, 268);
    EraseRect(&r);
    c2p(gMessage, p);
    MoveTo(10, 263);
    DrawString(p);
    DrawControls(gWin);
}

static void create_window(void) {
    Rect slotsR = { 24, 10, 215, 270 };
    Rect libR = { 24, 286, 215, 552 };
    static const char *titles[kBtnCount] = {
        "Load", "Next Disc", "Eject", "Refresh", "App Launcher...", "Extensions Check...", "Choose Share..."
    };
    static const Rect rects[kBtnCount] = {
        { 224, 10, 244, 72 },     /* Load */
        { 224, 78, 244, 150 },    /* Next Disc */
        { 224, 156, 244, 212 },   /* Eject */
        { 224, 218, 244, 270 },   /* Refresh */
        { 224, 286, 244, 372 },   /* App Launcher... */
        { 224, 378, 244, 478 },   /* Extensions Check... */
        { 224, 484, 244, 552 }    /* Choose Share... */
    };
    short i;
    gWin = GetNewWindow(kWindMain, NULL, (WindowPtr)-1L);
    SetPort(gWin);
    TextFont(kFontIDGeneva);
    TextSize(10);
    gSlotList = make_list(&slotsR);
    gLibList = make_list(&libR);
    for (i = 0; i < kBtnCount; i++) {
        Str255 t;
        c2p(titles[i], t);
        gButtons[i] = NewControl(gWin, &rects[i], t, true, 0, 0, 1, pushButProc, 0);
    }
    ShowWindow(gWin);
}

static void setup_menus(void) {
    Handle mbar = GetNewMBar(128);
    SetMenuBar(mbar);
    AppendResMenu(GetMenuHandle(kMenuApple), 'DRVR');
    DrawMenuBar();
}

static void show_message_alert(const char *msg) {
    Str255 p;
    c2p(msg, p);
    ParamText(p, NULL, NULL, NULL);
    Alert(kAlrtMessage, NULL);
}

static void handle_menu(long choice) {
    short menu = HiWord(choice);
    short item = LoWord(choice);
    Str255 name;

    switch (menu) {
    case kMenuApple:
        if (item == kAppleAbout) {
            Alert(kAlrtAbout, NULL);
        } else {
            GetMenuItemText(GetMenuHandle(kMenuApple), item, name);
            OpenDeskAcc(name);
        }
        break;
    case kMenuFile:
        if (item == kFileChoose) choose_volume();
        else if (item == kFileQuit) gDone = true;
        break;
    case kMenuControl:
        if (item == kCtlLoad) do_load();
        else if (item == kCtlNext) do_next();
        else if (item == kCtlEject) do_eject();
        else if (item == kCtlRefresh) refresh_all();
        else if (item == kCtlExtensions) show_extensions_dialog();
        break;
    case kMenuApps:
        if (item == kAppsLauncher) do_launcher();
        break;
    }
    HiliteMenu(0);
}

static void handle_button(short which) {
    switch (which) {
    case kBtnLoad: do_load(); break;
    case kBtnNext: do_next(); break;
    case kBtnEject: do_eject(); break;
    case kBtnRefresh: refresh_all(); break;
    case kBtnLauncher: do_launcher(); break;
    case kBtnExtensions: show_extensions_dialog(); break;
    case kBtnChoose: choose_volume(); break;
    }
}

static void handle_mouse_down(EventRecord *ev) {
    WindowPtr win;
    short part = FindWindow(ev->where, &win);
    switch (part) {
    case inMenuBar:
        handle_menu(MenuSelect(ev->where));
        break;
    case inSysWindow:
        SystemClick(ev, win);
        break;
    case inDrag: {
        Rect bounds = qd.screenBits.bounds;
        InsetRect(&bounds, 4, 4);
        DragWindow(win, ev->where, &bounds);
        break;
    }
    case inGoAway:
        if (TrackGoAway(win, ev->where)) gDone = true;
        break;
    case inContent: {
        Point pt;
        ControlHandle ctl;
        short i;
        if (win != FrontWindow()) { SelectWindow(win); break; }
        SetPort(win);
        pt = ev->where;
        GlobalToLocal(&pt);
        if (FindControl(pt, win, &ctl) && TrackControl(ctl, pt, NULL)) {
            for (i = 0; i < kBtnCount; i++) {
                if (gButtons[i] == ctl) { handle_button(i); break; }
            }
            break;
        }
        if (gSlotList && PtInRect(pt, &(*gSlotList)->rView)) {
            LClick(pt, ev->modifiers, gSlotList);
        } else if (gLibList && PtInRect(pt, &(*gLibList)->rView)) {
            Boolean dbl = LClick(pt, ev->modifiers, gLibList);
            if (dbl) do_load();
        }
        break;
    }
    }
}

static void handle_key(EventRecord *ev) {
    char c = (char)(ev->message & charCodeMask);
    if (ev->modifiers & cmdKey) {
        handle_menu(MenuKey(c));
        return;
    }
    if (c == '\r' || c == 3) do_load();
    else if (c == 'n' || c == 'N') do_next();
    else if (c == 'e' || c == 'E') do_eject();
    else if (c == 'r' || c == 'R') refresh_all();
}

int main(void) {
    EventRecord ev;

    InitGraf(&qd.thePort);
    InitFonts();
    InitWindows();
    InitMenus();
    TEInit();
    InitDialogs(NULL);
    InitCursor();

    gVolName[0] = 0;
    gFileBuf = NewPtr(FILE_BUF);
    if (!gFileBuf) {
        show_message_alert("Not enough memory. Give LanDisc Classic more memory in Get Info.");
        return 1;
    }

    setup_menus();
    create_window();
    refresh_all();

    /* Startup Classic Mac Extensions Check: only prompt when something is missing. */
    scan_extensions();
    if (gExtFound < EXT_COUNT) show_extensions_dialog();

    while (!gDone) {
        WaitNextEvent(everyEvent, &ev, 30, NULL);
        switch (ev.what) {
        case mouseDown:
            handle_mouse_down(&ev);
            break;
        case keyDown:
        case autoKey:
            handle_key(&ev);
            break;
        case updateEvt:
            if ((WindowPtr)ev.message == gWin) {
                BeginUpdate(gWin);
                draw_window();
                EndUpdate(gWin);
            }
            break;
        case activateEvt:
            if (gSlotList) LActivate((ev.modifiers & activeFlag) != 0, gSlotList);
            if (gLibList) LActivate((ev.modifiers & activeFlag) != 0, gLibList);
            break;
        }
    }
    return 0;
}
