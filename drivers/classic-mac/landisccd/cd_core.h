/*
 * cd_core.h - Clean-room Classic Mac OS CD-ROM driver core logic
 * MIT License - CraZyP Productions
 *
 * Implements Apple CD-ROM / Disk Driver semantics (DriverGestalt 'cdrm',
 * csReadTOC, DrvSts, DriveInfo, FormatList, CD-ROM ICN# icon, 512-byte
 * block reads over NetDrive UDP 2002, and media-change polling) in portable
 * C99 so the entire protocol and driver logic can be unit-tested on the host
 * and compiled into a 68k/PPC Classic Mac DRVR with Retro68.
 */

#ifndef LANDISC_CD_CORE_H
#define LANDISC_CD_CORE_H

#include "nd_proto.h"
#include <stddef.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

/* Classic Mac OS FourCC helper (portable big-endian value) */
#define LDCD_FOURCC(a,b,c,d)     (((uint32_t)(uint8_t)(a) << 24) |      ((uint32_t)(uint8_t)(b) << 16) |      ((uint32_t)(uint8_t)(c) <<  8) |      ((uint32_t)(uint8_t)(d)))

/* DriverGestalt selectors (Status csCode = 43) */
#define LDCD_GESTALT_VERSION    LDCD_FOURCC('v','e','r','s')
#define LDCD_GESTALT_DEVTYPE    LDCD_FOURCC('d','e','v','t')
#define LDCD_GESTALT_MEDIATYPE  LDCD_FOURCC('m','t','y','p')
#define LDCD_GESTALT_INTERFACE  LDCD_FOURCC('i','n','t','f')
#define LDCD_GESTALT_SYNC       LDCD_FOURCC('s','y','n','c')
#define LDCD_GESTALT_BOOT       LDCD_FOURCC('b','o','o','t')
#define LDCD_GESTALT_WIDE       LDCD_FOURCC('w','i','d','e')
#define LDCD_GESTALT_PURGE      LDCD_FOURCC('p','u','r','g')

/* DriverGestalt values */
#define LDCD_DEVTYPE_CDROM      LDCD_FOURCC('c','d','r','m') /* kdgCDType */
#define LDCD_INTERFACE_NET      LDCD_FOURCC('n','e','t',' ')
#define LDCD_DRIVER_VERSION     0x01008000u                  /* 1.0.0 final */

/* Standard Disk & Apple CD-ROM csCodes (Inside Macintosh: Devices & TN DV 22) */
#define LDCD_CS_KILLIO          1
#define LDCD_CS_VERIFY          5
#define LDCD_CS_FORMAT          6
#define LDCD_CS_RETURN_FMTLIST  6   /* Status */
#define LDCD_CS_EJECT           7
#define LDCD_CS_DRV_STATUS      8   /* Status */
#define LDCD_CS_TAG_BUF         8   /* Control */
#define LDCD_CS_TRACK_CACHE     9
#define LDCD_CS_DRIVE_ICON      21
#define LDCD_CS_MEDIA_ICON      22
#define LDCD_CS_DRIVE_INFO      23
#define LDCD_CS_DRIVER_GESTALT  43  /* Status */
#define LDCD_CS_ACC_RUN         65  /* Periodic media poll */

/* Apple CD-ROM specific csCodes (TN DV 22 / AppleCD SC Developer's Guide) */
#define LDCD_CS_READ_TOC        96
#define LDCD_CS_READ_Q          97
#define LDCD_CS_READ_HEADER     98
#define LDCD_CS_AUDIO_STATUS    104
#define LDCD_CS_GET_SPINDLE     111
#define LDCD_CS_WHO_IS_THERE    128
#define LDCD_CS_SET_DISC_MODE   129
#define LDCD_CS_GET_DISC_MODE   130

/* Custom LanDisc configuration csCodes (used by LanDiscCD loader/control app) */
#define LDCD_CS_SET_CONFIG      0x5001
#define LDCD_CS_GET_STATUS      0x5002
#define LDCD_CS_FORCE_MOUNT     0x5003

