/*
 * LanDisc Classic - Classic Mac OS controller (System 7.0 - Mac OS 9.2.2)
 *
 * Talks to LanDisc over HTTP/1.0 using Open Transport (System 7.5.3 - 9.2.2)
 * or MacTCP (System 7.0 - 7.5.1), and falls back seamlessly to the mounted
 * _LANDISC AFP/SMB File Manager share when no server is configured or no
 * TCP/IP stack is installed.
 *
 * Build with Retro68 (68k or PowerPC) via CMakeLists.txt, or with MPW /
 * CodeWarrior using the matching landisc.r resource file.
 *
 * MIT License - CraZyP Productions
 */

#include <MacTypes.h>
#include <Quickdraw.h>
#include <Fonts.h>
#include <Windows.h>
#include <Menus.h>
#include <TextEdit.h>
#include <Dialogs.h>
#include <Controls.h>
#include <ControlDefinitions.h>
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

#include "net_transport.h"
#include "http_client.h"

#define MAX_SLOTS    16
#define MAX_IMAGES   512
#define MAX_VOLUMES  32
#define FILE_BUF     65536L
#define CMD_TIMEOUT  (15 * 60)   /* ticks */

enum {
    kMenuApple = 128, kMenuFile = 129, kMenuControl = 130, kMenuApps = 131,
    kWinMain = 128,
    kAlrtAbout = 128, kAlrtMessage = 129,
    kDlogExtensions = 128, kDlogLauncher = 129, kDlogVolume = 130, kDlogServer = 131
};

enum { kAppleAbout = 1 };
enum { kFileServer = 1, kFileChoose = 2, kFileQuit = 4 };
enum { kCtlLoad = 1, kCtlNext, kCtlEject, kCtlRefresh = 5, kCtlExtensions = 6 };
enum { kAppsLauncher = 1, kAppsDetect = 2 };

enum { kBtnLoad = 0, kBtnNext, kBtnEject, kBtnRefresh, kBtnLauncher, kBtnExtensions, kBtnServer, kBtnCount };

enum { kExtOK = 1, kExtText = 2, kExtDownload = 3 };
enum { kLaunchRun = 1, kLaunchCancel = 2, kLaunchText = 3, kLaunchOnly = 4 };
enum { kVolOK = 1, kVolCancel = 2, kVolList = 3, kVolText = 4, kVolAll = 5 };
enum {
    kSrvSave = 1, kSrvCancel = 2,
    kSrvHostLbl = 3, kSrvHost = 4,
    kSrvPortLbl = 5, kSrvPort = 6,
    kSrvPassLbl = 7, kSrvPass = 8,
    kSrvShareOnly = 9, kSrvInfo = 10
};

typedef struct {
    char name[32];
    char state[16];
    char image[128];
    char label[64];
} SlotInfo;

typedef struct {
    short index;
    char  path[128];
    char  label[64];
} LibItem;

static WindowPtr     gWin = NULL;
static ListHandle    gSlotList = NULL, gLibList = NULL;
static ControlHandle gButtons[kBtnCount];
static Boolean       gDone = false;
static Boolean       gHasShare = false;
static short         gVRef = 0;
static Str255        gVolName;
static char          gMessage[256] = "Starting LanDisc Classic...";

static ServerPrefs   gPrefs;
static Boolean       gUsingHTTP = false;

static SlotInfo      gSlots[MAX_SLOTS];
static short         gSlotCount = 0;
static LibItem       gLib[MAX_IMAGES];
static short         gLibCount = 0;
static char         *gFileBuf = NULL;

/* ------------------------------------------------------------------ */
/* String helpers                                                      */
/* ------------------------------------------------------------------ */

static void p2c(ConstStr255Param p, char *out, short outsz) {
    short n = p[0];
    if (n >= outsz) n = outsz - 1;
    memcpy(out, p + 1, n);
    out[n] = '\0';
}

static void c2p(const char *c, Str255 p) {
    size_t n = strlen(c);
    if (n > 255) n = 255;
    p[0] = (unsigned char)n;
    memcpy(p + 1, c, n);
}

static char lower(char c) {
    return (c >= 'A' && c <= 'Z') ? (char)(c + ('a' - 'A')) : c;
}

static Boolean ci_equal(const char *a, const char *b) {
    while (*a && *b) {
        if (lower(*a) != lower(*b)) return false;
        a++; b++;
    }
    return *a == '\0' && *b == '\0';
}

static Boolean ci_prefix(const char *s, const char *prefix) {
    while (*prefix) {
        if (lower(*s) != lower(*prefix)) return false;
        s++; prefix++;
    }
    return true;
}

static void copy_str(char *dst, short dstsz, const char *src) {
    strncpy(dst, src, dstsz - 1);
    dst[dstsz - 1] = '\0';
}

static void trim_right(char *s) {
    size_t n = strlen(s);
    while (n > 0 && (s[n - 1] == ' ' || s[n - 1] == '\t' || s[n - 1] == '\r' || s[n - 1] == '\n')) s[--n] = '\0';
}

typedef void (*LineFn)(char *line, void *ctx);

static void for_each_line(char *text, LineFn fn, void *ctx) {
    char *p = text;
    while (*p) {
        char *end = p;
        while (*end && *end != '\r' && *end != '\n') end++;
        if (*end) {
            *end++ = '\0';
            while (*end == '\r' || *end == '\n') end++;
        }
        fn(p, ctx);
        p = end;
    }
}

static void set_message(const char *m) {
    Rect r;
    copy_str(gMessage, sizeof(gMessage), m);
    if (!gWin) return;
    SetPort(gWin);
    SetRect(&r, 0, 250, 568, 276);
    InvalRect(&r);
}

static Boolean use_http(void) {
    return (gPrefs.mode == kNetModeAuto &&
            gPrefs.host[0] != '\0' &&
            net_active_stack() != kNetStackNone);
}

/* ------------------------------------------------------------------ */
/* _LANDISC share I/O (File Manager fallback)                          */
/* ------------------------------------------------------------------ */

