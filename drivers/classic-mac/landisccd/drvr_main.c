/*
 * drvr_main.c - Classic Mac OS .LanDiscCD Device Manager Driver (DRVR)
 * MIT License - CraZyP Productions
 *
 * Presents a LanDisc optical slot over UDP port 2002 (NetDrive protocol) as a
 * genuine CD-ROM drive to the Classic Mac OS File Manager, Foreign File Access,
 * ISO 9660 File Access, Joliet Volume Access, UDF Volume Access, and Finder.
 *
 * Clean-room implementation based on Inside Macintosh: Devices, Apple TN DV 22
 * (CD-ROM Driver Calls), and Apple DriverGestalt specifications.
 */

#include "cd_core.h"
#include "udp_mac.h"

#include <Devices.h>
#include <Errors.h>
#include <Events.h>
#include <Files.h>
#include <Memory.h>
#include <OSUtils.h>
#include <string.h>

/* 4-byte Drive Queue flags prefix immediately preceding DrvQEl (IM: Devices) */
typedef struct {
    uint8_t writeProt;     /* 0x80 = write-protected */
    uint8_t diskInPlace;   /* 0x01 = disc in drive, 0x00 = empty */
    uint8_t installed;     /* 0x01 = installed */
    uint8_t sides;         /* 0x00 = single-sided / optical */
    DrvQEl  dqe;
} LanDiscDrvQRec;

/* Config payload passed via Control csCode = LDCD_CS_SET_CONFIG (0x5001) */
typedef struct {
    uint32_t server_ip_be;
    uint16_t server_port;
    char     slot_name[LDCD_SLOT_MAX];
} LanDiscCDConfig;

/* Status payload returned via Control csCode = LDCD_CS_GET_STATUS (0x5002) */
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

/* Icon + location string record returned by kDriveIcon (21) / kMediaIcon (22) */
typedef struct {
    uint8_t icon[256];
    uint8_t label[32];
} LanDiscIconRec;

typedef struct {
    LanDiscDrvQRec  drv;
    LanDiscIconRec  icon_rec;
    MacUDPTransport udp;
    LanDiscCDState  cd;
    short           drv_num;
    short           ref_num;
    Boolean         drv_registered;
} LanDiscDrvrGlobals;

/* PostEvent(diskEvt, drvNum) via trap _PostEvent (0xA02F): D0 = event code, A0 = message */
static void ldcd_post_disk_event(short drv_num) {
    register long d0 __asm__("d0") = 7; /* diskEvt */
    register long a0 __asm__("a0") = (long)drv_num;
    __asm__ volatile (".short 0xA02F" : "+d"(d0) : "a"(a0) : "memory", "a1");
}

/* Pick an unused Drive Queue number >= 8 (IM: Devices) */
static short find_free_drive_num(void) {
    QHdrPtr q = (QHdrPtr)&LMGetDrvQHdr();
    short num;
    for (num = 8; num < 64; num++) {
        DrvQEl * el = (DrvQEl *)q->qHead;
        Boolean used = false;
        while (el) {
            if (el->dQDrive == num) {
                used = true;
                break;
            }
            el = (DrvQEl *)el->qLink;
        }
        if (!used) return num;
    }
    return 8;
}

static void sync_dqe_size(LanDiscDrvrGlobals *g) {
    uint32_t blocks = ldcd_total_blocks_512(&g->cd);
    g->drv.writeProt   = 0x80;
    g->drv.diskInPlace = g->cd.mounted ? 1 : 0;
    g->drv.installed   = 1;
    g->drv.sides       = 0;
    g->drv.dqe.qType   = 1; /* 32-bit block count across dQDrvSz / dQDrvSz2 */
    g->drv.dqe.dQDrvSz  = (short)(blocks & 0xFFFFu);
    g->drv.dqe.dQDrvSz2 = (short)((blocks >> 16) & 0xFFFFu);
}

OSErr ldcd_drvr_open(IOParam *pb, DCtlPtr dce) {
    LanDiscDrvrGlobals *g;
    (void)pb;

    if (dce->dCtlStorage != NULL) {
        return noErr; /* already open */
    }

    g = (LanDiscDrvrGlobals *)NewPtrSysClear(sizeof(LanDiscDrvrGlobals));
    if (!g) return memFullErr;

    dce->dCtlStorage = (Handle)g;
    dce->dCtlDelay   = 120; /* poll media status every ~2 seconds via accRun */

    g->ref_num = dce->dCtlRefNum;
    g->drv_num = find_free_drive_num();

    memcpy(g->icon_rec.icon, kLanDiscCDIcon, 256);
    memcpy(g->icon_rec.label, kLanDiscCDIconLabel, kLanDiscCDIconLabel[0] + 1);

    (void)mac_udp_init(&g->udp);
    ldcd_init(&g->cd, 0, ND_DEFAULT_PORT, "disc1", mac_udp_exchange, &g->udp);
    sync_dqe_size(g);

    {
        /* Inside Macintosh: Devices — _AddDrive (0xA04E): D0.hi=drvNum, D0.lo=refNum, A0=qEl */
        register long d0 __asm__("d0") = (((long)(uint16_t)g->drv_num) << 16) | (uint16_t)g->ref_num;
        register DrvQEl *a0 __asm__("a0") = &g->drv.dqe;
        __asm__ volatile (".short 0xA04E" : "+d"(d0), "+a"(a0) : : "memory");
    }
    g->drv_registered = true;

    return noErr;
}