/* Return codes (matching Classic Mac OS OSErr conventions) */
#define LDCD_NO_ERR             0
#define LDCD_ERR_CONTROL       -17  /* controlErr */
#define LDCD_ERR_STATUS        -18  /* statusErr */
#define LDCD_ERR_READ          -19  /* readErr */
#define LDCD_ERR_WRITE         -20  /* writErr */
#define LDCD_ERR_WPR           -44  /* wPrErr (write-protected) */
#define LDCD_ERR_PARAM         -50  /* paramErr */
#define LDCD_ERR_OFFLINE       -65  /* offLinErr (no disc in drive) */
#define LDCD_ERR_IO            -36  /* ioErr */

/* Poll results from ldcd_poll_media */
#define LDCD_POLL_UNCHANGED     0
#define LDCD_POLL_INSERTED      1
#define LDCD_POLL_EJECTED       2
#define LDCD_POLL_CHANGED       3

#define LDCD_MAX_RETRIES        3
#define LDCD_SLOT_MAX           64

/*
 * Pluggable UDP exchange callback.
 * Sends req[0..req_len) to (server_ip_be, server_port) and waits up to
 * timeout_ms for a single UDP reply into resp[0..resp_cap).
 * Returns reply length > 0 on success, 0 on timeout, < 0 on transport error.
 */
typedef int (*ldcd_udp_exchange_fn)(void *ctx,
                                    uint32_t server_ip_be,
                                    uint16_t server_port,
                                    const uint8_t *req, size_t req_len,
                                    uint8_t *resp, size_t resp_cap,
                                    uint32_t timeout_ms);

typedef struct {
    /* Configuration */
    uint32_t server_ip_be;          /* IPv4 in network byte order (big-endian) */
    uint16_t server_port;           /* default 2002 */
    uint16_t proto_version;         /* ND_PROTO_V3 (default) or ND_PROTO_V2 */
    uint32_t timeout_ms;            /* default 1500 */
    uint8_t  mac_addr[6];           /* client MAC or synthetic ID */
    char     slot_name[LDCD_SLOT_MAX];

    /* Transport callback */
    ldcd_udp_exchange_fn udp_fn;
    void                *udp_ctx;

    /* Live session & media state */
    uint8_t  mounted;               /* 1 = disc loaded & ready, 0 = empty */
    uint8_t  media_changed;         /* latched until acknowledged */
    uint8_t  disc_mode;             /* 1 = Mode 1 (2048-byte data) */
    uint16_t session;
    uint16_t seq;
    uint32_t generation;            /* slot generation from opMediaStatus */
    uint32_t cd_sectors;            /* 2048-byte sectors */
    uint64_t image_bytes;           /* full 64-bit byte size */
    uint8_t  leadout_msf[4];        /* [0]=frames, [1]=sec, [2]=min, [3]=0 */
    char     last_error[96];
} LanDiscCDState;

/* Clean-room 32x32 1-bit CD-ROM icon + mask (256 bytes) + Pascal location string */
extern const uint8_t kLanDiscCDIcon[256];
extern const uint8_t kLanDiscCDIconLabel[]; /* Pascal string */

void ldcd_init(LanDiscCDState *st,
               uint32_t server_ip_be,
               uint16_t server_port,
               const char *slot_name,
               ldcd_udp_exchange_fn udp_fn,
               void *udp_ctx);

int  ldcd_mount(LanDiscCDState *st);
int  ldcd_eject(LanDiscCDState *st);
int  ldcd_poll_media(LanDiscCDState *st);

int  ldcd_read_bytes(LanDiscCDState *st,
                     uint64_t byte_offset,
                     uint32_t req_count,
                     uint8_t *out_buf,
                     uint32_t *actual_count);

/* Classic Mac OS CD-ROM / Disk Driver metadata helpers */
int      ldcd_driver_gestalt(const LanDiscCDState *st, uint32_t selector, uint32_t *out_val);
int      ldcd_read_toc(const LanDiscCDState *st, uint16_t toc_type, uint8_t start_track,
                       uint8_t *out_buf, uint16_t out_len);
void     ldcd_fill_drv_status(const LanDiscCDState *st, int16_t drv_num, int16_t ref_num,
                              uint8_t out_22[22]);
uint32_t ldcd_drive_info(const LanDiscCDState *st);
void     ldcd_format_list(const LanDiscCDState *st, uint8_t out_8[8]);
uint32_t ldcd_total_blocks_512(const LanDiscCDState *st);

#ifdef __cplusplus
}
#endif

#endif /* LANDISC_CD_CORE_H */