static Boolean file_exists(short vref, long dirID, const char *name) {
    CInfoPBRec pb;
    Str255 p;
    c2p(name, p);
    memset(&pb, 0, sizeof(pb));
    pb.hFileInfo.ioNamePtr = p;
    pb.hFileInfo.ioVRefNum = vref;
    pb.hFileInfo.ioDirID = dirID;
    return PBGetCatInfoSync(&pb) == noErr;
}

static Boolean is_control_volume(short vref) {
    return file_exists(vref, fsRtDirID, "STATUS.TXT") &&
           file_exists(vref, fsRtDirID, "COMMAND.TXT");
}

static Boolean read_share_file(const char *name, char **out) {
    Str255 p;
    short ref = 0;
    long count = FILE_BUF - 1;
    OSErr err;
    if (!gHasShare || !gFileBuf) return false;
    c2p(name, p);
    err = HOpen(gVRef, fsRtDirID, p, fsRdPerm, &ref);
    if (err != noErr) return false;
    err = FSRead(ref, &count, gFileBuf);
    FSClose(ref);
    if (err != noErr && err != eofErr) return false;
    if (count < 0) count = 0;
    gFileBuf[count] = '\0';
    *out = gFileBuf;
    return true;
}

static OSErr write_command(const char *text) {
    Str255 p;
    short ref = 0;
    long count = (long)strlen(text);
    OSErr err;
    c2p("COMMAND.TXT", p);
    err = HOpen(gVRef, fsRtDirID, p, fsWrPerm, &ref);
    if (err == fnfErr) {
        err = HCreate(gVRef, fsRtDirID, p, 'LnDs', 'TEXT');
        if (err == noErr) err = HOpen(gVRef, fsRtDirID, p, fsWrPerm, &ref);
    }
    if (err != noErr) return err;
    SetEOF(ref, 0);
    err = FSWrite(ref, &count, text);
    FSClose(ref);
    return err;
}

typedef struct {
    short  vrefs[MAX_VOLUMES];
    Str255 names[MAX_VOLUMES];
    short  count;
} VolumeList;

