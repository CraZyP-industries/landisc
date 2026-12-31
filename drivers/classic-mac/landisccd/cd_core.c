/*
 * cd_core.c - Clean-room Classic Mac OS CD-ROM driver core logic
 * MIT License - CraZyP Productions
 */

#include "cd_core.h"
#include <string.h>

/*
 * Clean-room 32x32 1-bit Classic Mac OS CD-ROM ICN# (128 bytes icon + 128 bytes mask).
 * Depicts a compact disc silhouette with spindle hole and subtle sheen.
 */
const uint8_t kLanDiscCDIcon[256] = {
    /* Icon bitmap (32 rows x 4 bytes) */
    0x00, 0x0F, 0xF0, 0x00,
    0x00, 0x7F, 0xFE, 0x00,
    0x01, 0xF0, 0x0F, 0x80,
    0x03, 0x80, 0x01, 0xC0,
    0x07, 0x03, 0x00, 0xE0,
    0x0E, 0x07, 0x00, 0x70,
    0x1C, 0x0E, 0x00, 0x38,
    0x18, 0x1C, 0x00, 0x18,
    0x38, 0x38, 0x00, 0x1C,
    0x30, 0x70, 0x00, 0x0C,
    0x70, 0x60, 0x00, 0x0E,
    0x60, 0x07, 0xE0, 0x06,
    0x60, 0x0F, 0xF0, 0x06,
    0xE0, 0x1C, 0x38, 0x07,
    0xE0, 0x18, 0x18, 0x07,
    0xE0, 0x18, 0x18, 0x07,
    0xE0, 0x18, 0x18, 0x07,
    0xE0, 0x18, 0x18, 0x07,
    0xE0, 0x1C, 0x38, 0x07,
    0x60, 0x0F, 0xF0, 0x06,
    0x60, 0x07, 0xE0, 0x06,
    0x70, 0x00, 0x06, 0x0E,
    0x30, 0x00, 0x0E, 0x0C,
    0x38, 0x00, 0x1C, 0x1C,
    0x18, 0x00, 0x38, 0x18,
    0x1C, 0x00, 0x70, 0x38,
    0x0E, 0x00, 0xE0, 0x70,
    0x07, 0x00, 0xC0, 0xE0,
    0x03, 0x80, 0x01, 0xC0,
    0x01, 0xF0, 0x0F, 0x80,
    0x00, 0x7F, 0xFE, 0x00,
    0x00, 0x0F, 0xF0, 0x00,
    /* Mask bitmap (solid filled circle with transparent center hole) */
    0x00, 0x0F, 0xF0, 0x00,
    0x00, 0x7F, 0xFE, 0x00,
    0x01, 0xFF, 0xFF, 0x80,
    0x03, 0xFF, 0xFF, 0xC0,
    0x07, 0xFF, 0xFF, 0xE0,
    0x0F, 0xFF, 0xFF, 0xF0,
    0x1F, 0xFF, 0xFF, 0xF8,
    0x1F, 0xFF, 0xFF, 0xF8,
    0x3F, 0xFF, 0xFF, 0xFC,
    0x3F, 0xFF, 0xFF, 0xFC,
    0x7F, 0xFF, 0xFF, 0xFE,
    0x7F, 0xFF, 0xFF, 0xFE,
    0x7F, 0xFF, 0xFF, 0xFE,
    0xFF, 0xFE, 0x7F, 0xFF,
    0xFF, 0xFC, 0x3F, 0xFF,
    0xFF, 0xFC, 0x3F, 0xFF,
    0xFF, 0xFC, 0x3F, 0xFF,
    0xFF, 0xFC, 0x3F, 0xFF,
    0xFF, 0xFE, 0x7F, 0xFF,
    0x7F, 0xFF, 0xFF, 0xFE,
    0x7F, 0xFF, 0xFF, 0xFE,
    0x7F, 0xFF, 0xFF, 0xFE,
    0x3F, 0xFF, 0xFF, 0xFC,
    0x3F, 0xFF, 0xFF, 0xFC,
    0x1F, 0xFF, 0xFF, 0xF8,
    0x1F, 0xFF, 0xFF, 0xF8,
    0x0F, 0xFF, 0xFF, 0xF0,
    0x07, 0xFF, 0xFF, 0xE0,
    0x03, 0xFF, 0xFF, 0xC0,
    0x01, 0xFF, 0xFF, 0x80,
    0x00, 0x7F, 0xFE, 0x00,
    0x00, 0x0F, 0xF0, 0x00,
};

