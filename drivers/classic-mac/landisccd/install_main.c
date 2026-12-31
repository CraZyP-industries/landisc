/*
 * install_main.c - LanDiscCD driver installer / loader for Classic Mac OS
 * MIT License - CraZyP Productions
 *
 * Loads the flat 68k DRVR resource 'DRVR' (128), applies the link-time
 * absolute relocations listed in 'LCRL' (128) for the address the driver
 * was loaded at, installs it in a free unit table entry (_DrvrInstall),
 * opens it, and sends LDCD_CS_SET_CONFIG with the server, port and slot
 * from the 'LDCF' (128) configuration resource.
 *
 * The installer runs without a dialog, writes "LanDiscCD Log" to the
 * startup volume and quits. The driver remains installed until restart.
 */

#include "cd_core.h"

#include <Devices.h>
#include <Errors.h>
#include <Files.h>
#include <Fonts.h>
#include <Memory.h>
#include <Resources.h>
#include <Quickdraw.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

typedef struct {
    uint32_t server_ip_be;
    uint16_t server_port;
    char     slot_name[LDCD_SLOT_MAX];
} LanDiscCDConfig;

typedef struct {
    uint8_t  mounted;
    uint8_t  net_stack;
    uint16_t drv_num;
    uint32_t cd_sectors;
    uint32_t generation;
    uint32_t server_ip_be;
    uint16_t server_port;
    char     slot_name[LDCD_SLOT_MAX];
} LanDiscCDStatus;

static char gLog[2048];

static void write_log(void);

static void logline(const char *s) {
    size_t n = strlen(gLog);
    if (n + strlen(s) + 2 < sizeof(gLog)) {
        strcpy(gLog + n, s);
        strcat(gLog, "\r");
    }
    /* Rewrite and close the log before the next step so a crash leaves the last completed step. */
    write_log();
}

static uint32_t rd32(const uint8_t *p) {
    return ((uint32_t)p[0] << 24) | ((uint32_t)p[1] << 16) | ((uint32_t)p[2] << 8) | (uint32_t)p[3];
}

static void wr32(uint8_t *p, uint32_t v) {
    p[0] = (uint8_t)(v >> 24);
    p[1] = (uint8_t)(v >> 16);
    p[2] = (uint8_t)(v >> 8);
    p[3] = (uint8_t)v;
}

/* _DrvrInstall (0xA03D): A0 = driver pointer, D0 = refNum. Result in D0. */
static OSErr drvr_install(Ptr drvr, short refnum) {
    register Ptr a0 __asm__("a0") = drvr;
    register long d0 __asm__("d0") = refnum;
    __asm__ volatile (".short 0xA03D" : "+d"(d0), "+a"(a0) : : "memory");
    return (OSErr)d0;
}

static short find_free_unit(void) {
    DCtlHandle *table = (DCtlHandle *)LMGetUTableBase();
    short count = LMGetUnitNtryCnt();
    short unit;
    /* Units 48 and up are the usual range for RAM-installed drivers. */
    for (unit = 48; unit < count; unit++) {
        if (table[unit] == NULL) return unit;
    }
    for (unit = count - 1; unit >= 12; unit--) {
        if (table[unit] == NULL) return unit;
    }
    return -1;
}

static Ptr gDriver = NULL;

static OSErr install_driver(void) {
    static const unsigned char kName[] = "\x0a.LanDiscCD";
    short ref = 0;
    Handle drvr, reloc;
    Size size;
    uint8_t *rl;
    uint32_t count, i, base;
    short unit;
    OSErr err;
    char msg[120];

    logline("before OpenDriver check");
    err = OpenDriver((ConstStringPtr)kName, &ref);
    if (err == noErr) {
        logline("driver already installed");
        return noErr;
    }

    logline("before GetResource DRVR");
    drvr = GetResource('DRVR', 128);
    reloc = GetResource('LCRL', 128);
    if (!drvr || !reloc) {
        logline("DRVR or LCRL resource missing");
        return resNotFound;
    }
    size = GetHandleSize(drvr);
    logline("before NewPtrSys");
    gDriver = NewPtrSys(size);
    if (!gDriver) return memFullErr;
    HLock(drvr);
    HLock(reloc);
    memcpy(gDriver, *drvr, size);

    rl = (uint8_t *)*reloc;
    if (GetHandleSize(reloc) < 8 || memcmp(rl, "LDCR", 4) != 0) {
        logline("bad LCRL resource");
        return -1;
    }
    count = rd32(rl + 4);
    if (count > ((uint32_t)GetHandleSize(reloc) - 8) / 4) {
        logline("truncated LCRL resource");
        return -1;
    }
    base = (uint32_t)gDriver;
    for (i = 0; i < count; i++) {
        uint32_t off = rd32(rl + 8 + 4 * i);
        if (off + 4 > (uint32_t)size) {
            logline("relocation out of range");
            return -1;
        }
        wr32((uint8_t *)gDriver + off, rd32((uint8_t *)gDriver + off) + base);
    }
    snprintf(msg, sizeof(msg), "driver loaded at %08lX, %lu relocations, %ld bytes",
             (unsigned long)base, (unsigned long)count, (long)size);
    logline(msg);

    unit = find_free_unit();
    if (unit < 0) {
        logline("no free unit table entry");
        return -1;
    }
    logline("before DrvrInstall");
    err = drvr_install(gDriver, (short)(-(unit + 1)));
    snprintf(msg, sizeof(msg), "DrvrInstall unit %d -> %d", (int)unit, (int)err);
    logline(msg);
    if (err != noErr) return err;

    logline("before OpenDriver .LanDiscCD");
    ref = 0;
    err = OpenDriver((ConstStringPtr)kName, &ref);
    snprintf(msg, sizeof(msg), "OpenDriver .LanDiscCD -> %d, refnum %d", (int)err, (int)ref);
    logline(msg);
    if (err != noErr) {
        DCtlHandle *table = (DCtlHandle *)LMGetUTableBase();
        DCtlPtr dce = table[unit] ? *table[unit] : NULL;
        if (dce && dce->dCtlDriver == NULL && gDriver) {
            uint16_t flags = (uint16_t)(((uint16_t)(uint8_t)gDriver[0] << 8) | (uint8_t)gDriver[1]);
            dce->dCtlDriver = (umacdriverptr)gDriver;
            /* Bit 6 set means dCtlDriver is a handle. Keep it clear for a pointer. */
            dce->dCtlFlags = (short)(flags & ~0x0040);
            dce->dCtlRefNum = (short)(-(unit + 1));
            snprintf(msg, sizeof(msg), "patched dce unit %d flags %04X driver %08lX",
                     (int)unit, (unsigned)(uint16_t)dce->dCtlFlags, (unsigned long)dce->dCtlDriver);
            logline(msg);
            ref = 0;
            err = OpenDriver((ConstStringPtr)kName, &ref);
            snprintf(msg, sizeof(msg), "OpenDriver after patch -> %d, refnum %d", (int)err, (int)ref);
            logline(msg);
        }
    }
    return err;
}