static void list_volumes(VolumeList *vl, Boolean onlyControl) {
    short idx;
    vl->count = 0;
    for (idx = 1; vl->count < MAX_VOLUMES; idx++) {
        HParamBlockRec pb;
        Str255 name;
        name[0] = 0;
        memset(&pb, 0, sizeof(pb));
        pb.volumeParam.ioNamePtr = name;
        pb.volumeParam.ioVolIndex = idx;
        if (PBHGetVInfoSync(&pb) != noErr) break;
        if (onlyControl && !is_control_volume(pb.volumeParam.ioVRefNum)) continue;
        vl->vrefs[vl->count] = pb.volumeParam.ioVRefNum;
        memcpy(vl->names[vl->count], name, name[0] + 1);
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
    char name[64];

    if (gHasShare && is_control_volume(gVRef)) return true;
    gHasShare = false;
    list_volumes(&vl, false);
    for (i = 0; i < vl.count; i++) {
        p2c(vl.names[i], name, sizeof(name));
        if (ci_equal(name, "_LANDISC") && is_control_volume(vl.vrefs[i])) {
            set_share(vl.vrefs[i], vl.names[i]);
            return true;
        }
    }
    for (i = 0; i < vl.count; i++) {
        if (is_control_volume(vl.vrefs[i])) {
            set_share(vl.vrefs[i], vl.names[i]);
            return true;
        }
    }
    return false;
}

/* ------------------------------------------------------------------ */
/* Parsing STATUS.TXT / LIBRARY.TXT and HTTP JSON                      */
/* ------------------------------------------------------------------ */

static void parse_slot_line(char *line, void *ctx) {
    char *p = line;
    char *tok[4];
    short nt = 0;
    SlotInfo *s;
    (void)ctx;

    while (*p == ' ' || *p == '\t') p++;
    if (*p == '\0' || *p == '#') return;
    while (*p && nt < 4) {
        tok[nt++] = p;
        while (*p && *p != '\t') p++;
        if (*p == '\t') *p++ = '\0';
    }
    if (nt < 2 || ci_equal(tok[0], "SLOT") || gSlotCount >= MAX_SLOTS) return;
    s = &gSlots[gSlotCount++];
    memset(s, 0, sizeof(*s));
    copy_str(s->name, sizeof(s->name), tok[0]);
    copy_str(s->state, sizeof(s->state), tok[1]);
    if (nt >= 3) copy_str(s->image, sizeof(s->image), tok[2]);
    if (nt >= 4) copy_str(s->label, sizeof(s->label), tok[3]);
    trim_right(s->name); trim_right(s->state);
    trim_right(s->image); trim_right(s->label);
}

static void parse_lib_line(char *line, void *ctx) {
    char *p = line;
    char *tok[3];
    short nt = 0;
    LibItem *it;
    (void)ctx;

    while (*p == ' ' || *p == '\t') p++;
    if (*p == '\0' || *p == '#') return;
    while (*p && nt < 3) {
        tok[nt++] = p;
        while (*p && *p != '\t') p++;
        if (*p == '\t') *p++ = '\0';
    }
    if (nt < 2 || gLibCount >= MAX_IMAGES) return;
    it = &gLib[gLibCount++];
    memset(it, 0, sizeof(*it));
    it->index = (short)atoi(tok[0]);
    copy_str(it->path, sizeof(it->path), tok[1]);
    if (nt >= 3) copy_str(it->label, sizeof(it->label), tok[2]);
    trim_right(it->path); trim_right(it->label);
}

static void parse_slots_json(const char *json, long len) {
    const char *p = json;
    const char *end = json + len;
    const char *os, *oe;

    gSlotCount = 0;
    while (gSlotCount < MAX_SLOTS && (p = json_next_object(p, end, &os, &oe)) != NULL) {
        SlotInfo *s = &gSlots[gSlotCount];
        memset(s, 0, sizeof(*s));
        if (!json_get_string(os, oe, "name", s->name, sizeof(s->name))) continue;
        json_get_string(os, oe, "state", s->state, sizeof(s->state));
        json_get_string(os, oe, "image", s->image, sizeof(s->image));
        json_get_string(os, oe, "label", s->label, sizeof(s->label));
        gSlotCount++;
    }
}

static void parse_library_json(const char *json, long len) {
    const char *p = json;
    const char *end = json + len;
    const char *os, *oe;

    gLibCount = 0;
    while (gLibCount < MAX_IMAGES && (p = json_next_object(p, end, &os, &oe)) != NULL) {
        LibItem *it = &gLib[gLibCount];
        long idx = 0;
        memset(it, 0, sizeof(*it));
        if (!json_get_string(os, oe, "path", it->path, sizeof(it->path))) continue;
        if (json_get_int(os, oe, "index", &idx)) it->index = (short)idx;
        else it->index = (short)(gLibCount + 1);
        json_get_string(os, oe, "label", it->label, sizeof(it->label));
        gLibCount++;
    }
}

static Boolean slot_is_empty(const SlotInfo *s) {
    return ci_equal(s->state, "empty") || s->image[0] == '\0' || strcmp(s->image, "-") == 0;
}

/* ------------------------------------------------------------------ */
/* Lists and refresh                                                   */
/* ------------------------------------------------------------------ */

static void fill_list(ListHandle list, short count, Boolean slots) {
    short i;
    Point cell;
    char line[320];
    if (!list) return;
    LDelRow(0, 0, list);
    for (i = 0; i < count; i++) {
        if (slots) {
            SlotInfo *s = &gSlots[i];
            snprintf(line, sizeof(line), "%s:  %s%s%s", s->name,
                     slot_is_empty(s) ? "(empty)" : (s->label[0] ? s->label : s->image),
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

static void select_row(ListHandle list, short row) {
    Point cell;
    short i;
    if (!list || row < 0) return;
    for (i = 0; i < gLibCount; i++) {
        SetPt(&cell, 0, i);
        LSetSelect(i == row, cell, list);
    }
    LAutoScroll(list);
}

static Boolean refresh_via_http(char *errbuf, short errsz) {
    int status = 0;
    long rlen = 0;
    CursHandle watch = GetCursor(watchCursor);

    if (watch) SetCursor(*watch);
    if (!http_request(&gPrefs, "GET", "/api/v1/slots", NULL, NULL, 0,
                      &status, gFileBuf, FILE_BUF, &rlen, errbuf, errsz)) {
        InitCursor();
        return false;
    }
    if (status < 200 || status >= 300) {
        InitCursor();
        snprintf(errbuf, (size_t)errsz, "HTTP %d from /api/v1/slots", status);
        return false;
    }
    parse_slots_json(gFileBuf, rlen);

    if (!http_request(&gPrefs, "GET", "/api/v1/library", NULL, NULL, 0,
                      &status, gFileBuf, FILE_BUF, &rlen, errbuf, errsz)) {
        InitCursor();
        return false;
    }
    if (status < 200 || status >= 300) {
        InitCursor();
        snprintf(errbuf, (size_t)errsz, "HTTP %d from /api/v1/library", status);
        return false;
    }
    parse_library_json(gFileBuf, rlen);
    InitCursor();
    return true;
}

static void refresh_all(void) {
    char *buf;
    char vol[64];
    char errbuf[160];

    gUsingHTTP = false;
    if (use_http()) {
        if (refresh_via_http(errbuf, sizeof(errbuf))) {
            gUsingHTTP = true;
            fill_list(gSlotList, gSlotCount, true);
            fill_list(gLibList, gLibCount, false);
            snprintf(gMessage, sizeof(gMessage), "HTTP (%s) -> %s:%u: %d slots, %d images.",
                     net_stack_name(net_active_stack()), gPrefs.host,
                     (unsigned)(gPrefs.port ? gPrefs.port : 8080),
                     (int)gSlotCount, (int)gLibCount);
            set_message(gMessage);
            return;
        }
        /* HTTP failed; fall back to _LANDISC share if mounted. */
        if (!find_control_share()) {
            gSlotCount = 0;
            gLibCount = 0;
            fill_list(gSlotList, 0, true);
            fill_list(gLibList, 0, false);
            snprintf(gMessage, sizeof(gMessage), "HTTP failed (%s); _LANDISC share not mounted.", errbuf);
            set_message(gMessage);
            return;
        }
    } else if (!find_control_share()) {
        gSlotCount = 0;
        gLibCount = 0;
        fill_list(gSlotList, 0, true);
        fill_list(gLibList, 0, false);
        if (net_active_stack() != kNetStackNone) {
            snprintf(gMessage, sizeof(gMessage),
                     "Click Server... for HTTP (%s) or mount the _LANDISC share.",
                     net_stack_name(net_active_stack()));
            set_message(gMessage);
        } else {
            set_message("The _LANDISC share is not mounted. Mount it with the Chooser, then click Refresh.");
        }
        return;
    }

    gSlotCount = 0;
    if (read_share_file("STATUS.TXT", &buf)) for_each_line(buf, parse_slot_line, NULL);
    gLibCount = 0;
    if (read_share_file("LIBRARY.TXT", &buf)) for_each_line(buf, parse_lib_line, NULL);
    fill_list(gSlotList, gSlotCount, true);
    fill_list(gLibList, gLibCount, false);
    p2c(gVolName, vol, sizeof(vol));
    snprintf(gMessage, sizeof(gMessage), "_LANDISC (%s): %d slots, %d library images.",
             vol, (int)gSlotCount, (int)gLibCount);
    set_message(gMessage);
}

/* ------------------------------------------------------------------ */
/* Commands (HTTP API + _LANDISC fallback)                             */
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
static Boolean send_share_command(const char *cmd, char *res, short ressz) {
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
                if (!res[0]) copy_str(res, ressz, "OK done");
                return strncmp(res, "OK ", 3) == 0;
            }
        }
        {
            unsigned long t;
            Delay(15, &t);
        }
    }
    InitCursor();
    copy_str(res, ressz, "ERR timed out waiting for LanDisc.");
    return false;
}

static Boolean http_load_slot(const char *slot, const char *image, char *res, short ressz) {
    char path[96];
    char esc[256];
    char body[300];
    char errbuf[160];
    int status = 0;
    long rlen = 0;
    CursHandle watch = GetCursor(watchCursor);

    json_escape(image, esc, sizeof(esc));
    snprintf(path, sizeof(path), "/api/v1/slots/%s/load", slot);
    snprintf(body, sizeof(body), "{\"image\":\"%s\"}", esc);
    if (watch) SetCursor(*watch);
    if (!http_request(&gPrefs, "POST", path, "application/json", body, (long)strlen(body),
                      &status, gFileBuf, FILE_BUF, &rlen, errbuf, sizeof(errbuf))) {
        InitCursor();
        snprintf(res, (size_t)ressz, "ERR %s", errbuf);
        return false;
    }
    InitCursor();
    if (status >= 200 && status < 300) {
        snprintf(res, (size_t)ressz, "OK loaded %s into %s", image, slot);
        return true;
    }
    snprintf(res, (size_t)ressz, "ERR HTTP %d loading %s", status, slot);
    return false;
}

static Boolean http_eject_slot(const char *slot, char *res, short ressz) {
    char path[96];
    char errbuf[160];
    int status = 0;
    long rlen = 0;
    CursHandle watch = GetCursor(watchCursor);

    snprintf(path, sizeof(path), "/api/v1/slots/%s/eject", slot);
    if (watch) SetCursor(*watch);
    if (!http_request(&gPrefs, "POST", path, NULL, NULL, 0,
                      &status, gFileBuf, FILE_BUF, &rlen, errbuf, sizeof(errbuf))) {
        InitCursor();
        snprintf(res, (size_t)ressz, "ERR %s", errbuf);
        return false;
    }
    InitCursor();
    if (status >= 200 && status < 300) {
        snprintf(res, (size_t)ressz, "OK ejected %s", slot);
        return true;
    }
    snprintf(res, (size_t)ressz, "ERR HTTP %d ejecting %s", status, slot);
    return false;
}

static void do_load(void) {
    short sr = selected_row(gSlotList), lr = selected_row(gLibList);
    char cmd[220], res[200];
    if (sr < 0 || sr >= gSlotCount) { set_message("Select a slot first."); return; }
    if (lr < 0 || lr >= gLibCount) { set_message("Select a library image first."); return; }
    if (gUsingHTTP) {
        http_load_slot(gSlots[sr].name, gLib[lr].path, res, sizeof(res));
    } else {
        snprintf(cmd, sizeof(cmd), "LOAD %s %s", gSlots[sr].name, gLib[lr].path);
        send_share_command(cmd, res, sizeof(res));
    }
    refresh_all();
    set_message(res);
}

static void do_eject(void) {
    short sr = selected_row(gSlotList);
    char cmd[80], res[200];
    if (sr < 0 || sr >= gSlotCount) { set_message("Select a slot first."); return; }
    if (gUsingHTTP) {
        http_eject_slot(gSlots[sr].name, res, sizeof(res));
    } else {
        snprintf(cmd, sizeof(cmd), "EJECT %s", gSlots[sr].name);
        send_share_command(cmd, res, sizeof(res));
    }
    refresh_all();
    set_message(res);
}

/* ------------------------------------------------------------------ */
/* Multi-disc Next Disc matching                                       */
/* ------------------------------------------------------------------ */

static const char *base_name(const char *path) {
    const char *s = strrchr(path, '/');
    const char *b = strrchr(path, '\\');
    if (b && (!s || b > s)) s = b;
    return s ? s + 1 : path;
}

static Boolean is_sep(char c) {
    return c == ' ' || c == '_' || c == '-' || c == '.' || c == '(' || c == '[';
}

static Boolean parse_disc_set(const char *path, char *base, short basesz, short *num) {
    const char *fn = base_name(path);
    const char *dot = strrchr(fn, '.');
    size_t len = dot ? (size_t)(dot - fn) : strlen(fn);
    char work[128];
    const char *words[3] = { "disc", "disk", "cd" };
    short wi;
    size_t pos;

    if (len >= sizeof(work)) len = sizeof(work) - 1;
    memcpy(work, fn, len);
    work[len] = '\0';

    for (pos = len; pos > 0; pos--) {
        for (wi = 0; wi < 3; wi++) {
            size_t wl = strlen(words[wi]);
            const char *p, *q;
            short n = 0;
            if (pos < wl) continue;
            p = work + pos - wl;
            if (!ci_prefix(p, words[wi])) continue;
            if (p > work && !is_sep(p[-1])) continue;
            q = p + wl;
            while (*q == ' ' || *q == '_' || *q == '-') q++;
            if (*q < '0' || *q > '9') continue;
            while (*q >= '0' && *q <= '9') { n = (short)(n * 10 + (*q - '0')); q++; }
            if (ci_prefix(q, "of")) {
                q += 2;
                while (*q >= '0' && *q <= '9') q++;
            }
            while (*q == ')' || *q == ']' || *q == ' ') q++;
            if (*q != '\0') continue;
            {
                const char *be = p;
                size_t bl;
                while (be > work && is_sep(be[-1])) be--;
                bl = (size_t)(be - work);
                if (bl >= (size_t)basesz) bl = (size_t)(basesz - 1);
                memcpy(base, work, bl);
                base[bl] = '\0';
                *num = n;
                return bl > 0 && n > 0;
            }
        }
    }
    return false;
}

static const LibItem *next_disc(const char *current) {
    char base[128], obase[128];
    short cur = 0, onum = 0, i;
    const LibItem *higher = NULL, *lowest = NULL;
    short higherNum = 32767, lowestNum = 32767;
    if (!parse_disc_set(current, base, sizeof(base), &cur)) return NULL;
    for (i = 0; i < gLibCount; i++) {
        if (!parse_disc_set(gLib[i].path, obase, sizeof(obase), &onum)) continue;
        if (!ci_equal(base, obase)) continue;
        if (onum > cur && onum < higherNum) { higherNum = onum; higher = &gLib[i]; }
        if (onum < lowestNum) { lowestNum = onum; lowest = &gLib[i]; }
    }
    if (higher) return higher;
    if (lowest && lowestNum != cur) return lowest;
    return NULL;
}

static void do_next(void) {
    short sr = selected_row(gSlotList);
    const LibItem *nxt;
    char cmd[220], res[200];
    if (sr < 0 || sr >= gSlotCount) { set_message("Select a slot first."); return; }
    if (slot_is_empty(&gSlots[sr])) { set_message("The selected slot is empty."); return; }
    nxt = next_disc(gSlots[sr].image);
    if (!nxt) { set_message("No next disc found for this image."); return; }
    if (gUsingHTTP) {
        http_load_slot(gSlots[sr].name, nxt->path, res, sizeof(res));
    } else {
        snprintf(cmd, sizeof(cmd), "LOAD %s %s", gSlots[sr].name, nxt->path);
        send_share_command(cmd, res, sizeof(res));
    }
    refresh_all();
    set_message(res);
}

/* ------------------------------------------------------------------ */
/* Startup Classic Mac Extensions Check + HTTP Extension Download      */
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

static void show_message_alert(const char *msg);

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
            "1. Click Download Missing... (when connected over HTTP), or copy it from <server>/clients/.\r"
            "2. Drop the extension into System Folder:Extensions:.\r"
            "3. Restart this Mac.\r"
            "If you only open LanDisc slot shares in the Finder, the server already unpacks each disc.");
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

static void download_missing_extensions(void) {
    short i, ok_count = 0, miss_count = 0;
    char msg[240];

    if (!use_http()) {
        show_message_alert("Configure a LanDisc HTTP server in File -> Server... first, or copy extensions from <server>/clients/.");
        return;
    }

    for (i = 0; i < EXT_COUNT; i++) {
        StandardFileReply reply;
        Str255 prompt, defName;
        char enc[128], path[160], errbuf[160];
        int status = 0;
        long bytes = 0;
        CursHandle watch;

        if (gExtensions[i].found) continue;
        miss_count++;

        c2p("Save missing extension:", prompt);
        c2p(gExtensions[i].name, defName);
        StandardPutFile(prompt, defName, &reply);
        if (!reply.sfGood) continue;

        http_url_encode(gExtensions[i].name, enc, sizeof(enc));
        snprintf(path, sizeof(path), "/clients/%s", enc);

        watch = GetCursor(watchCursor);
        if (watch) SetCursor(*watch);
        if (http_download_to_file(&gPrefs, path, reply.sfFile.vRefNum, reply.sfFile.parID,
                                  reply.sfFile.name, &status, &bytes, errbuf, sizeof(errbuf))) {
            InitCursor();
            ok_count++;
        } else {
            InitCursor();
            snprintf(msg, sizeof(msg), "Could not download %s: %s", gExtensions[i].name, errbuf);
            show_message_alert(msg);
        }
    }

    if (miss_count == 0) {
        show_message_alert("All 7 optical extensions are already installed.");
    } else if (ok_count > 0) {
        snprintf(msg, sizeof(msg),
                 "Downloaded %d extension(s). Drag them into System Folder:Extensions: and restart this Mac.",
                 (int)ok_count);
        show_message_alert(msg);
    }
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
        if (item == kExtDownload) {
            download_missing_extensions();
            build_extensions_report(text, sizeof(text));
            SetPort(dlg);
            EraseRect(&box);
        }
    } while (item != kExtOK);
    DisposeDialog(dlg);
    if (gWin) SetPort(gWin);
}