OSErr ldcd_drvr_prime(IOParam *pb, DCtlPtr dce) {
    LanDiscDrvrGlobals *g = (LanDiscDrvrGlobals *)dce->dCtlStorage;
    uint64_t offset;
    uint32_t actual = 0;
    int rc;

    if (!g) return notOpenErr;

    /* Reject writes: CD-ROM is strictly read-only */
    if ((pb->ioTrap & 0x00FF) == (aWrCmd & 0x00FF)) {
        pb->ioActCount = 0;
        return wPrErr;
    }

    /* Positioning mode in the low bits of ioPosMode (Inside Macintosh: Files):
     * fsAtMark (0), fsFromStart (1), fsFromLEOF (2), fsFromMark (3). */
    {
        short mode = (short)(pb->ioPosMode & 0x000F);
        uint64_t pos = (uint64_t)(uint32_t)pb->ioPosOffset;
        if (pb->ioPosMode & 0x0100) {
            /* Wide positioning (bit 8): ioPosOffset/ioPosOffsetHi hold a 64-bit offset. */
            const uint32_t *wpos = (const uint32_t *)&pb->ioPosOffset;
            pos = ((uint64_t)wpos[0] << 32) | (uint64_t)wpos[1];
        }
        switch (mode) {
            case 1: /* fsFromStart */
                offset = pos;
                break;
            case 3: /* fsFromMark */
                offset = (uint64_t)(uint32_t)dce->dCtlPosition + pos;
                break;
            case 2: /* fsFromLEOF */
                offset = (uint64_t)ldcd_total_blocks_512(&g->cd) * 512u + pos;
                break;
            default: /* fsAtMark */
                offset = (uint64_t)(uint32_t)dce->dCtlPosition;
                break;
        }
    }

    rc = ldcd_read_bytes(&g->cd, offset, (uint32_t)pb->ioReqCount,
                         (uint8_t *)pb->ioBuffer, &actual);
    pb->ioActCount = (long)actual;
    dce->dCtlPosition = (long)(offset + actual);

    if (rc == LDCD_ERR_OFFLINE) {
        sync_dqe_size(g);
    }
    return (OSErr)rc;
}

