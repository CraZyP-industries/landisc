/*
 * lancdx_core.c - Clean-room C99 ISO 9660 / MSCDEX 2.25 Core
 */

#include "lancdx_core.h"
#include <string.h>
#include <ctype.h>

static uint16_t rd_le16(const uint8_t *p) {
    return (uint16_t)((uint16_t)p[0] | ((uint16_t)p[1] << 8));
}

static uint32_t rd_le32(const uint8_t *p) {
    return (uint32_t)p[0] | ((uint32_t)p[1] << 8) |
           ((uint32_t)p[2] << 16) | ((uint32_t)p[3] << 24);
}

static void trim_spaces(char *dst, const uint8_t *src, size_t n) {
    while (n > 0 && (src[n - 1] == ' ' || src[n - 1] == '\0')) n--;
    memcpy(dst, src, n);
    dst[n] = '\0';
}

int lancdx_parse_pvd(const uint8_t sec[2048], LANCDX_PVD *out) {
    if (!sec || !out) return LANCDX_ERR_READ_FAULT;
    memset(out, 0, sizeof(*out));
    if (sec[0] != 0x01 || memcmp(&sec[1], "CD001", 5) != 0 || sec[6] != 0x01) {
        return LANCDX_ERR_SEC_NOT_FND;
    }

    trim_spaces(out->volume_id, &sec[40], 32);
    out->volume_blocks = rd_le32(&sec[80]);
    out->block_size    = rd_le16(&sec[128]);
    if (out->block_size == 0) out->block_size = LANCDX_SECTOR_SIZE;

    /* Root directory record starts at offset 156 (34 bytes) */
    out->root_lba  = rd_le32(&sec[156 + 2]);
    out->root_size = rd_le32(&sec[156 + 10]);

    trim_spaces(out->copyright_file, &sec[702], 37);
    trim_spaces(out->abstract_file,  &sec[739], 37);
    trim_spaces(out->biblio_file,    &sec[776], 37);
    out->valid = 1;
    return LANCDX_OK;
}

void lancdx_vol_init(LANCDX_VOLUME *vol, const LANCDX_DEV_OPS *ops) {
    memset(vol, 0, sizeof(*vol));
    if (ops) vol->ops = *ops;
}

int lancdx_vol_ensure_mounted(LANCDX_VOLUME *vol) {
    uint8_t pvd_sec[2048];
    int rc;

    if (!vol || !vol->ops.read_sector) return LANCDX_ERR_NOT_READY;

    if (vol->ops.media_changed) {
        int mc = vol->ops.media_changed(vol->ops.ctx);
        if (mc == LANCDX_MEDIA_CHANGED) {
            vol->pvd.valid = 0;
        }
    }

    if (vol->pvd.valid) return LANCDX_OK;

    rc = vol->ops.read_sector(vol->ops.ctx, 16u, pvd_sec);
    if (rc != LANCDX_OK) return rc;

    rc = lancdx_parse_pvd(pvd_sec, &vol->pvd);
    if (rc != LANCDX_OK) return rc;

    vol->mount_count++;
    return LANCDX_OK;
}

static int iso_name_match(const uint8_t *iso_id, uint8_t id_len, const char *target, size_t tlen) {
    size_t clean_len = id_len;
    size_t i;
    /* Strip ";1" version suffix */
    for (i = 0; i < id_len; i++) {
        if (iso_id[i] == ';') { clean_len = i; break; }
    }
    /* Strip trailing '.' if present without extension */
    if (clean_len > 0 && iso_id[clean_len - 1] == '.') clean_len--;
    if (tlen > 0 && target[tlen - 1] == '.') tlen--;

    if (clean_len != tlen) return 0;
    for (i = 0; i < clean_len; i++) {
        if (toupper((unsigned char)iso_id[i]) != toupper((unsigned char)target[i])) return 0;
    }
    return 1;
}