/* ------------------------------------------------------------------ */
/* Server Settings dialog (OT / MacTCP / _LANDISC fallback)            */
/* ------------------------------------------------------------------ */

static void set_dialog_text(DialogPtr dlg, short item, const char *s) {
    short kind;
    Handle h;
    Rect box;
    Str255 p;
    GetDialogItem(dlg, item, &kind, &h, &box);
    c2p(s, p);
    SetDialogItemText(h, p);
}

static void get_dialog_text(DialogPtr dlg, short item, char *out, short outsz) {
    short kind;
    Handle h;
    Rect box;
    Str255 p;
    GetDialogItem(dlg, item, &kind, &h, &box);
    GetDialogItemText(h, p);
    p2c(p, out, outsz);
    trim_right(out);
}

static void show_server_dialog(void) {
    DialogPtr dlg;
    short item, kind;
    Handle h;
    Rect box;
    char portStr[16], infoStr[160];
    Str255 infoP;
    Boolean shareOnly = (gPrefs.mode == kNetModeShareOnly);

    snprintf(infoStr, sizeof(infoStr), "Detected TCP/IP stack: %s. Leave Host blank for _LANDISC share only.",
             net_stack_name(net_active_stack()));
    c2p(infoStr, infoP);
    ParamText(infoP, NULL, NULL, NULL);

    dlg = GetNewDialog(kDlogServer, NULL, (WindowPtr)-1L);
    if (!dlg) return;

    set_dialog_text(dlg, kSrvHost, gPrefs.host);
    snprintf(portStr, sizeof(portStr), "%u", (unsigned)(gPrefs.port ? gPrefs.port : 8080));
    set_dialog_text(dlg, kSrvPort, portStr);
    set_dialog_text(dlg, kSrvPass, gPrefs.pass);

    GetDialogItem(dlg, kSrvShareOnly, &kind, &h, &box);
    SetControlValue((ControlHandle)h, shareOnly ? 1 : 0);

    SetPort(dlg);
    ShowWindow(dlg);
    SelectDialogItemText(dlg, kSrvHost, 0, 32767);

    for (;;) {
        ModalDialog(NULL, &item);
        if (item == kSrvShareOnly) {
            shareOnly = !shareOnly;
            GetDialogItem(dlg, kSrvShareOnly, &kind, &h, &box);
            SetControlValue((ControlHandle)h, shareOnly ? 1 : 0);
        } else if (item == kSrvSave) {
            long pv;
            get_dialog_text(dlg, kSrvHost, gPrefs.host, sizeof(gPrefs.host));
            get_dialog_text(dlg, kSrvPort, portStr, sizeof(portStr));
            pv = atol(portStr);
            gPrefs.port = (pv > 0 && pv <= 65535L) ? (unsigned short)pv : 8080;
            get_dialog_text(dlg, kSrvPass, gPrefs.pass, sizeof(gPrefs.pass));
            gPrefs.mode = shareOnly ? kNetModeShareOnly : kNetModeAuto;
            prefs_save(&gPrefs);
            DisposeDialog(dlg);
            if (gWin) SetPort(gWin);

            if (use_http()) {
                int status = 0;
                long rlen = 0;
                char errbuf[160], ver[48], msg[220];
                CursHandle watch = GetCursor(watchCursor);
                if (watch) SetCursor(*watch);
                if (http_request(&gPrefs, "GET", "/api/v1/status", NULL, NULL, 0,
                                 &status, gFileBuf, FILE_BUF, &rlen, errbuf, sizeof(errbuf)) &&
                    status >= 200 && status < 300) {
                    InitCursor();
                    ver[0] = '\0';
                    json_get_string(gFileBuf, gFileBuf + rlen, "version", ver, sizeof(ver));
                    snprintf(msg, sizeof(msg), "Connected to LanDisc %s via %s.",
                             ver[0] ? ver : "(ok)", net_stack_name(net_active_stack()));
                    show_message_alert(msg);
                } else {
                    InitCursor();
                    snprintf(msg, sizeof(msg), "HTTP test failed (status %d): %s",
                             status, errbuf[0] ? errbuf : "check host and port");
                    show_message_alert(msg);
                }
            }
            refresh_all();
            return;
        } else if (item == kSrvCancel) {
            DisposeDialog(dlg);
            if (gWin) SetPort(gWin);
            return;
        }
    }
}