OSErr ldcd_drvr_control(CntrlParam *pb, DCtlPtr dce) {
    LanDiscDrvrGlobals *g = (LanDiscDrvrGlobals *)dce->dCtlStorage;
    if (!g) return notOpenErr;

    switch (pb->csCode) {
        case LDCD_CS_KILLIO:
            return noErr;

        case LDCD_CS_VERIFY:
            return g->cd.mounted ? noErr : offLinErr;

        case LDCD_CS_FORMAT:
            return wPrErr;

        case LDCD_CS_EJECT:
            ldcd_eject(&g->cd);
            sync_dqe_size(g);
            return noErr;

        case LDCD_CS_TAG_BUF:
        case LDCD_CS_TRACK_CACHE:
            return noErr;

        case LDCD_CS_DRIVE_ICON:
        case LDCD_CS_MEDIA_ICON:
            *(Ptr *)&pb->csParam[0] = (Ptr)&g->icon_rec;
            return noErr;

        case LDCD_CS_DRIVE_INFO:
            *(uint32_t *)&pb->csParam[0] = ldcd_drive_info(&g->cd);
            return noErr;

        case LDCD_CS_ACC_RUN: {
            int ev = ldcd_poll_media(&g->cd);
            if (ev == LDCD_POLL_INSERTED || ev == LDCD_POLL_CHANGED) {
                sync_dqe_size(g);
                ldcd_post_disk_event(g->drv_num);
            } else if (ev == LDCD_POLL_EJECTED) {
                sync_dqe_size(g);
            }
            return noErr;
        }

        /* Apple CD-ROM csCodes (TN DV 22) */
        case LDCD_CS_READ_TOC: {
            uint16_t toc_type = (uint16_t)pb->csParam[0];
            if (toc_type == 1 || toc_type == 2) {
                return (OSErr)ldcd_read_toc(&g->cd, toc_type, 1,
                                            (uint8_t *)&pb->csParam[0], 4);
            } else if (toc_type == 3) {
                uint8_t *buf = *(uint8_t **)&pb->csParam[1];
                uint16_t blen = (uint16_t)pb->csParam[3];
                uint8_t start_trk = (uint8_t)(pb->csParam[4] & 0xFF);
                return (OSErr)ldcd_read_toc(&g->cd, 3, start_trk, buf, blen);
            }
            return controlErr;
        }

        case LDCD_CS_READ_Q:
            if (!g->cd.mounted) return offLinErr;
            memset(&pb->csParam[0], 0, 10);
            ((uint8_t *)&pb->csParam[0])[0] = 0x14; /* Data track */
            ((uint8_t *)&pb->csParam[0])[1] = 0x01; /* Track 1 */
            return noErr;

        case LDCD_CS_READ_HEADER:
            if (!g->cd.mounted) return offLinErr;
            ((uint8_t *)&pb->csParam[0])[0] = 0x01; /* Mode 1 data */
            return noErr;

        case LDCD_CS_AUDIO_STATUS:
            memset(&pb->csParam[0], 0, 10);
            ((uint8_t *)&pb->csParam[0])[0] = 0x05; /* No audio operation */
            return noErr;

        case LDCD_CS_GET_SPINDLE:
            pb->csParam[0] = 0x00FF; /* max speed */
            return noErr;

        case LDCD_CS_WHO_IS_THERE:
            pb->csParam[0] = 0;
            return noErr;

        case LDCD_CS_SET_DISC_MODE:
            g->cd.disc_mode = (uint8_t)(pb->csParam[0] & 0xFF);
            return noErr;

        case LDCD_CS_GET_DISC_MODE:
            pb->csParam[0] = g->cd.disc_mode;
            return noErr;

        /* Custom LanDisc configuration & status calls */
        case LDCD_CS_SET_CONFIG: {
            const LanDiscCDConfig *cfg = *(const LanDiscCDConfig **)&pb->csParam[0];
            if (!cfg) return paramErr;
            ldcd_eject(&g->cd);
            if (g->udp.stack == LDCD_NET_NONE) {
                (void)mac_udp_init(&g->udp);
            }
            ldcd_init(&g->cd, cfg->server_ip_be, cfg->server_port,
                      cfg->slot_name, mac_udp_exchange, &g->udp);
            if (ldcd_mount(&g->cd) == LDCD_NO_ERR) {
                sync_dqe_size(g);
                ldcd_post_disk_event(g->drv_num);
                return noErr;
            }
            sync_dqe_size(g);
            return offLinErr;
        }

        case LDCD_CS_GET_STATUS: {
            LanDiscCDStatus *out = *(LanDiscCDStatus **)&pb->csParam[0];
            if (!out) return paramErr;
            memset(out, 0, sizeof(*out));
            out->mounted      = g->cd.mounted;
            out->net_stack    = (uint8_t)g->udp.stack;
            out->drv_num      = (uint16_t)g->drv_num;
            out->cd_sectors   = g->cd.cd_sectors;
            out->generation   = g->cd.generation;
            out->server_ip_be = g->cd.server_ip_be;
            out->server_port  = g->cd.server_port;
            memcpy(out->slot_name, g->cd.slot_name, LDCD_SLOT_MAX);
            return noErr;
        }

        case LDCD_CS_FORCE_MOUNT:
            if (ldcd_mount(&g->cd) == LDCD_NO_ERR) {
                sync_dqe_size(g);
                ldcd_post_disk_event(g->drv_num);
                return noErr;
            }
            sync_dqe_size(g);
            return offLinErr;

        default:
            return controlErr;
    }
}

OSErr ldcd_drvr_status(CntrlParam *pb, DCtlPtr dce) {
    LanDiscDrvrGlobals *g = (LanDiscDrvrGlobals *)dce->dCtlStorage;
    if (!g) return notOpenErr;

    switch (pb->csCode) {
        case LDCD_CS_RETURN_FMTLIST: {
            uint8_t *buf = *(uint8_t **)&pb->csParam[1];
            if (!buf || pb->csParam[0] < 1) return paramErr;
            ldcd_format_list(&g->cd, buf);
            pb->csParam[0] = 1; /* 1 format entry */
            return noErr;
        }

        case LDCD_CS_DRV_STATUS:
            ldcd_fill_drv_status(&g->cd, g->drv_num, g->ref_num,
                                 (uint8_t *)&pb->csParam[0]);
            return noErr;

        case LDCD_CS_DRIVER_GESTALT: {
            uint32_t selector = *(uint32_t *)&pb->csParam[0];
            uint32_t val = 0;
            int rc = ldcd_driver_gestalt(&g->cd, selector, &val);
            if (rc == LDCD_NO_ERR) {
                *(uint32_t *)&pb->csParam[2] = val;
            }
            return (OSErr)rc;
        }

        case LDCD_CS_READ_TOC:
            return ldcd_drvr_control(pb, dce);

        default:
            return statusErr;
    }
}

OSErr ldcd_drvr_close(IOParam *pb, DCtlPtr dce) {
    LanDiscDrvrGlobals *g = (LanDiscDrvrGlobals *)dce->dCtlStorage;
    (void)pb;
    if (!g) return noErr;

    ldcd_eject(&g->cd);
    mac_udp_shutdown(&g->udp);
    DisposePtr((Ptr)g);
    dce->dCtlStorage = NULL;
    return noErr;
}