/* Pascal string: length 22 (0x16), "LanDisc Network CD-ROM" */
const uint8_t kLanDiscCDIconLabel[] = "\x16LanDisc Network CD-ROM";

static void put_be16(uint8_t *p, uint16_t v) {
    p[0] = (uint8_t)((v >> 8) & 0xFFu);
    p[1] = (uint8_t)(v & 0xFFu);
}

static void put_be32(uint8_t *p, uint32_t v) {
    p[0] = (uint8_t)((v >> 24) & 0xFFu);
    p[1] = (uint8_t)((v >> 16) & 0xFFu);
    p[2] = (uint8_t)((v >>  8) & 0xFFu);
    p[3] = (uint8_t)(v & 0xFFu);
}

static void clear_media(LanDiscCDState *st) {
    st->mounted = 0;
    st->session = 0;
    st->cd_sectors = 0;
    st->image_bytes = 0;
    memset(st->leadout_msf, 0, sizeof(st->leadout_msf));
}

void ldcd_init(LanDiscCDState *st,
               uint32_t server_ip_be,
               uint16_t server_port,
               const char *slot_name,
               ldcd_udp_exchange_fn udp_fn,
               void *udp_ctx) {
    size_t n;
    memset(st, 0, sizeof(*st));
    st->server_ip_be  = server_ip_be;
    st->server_port   = server_port ? server_port : ND_DEFAULT_PORT;
    st->proto_version = ND_PROTO_V3;
    st->timeout_ms    = 1500;
    st->disc_mode     = 1; /* Mode 1 data */
    st->udp_fn        = udp_fn;
    st->udp_ctx       = udp_ctx;
    st->seq           = 1;
    /* Synthetic locally-administered MAC if hardware MAC isn't supplied */
    st->mac_addr[0]   = 0x02;
    st->mac_addr[1]   = 'L';
    st->mac_addr[2]   = 'D';
    st->mac_addr[3]   = 'C';
    st->mac_addr[4]   = 'D';
    st->mac_addr[5]   = 0x01;

    if (slot_name && slot_name[0] != '\0') {
        n = strlen(slot_name);
        if (n >= LDCD_SLOT_MAX) n = LDCD_SLOT_MAX - 1;
        memcpy(st->slot_name, slot_name, n);
        st->slot_name[n] = '\0';
    } else {
        memcpy(st->slot_name, "disc1", 6);
    }
}

static int exchange_with_retry(LanDiscCDState *st,
                               const uint8_t *req, size_t req_len,
                               uint8_t *resp, size_t resp_cap) {
    int attempt, n;
    if (!st->udp_fn || st->server_ip_be == 0) {
        return -1;
    }
    for (attempt = 0; attempt < LDCD_MAX_RETRIES; attempt++) {
        n = st->udp_fn(st->udp_ctx,
                       st->server_ip_be, st->server_port,
                       req, req_len, resp, resp_cap,
                       st->timeout_ms);
        if (n > 0) return n;
        if (n < 0) return n;
    }
    return 0; /* timed out */
}

static int query_media_status_locked(LanDiscCDState *st, NdMediaStatusReply *out) {
    uint8_t req[64];
    uint8_t resp[128];
    uint16_t seq;
    size_t req_len;
    int n;

    if (st->session == 0) return ND_ERR_SESSION;
    seq = ++st->seq;
    req_len = nd_build_media_status(req, sizeof(req), st->proto_version, st->session, seq);
    if (req_len == 0) return ND_ERR_INVALID;

    n = exchange_with_retry(st, req, req_len, resp, sizeof(resp));
    if (n <= 0) return ND_ERR_SERVER_FAIL;

    return nd_parse_media_status_reply(resp, (size_t)n, st->session, seq, out,
                                       st->last_error, sizeof(st->last_error));
}

