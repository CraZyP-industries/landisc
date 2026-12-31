/*
 * nd_proto.c - Clean-room mTCP NetDrive UDP v2/v3 optical protocol codec
 * MIT License - CraZyP Productions
 */

#include "nd_proto.h"
#include <string.h>

uint16_t nd_get_le16(const uint8_t *p) {
    return (uint16_t)((uint16_t)p[0] | ((uint16_t)p[1] << 8));
}

uint32_t nd_get_le32(const uint8_t *p) {
    return (uint32_t)p[0]
         | ((uint32_t)p[1] << 8)
         | ((uint32_t)p[2] << 16)
         | ((uint32_t)p[3] << 24);
}

uint64_t nd_get_le64(const uint8_t *p) {
    uint64_t lo = (uint64_t)nd_get_le32(p);
    uint64_t hi = (uint64_t)nd_get_le32(p + 4);
    return lo | (hi << 32);
}

void nd_put_le16(uint8_t *p, uint16_t v) {
    p[0] = (uint8_t)(v & 0xFFu);
    p[1] = (uint8_t)((v >> 8) & 0xFFu);
}

void nd_put_le32(uint8_t *p, uint32_t v) {
    p[0] = (uint8_t)(v & 0xFFu);
    p[1] = (uint8_t)((v >> 8) & 0xFFu);
    p[2] = (uint8_t)((v >> 16) & 0xFFu);
    p[3] = (uint8_t)((v >> 24) & 0xFFu);
}

void nd_lba_to_msf(uint32_t lba2048, uint8_t *min, uint8_t *sec, uint8_t *frame) {
    uint32_t total = lba2048 + 150u; /* Standard 2-second (150-frame) CD pregap */
    uint32_t f = total % 75u;
    uint32_t s = (total / 75u) % 60u;
    uint32_t m = total / (75u * 60u);
    if (m > 99u) m = 99u;
    if (min)   *min   = (uint8_t)m;
    if (sec)   *sec   = (uint8_t)s;
    if (frame) *frame = (uint8_t)f;
}

uint8_t nd_to_bcd(uint8_t val) {
    if (val > 99u) val = 99u;
    return (uint8_t)(((val / 10u) << 4) | (val % 10u));
}

size_t nd_header_len(uint16_t version) {
    return (version >= ND_PROTO_V3) ? ND_HEADER_V3_LEN : ND_HEADER_V2_LEN;
}

static void write_header(uint8_t *buf, const NdHeader *h) {
    nd_put_le16(buf + 0, h->version);
    nd_put_le16(buf + 2, h->session);
    nd_put_le16(buf + 4, h->sequence);
    buf[6] = h->op;
    buf[7] = h->result;
    nd_put_le32(buf + 8, h->start_lba);
    nd_put_le16(buf + 12, h->count);
    if (h->version >= ND_PROTO_V3) {
        nd_put_le16(buf + 14, h->cmd_ext);
    }
}

int nd_parse_header(const uint8_t *buf, size_t len, NdHeader *out) {
    uint16_t ver;
    if (!buf || !out || len < ND_HEADER_V2_LEN) {
        return ND_ERR_SHORT;
    }
    ver = nd_get_le16(buf + 0);
    if (ver >= ND_PROTO_V3 && len < ND_HEADER_V3_LEN) {
        return ND_ERR_SHORT;
    }
    out->version   = ver;
    out->session   = nd_get_le16(buf + 2);
    out->sequence  = nd_get_le16(buf + 4);
    out->op        = buf[6];
    out->result    = buf[7];
    out->start_lba = nd_get_le32(buf + 8);
    out->count     = nd_get_le16(buf + 12);
    out->cmd_ext   = (ver >= ND_PROTO_V3) ? nd_get_le16(buf + 14) : 0;
    return ND_OK;
}

