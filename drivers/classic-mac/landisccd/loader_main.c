/*
 * loader_main.c - Classic Mac OS LanDiscCD Driver Loader & Control Utility
 * MIT License - CraZyP Productions
 *
 * Installs and configures the .LanDiscCD Device Manager driver (DRVR) on
 * System 7.0 through Mac OS 9.2.2 (68k and PowerPC).
 */

#include "cd_core.h"

#include <Devices.h>
#include <Dialogs.h>
#include <Errors.h>
#include <Events.h>
#include <Files.h>
#include <Fonts.h>
#include <Memory.h>
#include <Menus.h>
#include <Quickdraw.h>
#include <Resources.h>
#include <TextEdit.h>
#include <Windows.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define kConfigDialogID 128
#define kItemMountBtn   1
#define kItemEjectBtn   2
#define kItemQuitBtn    3
#define kItemHostEdit   4
#define kItemPortEdit   5
#define kItemSlotEdit   6
#define kItemStatusTxt  7

typedef struct {
    uint32_t server_ip_be;
    uint16_t server_port;
    char     slot_name[LDCD_SLOT_MAX];
} LanDiscCDConfig;

static int parse_ipv4_be(const char *s, uint32_t *out_be) {
    unsigned int a, b, c, d;
    if (!s || sscanf(s, "%u.%u.%u.%u", &a, &b, &c, &d) != 4) return 0;
    if (a > 255 || b > 255 || c > 255 || d > 255) return 0;
    *out_be = ((uint32_t)a << 24) | ((uint32_t)b << 16) | ((uint32_t)c << 8) | (uint32_t)d;
    return 1;
}

static void get_dialog_text(DialogPtr dlg, short item, char *buf, size_t cap) {
    short itype;
    Handle ih;
    Rect box;
    Str255 ps;
    size_t n;
    GetDialogItem(dlg, item, &itype, &ih, &box);
    GetDialogItemText(ih, ps);
    n = ps[0];
    if (n >= cap) n = cap - 1;
    if (n > 0) memcpy(buf, ps + 1, n);
    buf[n] = '\0';
}

static void set_dialog_text(DialogPtr dlg, short item, const char *txt) {
    short itype;
    Handle ih;
    Rect box;
    Str255 ps;
    size_t n = strlen(txt);
    if (n > 255) n = 255;
    ps[0] = (unsigned char)n;
    memcpy(ps + 1, txt, n);
    GetDialogItem(dlg, item, &itype, &ih, &box);
    SetDialogItemText(ih, ps);
}

int main(void) {
    static const unsigned char kDrvrName[] = "\x0a.LanDiscCD";
    DialogPtr dlg;
    short itemHit = 0;
    short drvrRef = 0;
    OSErr err;

    InitGraf(&qd.thePort);
    InitFonts();
    InitWindows();
    InitMenus();
    TEInit();
    InitDialogs(NULL);
    InitCursor();

    err = OpenDriver(kDrvrName, &drvrRef);

    dlg = GetNewDialog(kConfigDialogID, NULL, (WindowPtr)-1);
    if (!dlg) return 1;

    set_dialog_text(dlg, kItemHostEdit, "192.168.1.50");
    set_dialog_text(dlg, kItemPortEdit, "2002");
    set_dialog_text(dlg, kItemSlotEdit, "disc1");
    if (err == noErr) {
        set_dialog_text(dlg, kItemStatusTxt, "Driver .LanDiscCD ready.");
    } else {
        char msg[80];
        snprintf(msg, sizeof(msg), "OpenDriver(.LanDiscCD) error %d", (int)err);
        set_dialog_text(dlg, kItemStatusTxt, msg);
    }

    ShowWindow(dlg);

    for (;;) {
        ModalDialog(NULL, &itemHit);
        if (itemHit == kItemQuitBtn) {
            break;
        }
        if (drvrRef == 0) {
            set_dialog_text(dlg, kItemStatusTxt, "Driver is not installed.");
            continue;
        }
        if (itemHit == kItemMountBtn) {
            char host[64], portStr[16], slot[LDCD_SLOT_MAX];
            LanDiscCDConfig cfg;
            CntrlParam pb;
            uint32_t ip_be = 0;
            int port_val;

            get_dialog_text(dlg, kItemHostEdit, host, sizeof(host));
            get_dialog_text(dlg, kItemPortEdit, portStr, sizeof(portStr));
            get_dialog_text(dlg, kItemSlotEdit, slot, sizeof(slot));

            if (!parse_ipv4_be(host, &ip_be)) {
                set_dialog_text(dlg, kItemStatusTxt, "Enter a valid IPv4 address.");
                continue;
            }
            port_val = atoi(portStr);
            if (port_val <= 0 || port_val > 65535) port_val = ND_DEFAULT_PORT;

            memset(&cfg, 0, sizeof(cfg));
            cfg.server_ip_be = ip_be;
            cfg.server_port  = (uint16_t)port_val;
            strncpy(cfg.slot_name, slot[0] ? slot : "disc1", LDCD_SLOT_MAX - 1);

            memset(&pb, 0, sizeof(pb));
            pb.ioCRefNum = drvrRef;
            pb.csCode    = LDCD_CS_SET_CONFIG;
            *(LanDiscCDConfig **)&pb.csParam[0] = &cfg;
            err = PBControlSync((ParmBlkPtr)&pb);
            if (err == noErr) {
                set_dialog_text(dlg, kItemStatusTxt, "Mounted as CD-ROM.");
            } else {
                char msg[80];
                snprintf(msg, sizeof(msg), "Mount failed (OSErr %d).", (int)err);
                set_dialog_text(dlg, kItemStatusTxt, msg);
            }
        } else if (itemHit == kItemEjectBtn) {
            CntrlParam pb;
            memset(&pb, 0, sizeof(pb));
            pb.ioCRefNum = drvrRef;
            pb.csCode    = LDCD_CS_EJECT;
            (void)PBControlSync((ParmBlkPtr)&pb);
            set_dialog_text(dlg, kItemStatusTxt, "Ejected.");
        }
    }

    DisposeDialog(dlg);
    return 0;
}