int ldcd_mount(LanDiscCDState *st) {
    uint8_t req[384];
    uint8_t resp[128];
    NdConnectReply crep;
    NdMediaStatusReply ms;
    uint16_t seq;
    size_t req_len;
    int n, rc;

    if (!st || !st->udp_fn || st->server_ip_be == 0) {
        return LDCD_ERR_PARAM;
    }

    if (st->mounted && st->session != 0) {
        ldcd_eject(st);
    }

    seq = ++st->seq;
    req_len = nd_build_connect(req, sizeof(req),
                               st->proto_version, seq,
                               st->mac_addr,
                               "Classic Mac OS",
                               st->slot_name);
    if (req_len == 0) return LDCD_ERR_PARAM;

    n = exchange_with_retry(st, req, req_len, resp, sizeof(resp));
    if (n <= 0) {
        clear_media(st);
        return LDCD_ERR_OFFLINE;
    }

    rc = nd_parse_connect_reply(resp, (size_t)n, seq, &crep,
                                st->last_error, sizeof(st->last_error));
    if (rc != ND_OK) {
        clear_media(st);
        return LDCD_ERR_OFFLINE;
    }

    st->session     = crep.session;
    st->cd_sectors  = crep.cd_sectors;
    st->image_bytes = crep.size64;
    if (st->image_bytes == 0 && crep.size32 > 0) {
        st->image_bytes = (uint64_t)crep.size32;
    }
    if (st->cd_sectors == 0 && st->image_bytes > 0) {
        st->cd_sectors = (uint32_t)((st->image_bytes + 2047u) / 2048u);
    }
    memcpy(st->leadout_msf, crep.leadout_msf, 4);
    st->mounted = 1;

    /* Latch current slot generation via opMediaStatus (optional; ignore if unsupported) */
    if (query_media_status_locked(st, &ms) == ND_OK) {
        st->generation = ms.generation;
    }

    return LDCD_NO_ERR;
}

int ldcd_eject(LanDiscCDState *st) {
    uint8_t req[64];
    uint8_t resp[128];
    uint16_t seq;
    size_t req_len;

    if (!st) return LDCD_ERR_PARAM;
    if (st->session != 0 && st->udp_fn && st->server_ip_be != 0) {
        seq = ++st->seq;
        req_len = nd_build_disconnect(req, sizeof(req), st->proto_version, st->session, seq);
        if (req_len > 0) {
            (void)st->udp_fn(st->udp_ctx,
                             st->server_ip_be, st->server_port,
                             req, req_len, resp, sizeof(resp),
                             500);
        }
    }
    clear_media(st);
    return LDCD_NO_ERR;
}

int ldcd_poll_media(LanDiscCDState *st) {
    NdMediaStatusReply ms;
    int rc;

    if (!st || !st->udp_fn || st->server_ip_be == 0) {
        return LDCD_POLL_UNCHANGED;
    }

    /* If not mounted, probe with opConnect to see if a disc has been loaded */
    if (!st->mounted || st->session == 0) {
        if (ldcd_mount(st) == LDCD_NO_ERR) {
            st->media_changed = 1;
            return LDCD_POLL_INSERTED;
        }
        return LDCD_POLL_UNCHANGED;
    }

    /* Mounted: poll opMediaStatus (op 9) */
    rc = query_media_status_locked(st, &ms);
    if (rc == ND_ERR_SESSION) {
        /* Server restarted or reaped idle session: try to reconnect */
        uint32_t old_gen = st->generation;
        clear_media(st);
        if (ldcd_mount(st) == LDCD_NO_ERR) {
            if (st->generation != old_gen) {
                st->media_changed = 1;
                return LDCD_POLL_CHANGED;
            }
            return LDCD_POLL_UNCHANGED;
        }
        st->media_changed = 1;
        return LDCD_POLL_EJECTED;
    }
    if (rc != ND_OK) {
        return LDCD_POLL_UNCHANGED;
    }

    if ((ms.flags & ND_MEDIA_LOADED) == 0) {
        ldcd_eject(st);
        st->generation = ms.generation;
        st->media_changed = 1;
        return LDCD_POLL_EJECTED;
    }

    if (ms.generation != st->generation) {
        /* Slot was hot-swapped to a new disc: reconnect to get new session & TOC */
        if (ldcd_mount(st) == LDCD_NO_ERR) {
            st->generation = ms.generation;
            st->media_changed = 1;
            return LDCD_POLL_CHANGED;
        }
        clear_media(st);
        st->media_changed = 1;
        return LDCD_POLL_EJECTED;
    }

    return LDCD_POLL_UNCHANGED;
}