/* ------------------------------------------------------------------ */
/* Choose _LANDISC Share dialog                                        */
/* ------------------------------------------------------------------ */

static ListHandle gVolPickList = NULL;

static pascal Boolean dialog_keys(DialogPtr dlg, EventRecord *ev, short *item) {
    if (ev->what == keyDown) {
        char c = (char)(ev->message & charCodeMask);
        if (c == '\r' || c == 3) { *item = 1; return true; }
        if (c == 27 || ((ev->modifiers & cmdKey) && c == '.')) { *item = 2; return true; }
    } else if (ev->what == mouseDown && gVolPickList) {
        Point pt = ev->where;
        Rect r = (**gVolPickList).rView;
        r.right += 16;
        SetPort(dlg);
        GlobalToLocal(&pt);
        if (PtInRect(pt, &r)) {
            if (LClick(pt, ev->modifiers, gVolPickList)) *item = kVolOK;
            else *item = kVolList;
            return true;
        }
    } else if (ev->what == updateEvt && (DialogPtr)ev->message == dlg && gVolPickList) {
        LUpdate(dlg->visRgn, gVolPickList);
    }
    return false;
}

static void choose_volume(void) {
    DialogPtr dlg;
    short item, kind, i;
    Handle h;
    Rect box, dataBounds;
    Point cell, cellSize;
    VolumeList vl;
    Boolean showAll = false;
    ModalFilterUPP flt = NewModalFilterProc(dialog_keys);

    dlg = GetNewDialog(kDlogVolume, NULL, (WindowPtr)-1L);
    if (!dlg) { DisposeRoutineDescriptor(flt); return; }
    GetDialogItem(dlg, kVolList, &kind, &h, &box);
    SetPort(dlg);
    box.right -= 16;
    SetRect(&dataBounds, 0, 0, 1, 0);
    SetPt(&cellSize, 0, 0);
    gVolPickList = LNew(&box, &dataBounds, cellSize, 0, dlg, true, false, false, true);
    ShowWindow(dlg);

    for (;;) {
        list_volumes(&vl, !showAll);
        LDelRow(0, 0, gVolPickList);
        for (i = 0; i < vl.count; i++) {
            char nm[64];
            p2c(vl.names[i], nm, sizeof(nm));
            SetPt(&cell, 0, i);
            LAddRow(1, i, gVolPickList);
            LSetCell(nm, (short)strlen(nm), cell, gVolPickList);
        }
        if (vl.count > 0) { SetPt(&cell, 0, 0); LSetSelect(true, cell, gVolPickList); }
        {
            Rect frame = box;
            InsetRect(&frame, -1, -1);
            FrameRect(&frame);
        }
        LUpdate(dlg->visRgn, gVolPickList);

        do {
            ModalDialog(flt, &item);
        } while (item == kVolList);

        if (item == kVolAll) {
            showAll = !showAll;
            GetDialogItem(dlg, kVolAll, &kind, &h, &box);
            SetControlValue((ControlHandle)h, showAll ? 1 : 0);
            GetDialogItem(dlg, kVolList, &kind, &h, &box);
            box.right -= 16;
            continue;
        }
        if (item == kVolOK) {
            short row = selected_row(gVolPickList);
            if (row >= 0 && row < vl.count) {
                set_share(vl.vrefs[row], vl.names[row]);
                gPrefs.mode = kNetModeShareOnly;
                refresh_all();
            }
        }
        break;
    }

    LDispose(gVolPickList);
    gVolPickList = NULL;
    DisposeDialog(dlg);
    DisposeRoutineDescriptor(flt);
    if (gWin) SetPort(gWin);
}