size_t nd_build_connect(uint8_t *buf, size_t cap,
                        uint16_t version, uint16_t seq,
                        const uint8_t mac[6],
                        const char *os_name,
                        const char *image_name) {
    NdHeader h;
    size_t hlen, img_len, total, off, os_len;

    if (!buf || !image_name || image_name[0] == '\0') {
        return 0;
    }
    if (version < ND_PROTO_V2) {
        version = ND_PROTO_V2;
    }
    hlen = nd_header_len(version);
    img_len = strlen(image_name);
    if (img_len > 255) {
        img_len = 255;
    }
    total = hlen + 6 + 44 + img_len + 1;
    if (cap < total) {
        return 0;
    }

    memset(&h, 0, sizeof(h));
    h.version  = version;
    h.session  = 0;
    h.sequence = seq;
    h.op       = ND_OP_CONNECT;
    h.result   = 0;
    write_header(buf, &h);

    off = hlen;
    if (mac) {
        memcpy(buf + off, mac, 6);
    } else {
        memset(buf + off, 0, 6);
    }
    off += 6;

    nd_put_le16(buf + off, ND_CLIENT_OPTICAL);
    nd_put_le16(buf + off + 2, ND_BLOCK_SIZE);
    memset(buf + off + 4, 0, 40);
    if (os_name) {
        os_len = strlen(os_name);
        if (os_len > 39) os_len = 39;
        memcpy(buf + off + 4, os_name, os_len);
    }
    off += 44;

    memcpy(buf + off, image_name, img_len);
    buf[off + img_len] = '\0';
    return total;
}

size_t nd_build_read(uint8_t *buf, size_t cap,
                     uint16_t version, uint16_t session, uint16_t seq,
                     uint32_t start_lba512, uint16_t block_count) {
    NdHeader h;
    size_t hlen, total;

    if (!buf || block_count == 0 || block_count > ND_MAX_BLOCKS_PER_PKT) {
        return 0;
    }
    hlen = nd_header_len(version);
    total = hlen + ((version >= ND_PROTO_V3) ? 6 : 0);
    if (cap < total) {
        return 0;
    }

    memset(&h, 0, sizeof(h));
    h.version   = version;
    h.session   = session;
    h.sequence  = seq;
    h.op        = ND_OP_READ;
    h.result    = 0;
    h.start_lba = start_lba512;
    h.count     = block_count;
    write_header(buf, &h);

    if (version >= ND_PROTO_V3) {
        memset(buf + hlen, 0, 6);
    }
    return total;
}

size_t nd_build_media_status(uint8_t *buf, size_t cap,
                             uint16_t version, uint16_t session, uint16_t seq) {
    NdHeader h;
    size_t hlen = nd_header_len(version);
    if (!buf || cap < hlen) {
        return 0;
    }
    memset(&h, 0, sizeof(h));
    h.version  = version;
    h.session  = session;
    h.sequence = seq;
    h.op       = ND_OP_MEDIA_STATUS;
    write_header(buf, &h);
    return hlen;
}

size_t nd_build_disconnect(uint8_t *buf, size_t cap,
                           uint16_t version, uint16_t session, uint16_t seq) {
    NdHeader h;
    size_t hlen = nd_header_len(version);
    if (!buf || cap < hlen) {
        return 0;
    }
    memset(&h, 0, sizeof(h));
    h.version  = version;
    h.session  = session;
    h.sequence = seq;
    h.op       = ND_OP_DISCONNECT;
    write_header(buf, &h);
    return hlen;
}

static int contains_substr(const uint8_t *hay, size_t hay_len, const char *needle) {
    size_t nlen = strlen(needle);
    size_t i, j;
    if (nlen == 0 || hay_len < nlen) return 0;
    for (i = 0; i + nlen <= hay_len; i++) {
        for (j = 0; j < nlen; j++) {
            uint8_t c = hay[i + j];
            if (c >= 'A' && c <= 'Z') c = (uint8_t)(c - 'A' + 'a');
            if (c != (uint8_t)needle[j]) break;
        }
        if (j == nlen) return 1;
    }
    return 0;
}

static void copy_err(const uint8_t *payload, size_t plen, char *err_msg, size_t err_cap) {
    size_t n;
    if (!err_msg || err_cap == 0) return;
    n = (plen < err_cap - 1) ? plen : (err_cap - 1);
    if (n > 0) memcpy(err_msg, payload, n);
    err_msg[n] = '\0';
}

int nd_classify_error(const uint8_t *msg, size_t msg_len) {
    if (!msg || msg_len == 0) return ND_ERR_SERVER_FAIL;
    if (contains_substr(msg, msg_len, "medium changed")) return ND_ERR_MEDIUM_CHANGED;
    if (contains_substr(msg, msg_len, "medium ejected")) return ND_ERR_MEDIUM_EJECTED;
    if (contains_substr(msg, msg_len, "no such session")) return ND_ERR_SESSION;
    return ND_ERR_SERVER_FAIL;
}