static int find_in_dir(LANCDX_VOLUME *vol, uint32_t dir_lba, uint32_t dir_size,
                       const char *comp, size_t clen, LANCDX_DIR_ENTRY *out) {
    uint32_t sectors = (dir_size + 2047u) / 2048u;
    uint32_t s;
    uint8_t sec[2048];

    for (s = 0; s < sectors; s++) {
        uint32_t pos = 0;
        int rc = vol->ops.read_sector(vol->ops.ctx, dir_lba + s, sec);
        if (rc != LANCDX_OK) return rc;

        while (pos < 2048u) {
            uint8_t rlen = sec[pos];
            uint8_t id_len;
            if (rlen == 0) break;
            if (pos + rlen > 2048u || rlen < 34) break;
            id_len = sec[pos + 32];
            if (id_len > 0 && !(id_len == 1 && (sec[pos + 33] == 0 || sec[pos + 33] == 1))) {
                if (iso_name_match(&sec[pos + 33], id_len, comp, clen)) {
                    size_t copy_n = id_len < 63 ? id_len : 63;
                    memcpy(out->name, &sec[pos + 33], copy_n);
                    out->name[copy_n] = '\0';
                    out->extent_lba = rd_le32(&sec[pos + 2]);
                    out->data_len   = rd_le32(&sec[pos + 10]);
                    out->flags      = sec[pos + 25];
                    return LANCDX_OK;
                }
            }
            pos += rlen;
        }
    }
    return LANCDX_ERR_SEC_NOT_FND;
}

int lancdx_lookup_path(LANCDX_VOLUME *vol, const char *path, LANCDX_DIR_ENTRY *out) {
    int rc = lancdx_vol_ensure_mounted(vol);
    uint32_t cur_lba, cur_size;
    const char *p;

    if (rc != LANCDX_OK) return rc;
    if (!path || !out) return LANCDX_ERR_SEC_NOT_FND;

    cur_lba  = vol->pvd.root_lba;
    cur_size = vol->pvd.root_size;
    p = path;
    while (*p == '/' || *p == '\\') p++;

    if (*p == '\0') {
        memset(out, 0, sizeof(*out));
        out->name[0]    = '/';
        out->extent_lba = cur_lba;
        out->data_len   = cur_size;
        out->flags      = 0x02;
        return LANCDX_OK;
    }

    for (;;) {
        const char *end = p;
        LANCDX_DIR_ENTRY ent;
        while (*end && *end != '/' && *end != '\\') end++;
        rc = find_in_dir(vol, cur_lba, cur_size, p, (size_t)(end - p), &ent);
        if (rc != LANCDX_OK) return rc;

        p = end;
        while (*p == '/' || *p == '\\') p++;
        if (*p == '\0') {
            *out = ent;
            return LANCDX_OK;
        }
        if ((ent.flags & 0x02) == 0) return LANCDX_ERR_SEC_NOT_FND;
        cur_lba  = ent.extent_lba;
        cur_size = ent.data_len;
    }
}

int lancdx_read_file(LANCDX_VOLUME *vol, const LANCDX_DIR_ENTRY *entry,
                     uint32_t offset, uint8_t *buf, uint32_t max_len,
                     uint32_t *out_read) {
    uint32_t done = 0;
    uint8_t sec[2048];

    if (out_read) *out_read = 0;
    if (!vol || !entry || !buf) return LANCDX_ERR_READ_FAULT;
    if (offset >= entry->data_len) return LANCDX_OK;

    if (max_len > entry->data_len - offset) {
        max_len = entry->data_len - offset;
    }

    while (done < max_len) {
        uint32_t cur_off = offset + done;
        uint32_t lba     = entry->extent_lba + (cur_off / 2048u);
        uint32_t in_sec  = cur_off % 2048u;
        uint32_t chunk   = 2048u - in_sec;
        int rc;

        if (chunk > max_len - done) chunk = max_len - done;
        rc = vol->ops.read_sector(vol->ops.ctx, lba, sec);
        if (rc != LANCDX_OK) return rc;

        memcpy(buf + done, sec + in_sec, chunk);
        done += chunk;
    }

    if (out_read) *out_read = done;
    return LANCDX_OK;
}