/* ------------------------------------------------------------------ */
/* App Launcher + Detect Game Folder                                   */
/* ------------------------------------------------------------------ */

static void do_launcher(void) {
    short sr = selected_row(gSlotList), lr = selected_row(gLibList);
    DialogPtr dlg;
    short item, kind;
    Handle h;
    Rect box;
    char text[520], cmd[220], res[200];
    long catalogCount = 0;

    if (sr < 0 || sr >= gSlotCount) { set_message("Select a slot first."); return; }
    if (lr < 0 || lr >= gLibCount) { set_message("Select a library image first."); return; }

    if (gUsingHTTP) {
        int status = 0;
        long rlen = 0;
        char errbuf[96];
        if (http_request(&gPrefs, "GET", "/api/v1/apps/catalog?os=mac", NULL, NULL, 0,
                         &status, gFileBuf, FILE_BUF, &rlen, errbuf, sizeof(errbuf)) &&
            status >= 200 && status < 300) {
            json_get_int(gFileBuf, gFileBuf + rlen, "count", &catalogCount);
        }
    }

    dlg = GetNewDialog(kDlogLauncher, NULL, (WindowPtr)-1L);
    if (!dlg) return;
    GetDialogItem(dlg, kLaunchText, &kind, &h, &box);
    snprintf(text, sizeof(text),
             "Slot: %s\rImage: %s\r\r"
             "Load & Launch mounts this disc on LanDisc, then lets you pick a Classic Mac "
             "application to launch.%s",
             gSlots[sr].name, gLib[lr].path,
             (catalogCount > 0) ? "\r(HTTP App Catalog active for Mac titles.)" : "");
    SetPort(dlg);
    ShowWindow(dlg);
    do {
        draw_report(text, &box);
        ModalDialog(NULL, &item);
    } while (item != kLaunchRun && item != kLaunchOnly && item != kLaunchCancel);
    DisposeDialog(dlg);
    if (gWin) SetPort(gWin);
    if (item == kLaunchCancel) return;

    {
        Boolean ok;
        if (gUsingHTTP) {
            char escImg[200], escSlot[64], body[320], errbuf[160];
            int status = 0;
            long rlen = 0;
            json_escape(gLib[lr].path, escImg, sizeof(escImg));
            json_escape(gSlots[sr].name, escSlot, sizeof(escSlot));
            snprintf(body, sizeof(body), "{\"slot\":\"%s\",\"image\":\"%s\",\"os\":\"mac\"}",
                     escSlot, escImg);
            ok = http_request(&gPrefs, "POST", "/api/v1/apps/launch", "application/json",
                              body, (long)strlen(body), &status, gFileBuf, FILE_BUF, &rlen,
                              errbuf, sizeof(errbuf)) && status >= 200 && status < 300;
            if (ok) snprintf(res, sizeof(res), "OK loaded %s into %s", gLib[lr].path, gSlots[sr].name);
            else snprintf(res, sizeof(res), "ERR launch API failed (%d): %s", status, errbuf);
        } else {
            snprintf(cmd, sizeof(cmd), "LOAD %s %s", gSlots[sr].name, gLib[lr].path);
            ok = send_share_command(cmd, res, sizeof(res));
        }
        refresh_all();
        set_message(res);
        if (!ok || item == kLaunchOnly) return;
    }

    {
        SFTypeList types;
        StandardFileReply reply;
        LaunchParamBlockRec lp;
        OSErr err;
        types[0] = 'APPL';
        StandardGetFile(NULL, 1, types, &reply);
        if (!reply.sfGood) return;
        memset(&lp, 0, sizeof(lp));
        lp.launchBlockID = extendedBlock;
        lp.launchEPBLength = extendedBlockLen;
        lp.launchControlFlags = launchContinue | launchNoFileFlags;
        lp.launchAppSpec = &reply.sfFile;
        err = LaunchApplication(&lp);
        if (err != noErr) {
            snprintf(res, sizeof(res), "Could not launch application (%d).", (int)err);
            set_message(res);
        }
    }
}