int nd_parse_connect_reply(const uint8_t *buf, size_t len,
                           uint16_t expected_seq,
                           NdConnectReply *out,
                           char *err_msg, size_t err_cap) {
    NdHeader h;
    size_t hlen, plen;
    const uint8_t *p;
    int rc;

    if (err_msg && err_cap > 0) err_msg[0] = '\0';
    rc = nd_parse_header(buf, len, &h);
    if (rc != ND_OK) return rc;
    if (h.op != ND_OP_CONNECT) return ND_ERR_INVALID;
    if (h.sequence != expected_seq) return ND_ERR_SEQ_MISMATCH;

    hlen = nd_header_len(h.version);
    p = buf + hlen;
    plen = len - hlen;

    if (h.result != ND_RESULT_OK) {
        copy_err(p, plen, err_msg, err_cap);
        return nd_classify_error(p, plen);
    }

    if (plen < 22) return ND_ERR_SHORT;
    if (out) {
        out->session        = h.session;
        out->size32         = nd_get_le32(p + 0);
        out->flags          = nd_get_le16(p + 4);
        out->cd_sectors     = nd_get_le32(p + 6);
        out->leadout_msf[0] = p[10];
        out->leadout_msf[1] = p[11];
        out->leadout_msf[2] = p[12];
        out->leadout_msf[3] = p[13];
        out->size64         = nd_get_le64(p + 14);
    }
    return ND_OK;
}

int nd_parse_read_reply(const uint8_t *buf, size_t len,
                        uint16_t expected_session, uint16_t expected_seq,
                        uint16_t expected_blocks,
                        uint8_t *out_data, size_t out_cap,
                        size_t *out_bytes,
                        char *err_msg, size_t err_cap) {
    NdHeader h;
    size_t hlen, plen, want_bytes;
    const uint8_t *p;
    int rc;

    if (err_msg && err_cap > 0) err_msg[0] = '\0';
    if (out_bytes) *out_bytes = 0;

    rc = nd_parse_header(buf, len, &h);
    if (rc != ND_OK) return rc;
    if (h.op != ND_OP_READ) return ND_ERR_INVALID;
    if (h.session != expected_session) return ND_ERR_SESSION;
    if (h.sequence != expected_seq) return ND_ERR_SEQ_MISMATCH;

    hlen = nd_header_len(h.version);
    p = buf + hlen;
    plen = len - hlen;

    if (h.result != ND_RESULT_OK) {
        copy_err(p, plen, err_msg, err_cap);
        return nd_classify_error(p, plen);
    }

    want_bytes = (size_t)expected_blocks * ND_BLOCK_SIZE;
    if (plen < want_bytes) return ND_ERR_SHORT;
    if (out_data && out_cap < want_bytes) return ND_ERR_INVALID;
    if (out_data) {
        memcpy(out_data, p, want_bytes);
    }
    if (out_bytes) *out_bytes = want_bytes;
    return ND_OK;
}

int nd_parse_media_status_reply(const uint8_t *buf, size_t len,
                                uint16_t expected_session, uint16_t expected_seq,
                                NdMediaStatusReply *out,
                                char *err_msg, size_t err_cap) {
    NdHeader h;
    size_t hlen, plen;
    const uint8_t *p;
    int rc;

    if (err_msg && err_cap > 0) err_msg[0] = '\0';
    rc = nd_parse_header(buf, len, &h);
    if (rc != ND_OK) return rc;
    if (h.op != ND_OP_MEDIA_STATUS) return ND_ERR_INVALID;
    if (h.session != expected_session) return ND_ERR_SESSION;
    if (h.sequence != expected_seq) return ND_ERR_SEQ_MISMATCH;

    hlen = nd_header_len(h.version);
    p = buf + hlen;
    plen = len - hlen;

    if (h.result != ND_RESULT_OK) {
        copy_err(p, plen, err_msg, err_cap);
        return nd_classify_error(p, plen);
    }

    if (plen < 10) return ND_ERR_SHORT;
    if (out) {
        out->generation   = nd_get_le32(p + 0);
        out->flags        = nd_get_le16(p + 4);
        out->sector_count = nd_get_le32(p + 6);
    }
    return ND_OK;
}
