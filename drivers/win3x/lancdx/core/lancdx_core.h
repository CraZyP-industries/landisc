/*
 * lancdx_core.h - Clean-room C99 ISO 9660 / MSCDEX 2.25 / Raw CD-ROM Core
 *
 * Implements ISO 9660 Primary Volume Descriptor parsing, path resolution,
 * file reads with bad-sector read-error propagation, media-change cache
 * invalidation, and MSCDEX IOCTL structures (TOC, Subchannel Q, Raw 2352).
 *
 * License: MIT (CraZyP LanDisc)
 */

#ifndef LANCDX_CORE_H
#define LANCDX_CORE_H

#include <stdint.h>
#include <stddef.h>

#define LANCDX_SECTOR_SIZE      2048u
#define LANCDX_RAW_SECTOR_SIZE  2352u

/* DOS CD-ROM driver error codes */
#define LANCDX_OK               0x00
#define LANCDX_ERR_NOT_READY    0x02
#define LANCDX_ERR_UNKNOWN_CMD  0x03
#define LANCDX_ERR_CRC          0x04
#define LANCDX_ERR_SEC_NOT_FND  0x08
#define LANCDX_ERR_READ_FAULT   0x0B
#define LANCDX_ERR_DISK_CHANGE  0x0F

/* IOCTL Input 09h media change return values */
#define LANCDX_MEDIA_UNCHANGED  0x01
#define LANCDX_MEDIA_UNKNOWN    0x00
#define LANCDX_MEDIA_CHANGED    0xFF

typedef struct _LANCDX_PVD {
    int      valid;
    char     volume_id[33];
    uint32_t volume_blocks;
    uint16_t block_size;
    uint32_t root_lba;
    uint32_t root_size;
    char     copyright_file[38];
    char     abstract_file[38];
    char     biblio_file[38];
} LANCDX_PVD;

typedef struct _LANCDX_DIR_ENTRY {
    char     name[64];
    uint32_t extent_lba;
    uint32_t data_len;
    uint8_t  flags; /* bit 1 (0x02) = directory */
} LANCDX_DIR_ENTRY;

/* Block-device callback interface (matches LANDRV.SYS READ LONG + IOCTL 09h) */
typedef struct _LANCDX_DEV_OPS {
    void *ctx;
    int (*read_sector)(void *ctx, uint32_t lba, uint8_t out2048[2048]);
    int (*read_raw)(void *ctx, uint32_t lba, uint8_t out2352[2352]);
    int (*media_changed)(void *ctx); /* returns 0x01 unchanged, 0xFF changed */
} LANCDX_DEV_OPS;

typedef struct _LANCDX_VOLUME {
    LANCDX_DEV_OPS ops;
    LANCDX_PVD     pvd;
    uint32_t       mount_count;
} LANCDX_VOLUME;

/* Parse a 2048-byte ISO 9660 Primary Volume Descriptor (sector 16) */
int lancdx_parse_pvd(const uint8_t sec[2048], LANCDX_PVD *out);

/* Initialize volume and check media change (invalidates cached PVD if changed) */
void lancdx_vol_init(LANCDX_VOLUME *vol, const LANCDX_DEV_OPS *ops);
int  lancdx_vol_ensure_mounted(LANCDX_VOLUME *vol);

/* Look up a file or directory by path (e.g. "/README.TXT" or "README.TXT") */
int  lancdx_lookup_path(LANCDX_VOLUME *vol, const char *path, LANCDX_DIR_ENTRY *out);

/* Read up to max_len bytes from a file entry at byte offset */
int  lancdx_read_file(LANCDX_VOLUME *vol, const LANCDX_DIR_ENTRY *entry,
                      uint32_t offset, uint8_t *buf, uint32_t max_len,
                      uint32_t *out_read);

#endif /* LANCDX_CORE_H */