static void get_folder_name(short vref, long dirID, char *out, short outsz) {
    CInfoPBRec pb;
    Str255 nm;
    out[0] = '\0';
    nm[0] = 0;
    memset(&pb, 0, sizeof(pb));
    pb.dirInfo.ioNamePtr = nm;
    pb.dirInfo.ioVRefNum = vref;
    pb.dirInfo.ioDrDirID = dirID;
    pb.dirInfo.ioFDirIndex = -1;
    if (PBGetCatInfoSync(&pb) == noErr) p2c(nm, out, outsz);
}

static void do_detect_folder(void) {
    SFTypeList types;
    StandardFileReply reply;
    char appName[64], folderName[64], escApp[128], escFolder[128];
    char body[2048], errbuf[160], msg[384];
    char reqDisc[24], title[96], suggested[128];
    int status = 0;
    long rlen = 0;
    size_t pos;
    short idx, fcount = 0;
    CursHandle watch;

    if (!use_http()) {
        show_message_alert("Detect Game Folder requires HTTP mode. Configure a server in File -> Server...");
        return;
    }

    types[0] = 'APPL';
    StandardGetFile(NULL, -1, types, &reply);
    if (!reply.sfGood) return;

    p2c(reply.sfFile.name, appName, sizeof(appName));
    get_folder_name(reply.sfFile.vRefNum, reply.sfFile.parID, folderName, sizeof(folderName));
    json_escape(appName, escApp, sizeof(escApp));
    json_escape(folderName, escFolder, sizeof(escFolder));

    pos = (size_t)snprintf(body, sizeof(body),
                           "{\"os\":\"mac\",\"items\":[{\"name\":\"%s\",\"exe\":\"%s\",\"folder\":\"%s\",\"files\":[",
                           escApp, escApp, escFolder);

    for (idx = 1; fcount < 24 && pos + 80 < sizeof(body); idx++) {
        CInfoPBRec pb;
        Str255 nm;
        char fn[64], escFn[128];
        nm[0] = 0;
        memset(&pb, 0, sizeof(pb));
        pb.hFileInfo.ioNamePtr = nm;
        pb.hFileInfo.ioVRefNum = reply.sfFile.vRefNum;
        pb.hFileInfo.ioDirID = reply.sfFile.parID;
        pb.hFileInfo.ioFDirIndex = idx;
        if (PBGetCatInfoSync(&pb) != noErr) break;
        p2c(nm, fn, sizeof(fn));
        json_escape(fn, escFn, sizeof(escFn));
        pos += (size_t)snprintf(body + pos, sizeof(body) - pos, "%s\"%s\"",
                                fcount ? "," : "", escFn);
        fcount++;
    }
    snprintf(body + pos, sizeof(body) - pos, "]}]}");

    watch = GetCursor(watchCursor);
    if (watch) SetCursor(*watch);
    if (!http_request(&gPrefs, "POST", "/api/v1/apps/detect", "application/json",
                      body, (long)strlen(body), &status, gFileBuf, FILE_BUF, &rlen,
                      errbuf, sizeof(errbuf))) {
        InitCursor();
        snprintf(msg, sizeof(msg), "Detect failed: %s", errbuf);
        show_message_alert(msg);
        return;
    }
    InitCursor();
    if (status < 200 || status >= 300) {
        snprintf(msg, sizeof(msg), "Detect returned HTTP %d.", status);
        show_message_alert(msg);
        return;
    }

    reqDisc[0] = '\0';
    title[0] = '\0';
    suggested[0] = '\0';
    {
        const char *resStart = strstr(gFileBuf, "\"results\"");
        const char *os, *oe;
        if (resStart && json_next_object(resStart, gFileBuf + rlen, &os, &oe)) {
            json_get_string(os, oe, "requires_disc", reqDisc, sizeof(reqDisc));
            json_get_string(os, oe, "title", title, sizeof(title));
            json_get_string(os, oe, "suggested_image", suggested, sizeof(suggested));
        }
    }

    if (suggested[0]) {
        short i;
        for (i = 0; i < gLibCount; i++) {
            if (ci_equal(gLib[i].path, suggested)) {
                select_row(gLibList, i);
                break;
            }
        }
        snprintf(msg, sizeof(msg), "%s: requires disc = %s. Suggested disc: %s (selected in Library).",
                 title[0] ? title : appName, reqDisc[0] ? reqDisc : "unknown", suggested);
    } else {
        snprintf(msg, sizeof(msg), "%s: requires disc = %s. No matching disc found in library.",
                 title[0] ? title : appName, reqDisc[0] ? reqDisc : "unknown");
    }
    set_message(msg);
    show_message_alert(msg);
}