uint32_t ldcd_total_blocks_512(const LanDiscCDState *st) {
    if (!st || !st->mounted) return 0;
    if (st->cd_sectors > 0) {
        return st->cd_sectors * ND_BLOCKS_PER_SECTOR;
    }
    return (uint32_t)(st->image_bytes / ND_BLOCK_SIZE);
}

int ldcd_read_bytes(LanDiscCDState *st,
                    uint64_t byte_offset,
                    uint32_t req_count,
                    uint8_t *out_buf,
                    uint32_t *actual_count) {
    uint8_t req[64];
    uint8_t resp[ND_MAX_PACKET];
    uint32_t done = 0;
    uint32_t total_blocks;

    if (actual_count) *actual_count = 0;
    if (!st || (!out_buf && req_count > 0)) return LDCD_ERR_PARAM;
    if (!st->mounted || st->session == 0)   return LDCD_ERR_OFFLINE;
    if (req_count == 0)                     return LDCD_NO_ERR;

    /* Classic Mac Disk/CD drivers transfer whole 512-byte blocks */
    if ((byte_offset % ND_BLOCK_SIZE) != 0 || (req_count % ND_BLOCK_SIZE) != 0) {
        return LDCD_ERR_PARAM;
    }

    total_blocks = ldcd_total_blocks_512(st);
    {
        uint64_t start_blk = byte_offset / ND_BLOCK_SIZE;
        uint64_t want_blks = req_count / ND_BLOCK_SIZE;
        if (start_blk >= (uint64_t)total_blocks) {
            return LDCD_ERR_READ;
        }
        if (start_blk + want_blks > (uint64_t)total_blocks) {
            want_blks = (uint64_t)total_blocks - start_blk;
        }

        while (want_blks > 0) {
            uint16_t chunk = (want_blks > ND_MAX_BLOCKS_PER_PKT)
                               ? ND_MAX_BLOCKS_PER_PKT
                               : (uint16_t)want_blks;
            uint16_t seq = ++st->seq;
            size_t req_len = nd_build_read(req, sizeof(req),
                                           st->proto_version, st->session, seq,
                                           (uint32_t)start_blk, chunk);
            size_t got_bytes = 0;
            int n, rc;

            if (req_len == 0) return LDCD_ERR_PARAM;

            n = exchange_with_retry(st, req, req_len, resp, sizeof(resp));
            if (n <= 0) {
                if (actual_count) *actual_count = done;
                return LDCD_ERR_READ;
            }

            rc = nd_parse_read_reply(resp, (size_t)n,
                                     st->session, seq, chunk,
                                     out_buf + done, (size_t)chunk * ND_BLOCK_SIZE,
                                     &got_bytes,
                                     st->last_error, sizeof(st->last_error));
            if (rc != ND_OK) {
                if (rc == ND_ERR_MEDIUM_EJECTED || rc == ND_ERR_MEDIUM_CHANGED) {
                    clear_media(st);
                    st->media_changed = 1;
                    if (actual_count) *actual_count = done;
                    return LDCD_ERR_OFFLINE;
                }
                if (actual_count) *actual_count = done;
                return LDCD_ERR_READ;
            }

            done      += (uint32_t)got_bytes;
            start_blk += chunk;
            want_blks -= chunk;
        }
    }

    if (actual_count) *actual_count = done;
    return LDCD_NO_ERR;
}