static OSErr configure_driver(void) {
    static const unsigned char kName[] = "\x0a.LanDiscCD";
    short ref = 0;
    Handle cfgh;
    LanDiscCDConfig cfg;
    LanDiscCDStatus st;
    CntrlParam pb;
    OSErr err;
    char msg[160];
    uint8_t *p;

    err = OpenDriver((ConstStringPtr)kName, &ref);
    if (err != noErr) return err;

    cfgh = GetResource('LDCF', 128);
    if (!cfgh || GetHandleSize(cfgh) < 7) {
        logline("LDCF config resource missing");
        return resNotFound;
    }
    HLock(cfgh);
    p = (uint8_t *)*cfgh;
    memset(&cfg, 0, sizeof(cfg));
    cfg.server_ip_be = rd32(p);
    cfg.server_port = (uint16_t)(((uint16_t)p[4] << 8) | p[5]);
    {
        size_t n = p[6];
        if (n == 0 || n + 7 > (size_t)GetHandleSize(cfgh)) {
            logline("bad LDCF slot name");
            return -1;
        }
        if (n >= LDCD_SLOT_MAX) n = LDCD_SLOT_MAX - 1;
        memcpy(cfg.slot_name, p + 7, n);
        cfg.slot_name[n] = '\0';
    }
    snprintf(msg, sizeof(msg), "config server %u.%u.%u.%u port %u slot %s",
             (unsigned)p[0], (unsigned)p[1], (unsigned)p[2], (unsigned)p[3],
             (unsigned)cfg.server_port, cfg.slot_name);
    logline(msg);

    memset(&pb, 0, sizeof(pb));
    pb.ioCRefNum = ref;
    pb.csCode = LDCD_CS_SET_CONFIG;
    {
        LanDiscCDConfig *cp = &cfg;
        memcpy(&pb.csParam[0], &cp, sizeof(cp));
    }
    logline("before SetConfig");
    err = PBControlSync((ParmBlkPtr)&pb);
    snprintf(msg, sizeof(msg), "SetConfig -> %d", (int)err);
    logline(msg);

    memset(&st, 0, sizeof(st));
    memset(&pb, 0, sizeof(pb));
    pb.ioCRefNum = ref;
    pb.csCode = LDCD_CS_GET_STATUS;
    {
        LanDiscCDStatus *sp = &st;
        memcpy(&pb.csParam[0], &sp, sizeof(sp));
    }
    {
        OSErr serr = PBControlSync((ParmBlkPtr)&pb);
        snprintf(msg, sizeof(msg), "GetStatus -> %d mounted=%d stack=%d drv=%d sectors=%lu gen=%lu",
                 (int)serr, (int)st.mounted, (int)st.net_stack, (int)st.drv_num,
                 (unsigned long)st.cd_sectors, (unsigned long)st.generation);
        logline(msg);
    }
    return err;
}

static void write_log(void) {
    short vref = 0;
    long dirID = 0;
    FSSpec spec;
    short ref;
    long count;
    Str255 name = "\x0dLanDiscCD Log";
    dirID = 2; /* root directory of the default (startup) volume */
    (void)FSMakeFSSpec(vref, dirID, name, &spec);
    (void)FSpDelete(&spec);
    if (FSpCreate(&spec, 'ttxt', 'TEXT', smSystemScript) != noErr) return;
    if (FSpOpenDF(&spec, fsWrPerm, &ref) != noErr) return;
    count = (long)strlen(gLog);
    (void)FSWrite(ref, &count, gLog);
    FSClose(ref);
}

int main(void) {
    OSErr err;
    InitGraf(&qd.thePort);
    InitFonts();
    InitWindows();
    InitCursor();

    logline("installer started");
    err = install_driver();
    if (err == noErr) {
        (void)configure_driver();
    }
    write_log();
    return 0;
}