/* ------------------------------------------------------------------ */
/* Main window                                                         */
/* ------------------------------------------------------------------ */

static ListHandle make_list(const Rect *bounds) {
    Rect view = *bounds, dataBounds;
    Point cellSize;
    ListHandle lh;
    view.right -= 16;
    SetRect(&dataBounds, 0, 0, 1, 0);
    SetPt(&cellSize, 0, 0);
    lh = LNew(&view, &dataBounds, cellSize, 0, gWin, true, false, false, true);
    if (lh) (**lh).selFlags = lOnlyOne;
    return lh;
}

static void draw_label(short x, short y, const char *s) {
    Str255 p;
    MoveTo(x, y);
    c2p(s, p);
    DrawString(p);
}

static void draw_window(void) {
    Rect r;
    SetPort(gWin);
    EraseRect(&gWin->portRect);
    TextFont(kFontIDGeneva);
    TextSize(9);
    draw_label(12, 16, "Slots");
    draw_label(12, 108, "Library");

    if (gSlotList) { r = (**gSlotList).rView; InsetRect(&r, -1, -1); FrameRect(&r); LUpdate(gWin->visRgn, gSlotList); }
    if (gLibList)  { r = (**gLibList).rView;  InsetRect(&r, -1, -1); FrameRect(&r); LUpdate(gWin->visRgn, gLibList);  }

    DrawControls(gWin);
    MoveTo(0, 250); LineTo(568, 250);
    draw_label(10, 266, gMessage);
}

static void create_window(void) {
    Rect slotBox, libBox;
    static const char *titles[kBtnCount] = {
        "Load", "Next Disc", "Eject", "Refresh", "App Launcher...", "Extensions...", "Server..."
    };
    static const Rect rects[kBtnCount] = {
        { 222,  12, 242,  68 },
        { 222,  74, 242, 150 },
        { 222, 156, 242, 212 },
        { 222, 218, 242, 282 },
        { 222, 288, 242, 392 },
        { 222, 398, 242, 488 },
        { 222, 494, 242, 558 }
    };
    short i;

    gWin = GetNewWindow(kWinMain, NULL, (WindowPtr)-1L);
    SetPort(gWin);
    TextFont(kFontIDGeneva);
    TextSize(9);
    SetRect(&slotBox, 12, 22, 556, 94);
    SetRect(&libBox,  12, 114, 556, 214);
    gSlotList = make_list(&slotBox);
    gLibList  = make_list(&libBox);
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
        if (item == kFileServer) show_server_dialog();
        else if (item == kFileChoose) choose_volume();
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
        else if (item == kAppsDetect) do_detect_folder();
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
    case kBtnServer: show_server_dialog(); break;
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
    case inDrag:
        DragWindow(win, ev->where, &qd.screenBits.bounds);
        break;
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
        if (FindControl(pt, win, &ctl) != 0) {
            if (TrackControl(ctl, pt, NULL) != 0) {
                for (i = 0; i < kBtnCount; i++) if (gButtons[i] == ctl) handle_button(i);
            }
            break;
        }
        if (gSlotList) {
            Rect r = (**gSlotList).rView; r.right += 16;
            if (PtInRect(pt, &r)) { LClick(pt, ev->modifiers, gSlotList); break; }
        }
        if (gLibList) {
            Rect r = (**gLibList).rView; r.right += 16;
            if (PtInRect(pt, &r)) {
                Boolean dbl = LClick(pt, ev->modifiers, gLibList);
                if (dbl) do_load();
            }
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

    prefs_load(&gPrefs);
    net_init();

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

    net_shutdown();
    if (gFileBuf) DisposePtr(gFileBuf);
    return 0;
}