int ldcd_driver_gestalt(const LanDiscCDState *st, uint32_t selector, uint32_t *out_val) {
    (void)st;
    if (!out_val) return LDCD_ERR_PARAM;
    switch (selector) {
        case LDCD_GESTALT_VERSION:
            *out_val = LDCD_DRIVER_VERSION;
            return LDCD_NO_ERR;
        case LDCD_GESTALT_DEVTYPE:
            *out_val = LDCD_DEVTYPE_CDROM; /* 'cdrm' — real CD-ROM */
            return LDCD_NO_ERR;
        case LDCD_GESTALT_MEDIATYPE:
            *out_val = LDCD_DEVTYPE_CDROM; /* 'cdrm' */
            return LDCD_NO_ERR;
        case LDCD_GESTALT_INTERFACE:
            *out_val = LDCD_INTERFACE_NET; /* 'net ' */
            return LDCD_NO_ERR;
        case LDCD_GESTALT_SYNC:
            *out_val = 1u;
            return LDCD_NO_ERR;
        case LDCD_GESTALT_BOOT:
            *out_val = 0u;
            return LDCD_NO_ERR;
        case LDCD_GESTALT_WIDE:
            *out_val = 1u; /* supports 64-bit ioWPosOffset */
            return LDCD_NO_ERR;
        case LDCD_GESTALT_PURGE:
            *out_val = 0u;
            return LDCD_NO_ERR;
        default:
            return LDCD_ERR_STATUS;
    }
}

int ldcd_read_toc(const LanDiscCDState *st, uint16_t toc_type, uint8_t start_track,
                  uint8_t *out_buf, uint16_t out_len) {
    uint8_t m, s, f;

    if (!st || !out_buf) return LDCD_ERR_PARAM;
    if (!st->mounted)    return LDCD_ERR_OFFLINE;

    if (st->leadout_msf[0] || st->leadout_msf[1] || st->leadout_msf[2]) {
        /* NetDrive leadout_msf order: [0]=frames, [1]=seconds, [2]=minutes */
        f = st->leadout_msf[0];
        s = st->leadout_msf[1];
        m = st->leadout_msf[2];
    } else {
        nd_lba_to_msf(st->cd_sectors, &m, &s, &f);
    }

    switch (toc_type) {
        case 1: /* First & last track numbers (BCD) */
            if (out_len < 2) return LDCD_ERR_PARAM;
            out_buf[0] = 0x01; /* Track 1 */
            out_buf[1] = 0x01; /* Last track 1 */
            if (out_len >= 4) {
                out_buf[2] = 0x00;
                out_buf[3] = 0x00;
            }
            return LDCD_NO_ERR;

        case 2: /* Lead-out address (BCD M:S:F) */
            if (out_len < 3) return LDCD_ERR_PARAM;
            out_buf[0] = nd_to_bcd(m);
            out_buf[1] = nd_to_bcd(s);
            out_buf[2] = nd_to_bcd(f);
            if (out_len >= 4) out_buf[3] = 0x00;
            return LDCD_NO_ERR;

        case 3: /* Track start addresses (4 bytes per track) */
            if (out_len < 4) return LDCD_ERR_PARAM;
            if (start_track <= 1) {
                /* Track 1: Data track (ADR=1, Control=4 -> 0x14), MSF 00:02:00 */
                out_buf[0] = 0x14;
                out_buf[1] = 0x00;
                out_buf[2] = 0x02;
                out_buf[3] = 0x00;
                if (out_len >= 8) {
                    /* Lead-out entry */
                    out_buf[4] = 0x14;
                    out_buf[5] = nd_to_bcd(m);
                    out_buf[6] = nd_to_bcd(s);
                    out_buf[7] = nd_to_bcd(f);
                }
                return LDCD_NO_ERR;
            }
            return LDCD_ERR_PARAM;

        default:
            return LDCD_ERR_CONTROL;
    }
}

void ldcd_fill_drv_status(const LanDiscCDState *st, int16_t drv_num, int16_t ref_num,
                          uint8_t out_22[22]) {
    memset(out_22, 0, 22);
    out_22[2] = 0x80;                         /* writeProt: read-only CD-ROM */
    out_22[3] = (st && st->mounted) ? 1 : 0;  /* diskInPlace */
    out_22[4] = 1;                            /* installed */
    out_22[5] = 0;                            /* sides */
    put_be16(out_22 + 10, 1);                 /* qType = 1 (32-bit dQDrvSz) */
    put_be16(out_22 + 12, (uint16_t)drv_num);
    put_be16(out_22 + 14, (uint16_t)ref_num);
}

uint32_t ldcd_drive_info(const LanDiscCDState *st) {
    (void)st;
    return 0x00000408u;
}

void ldcd_format_list(const LanDiscCDState *st, uint8_t out_8[8]) {
    memset(out_8, 0, 8);
    put_be32(out_8 + 0, ldcd_total_blocks_512(st));
    out_8[4] = 0x42;
}
