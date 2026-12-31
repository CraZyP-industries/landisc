/*
 * test_cd_driver.c - Host unit tests for LanDisc Classic Mac OS CD-ROM driver
 * MIT License - CraZyP Productions
 */

#include "cd_core.h"
#include "nd_proto.h"

#include <assert.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

/* ---- Mock NetDrive UDP server ---- */

typedef struct {
    int      loaded;
    uint32_t generation;
    uint16_t active_session;
    uint32_t cd_sectors;
    const uint8_t *image;
    size_t   image_len;
    int      drop_next; /* simulate dropped UDP packets for retry testing */
    int      tx_count;
} MockServer;

static int mock_udp(void *ctx,
                    uint32_t server_ip_be,
                    uint16_t server_port,
                    const uint8_t *req, size_t req_len,
                    uint8_t *resp, size_t resp_cap,
                    uint32_t timeout_ms) {
    MockServer *ms = (MockServer *)ctx;
    NdHeader h;
    size_t hlen;
    (void)server_ip_be;
    (void)server_port;
    (void)timeout_ms;

    ms->tx_count++;
    if (ms->drop_next > 0) {
        ms->drop_next--;
        return 0; /* simulate timeout */
    }

    assert(nd_parse_header(req, req_len, &h) == ND_OK);
    hlen = nd_header_len(h.version);
    assert(resp_cap >= hlen + 32);

    /* Copy request header into response */
    memcpy(resp, req, hlen);

    if (h.op == ND_OP_CONNECT) {
        if (!ms->loaded) {
            const char *err = "slot is empty";
            resp[7] = ND_RESULT_FAIL;
            memcpy(resp + hlen, err, strlen(err));
            return (int)(hlen + strlen(err));
        }
        ms->active_session++;
        if (ms->active_session < 32768) ms->active_session = 32768;
        nd_put_le16(resp + 2, ms->active_session);
        resp[7] = ND_RESULT_OK;
        /* Optical connect reply: size32(4), flags(2), cd_sectors(4), leadout_msf(4), size64(8) */
        nd_put_le32(resp + hlen + 0, (uint32_t)ms->image_len);
        nd_put_le16(resp + hlen + 4, ND_FLAG_READONLY);
        nd_put_le32(resp + hlen + 6, ms->cd_sectors);
        {
            uint8_t m, s, f;
            nd_lba_to_msf(ms->cd_sectors, &m, &s, &f);
            resp[hlen + 10] = f;
            resp[hlen + 11] = s;
            resp[hlen + 12] = m;
            resp[hlen + 13] = 0;
        }
        nd_put_le32(resp + hlen + 14, (uint32_t)ms->image_len);
        nd_put_le32(resp + hlen + 18, 0);
        return (int)(hlen + 22);
    }

    if (h.session != ms->active_session) {
        const char *err = "no such session";
        resp[7] = ND_RESULT_FAIL;
        memcpy(resp + hlen, err, strlen(err));
        return (int)(hlen + strlen(err));
    }

    if (h.op == ND_OP_DISCONNECT) {
        resp[7] = ND_RESULT_OK;
        memcpy(resp + hlen, "OK", 2);
        return (int)(hlen + 2);
    }

    if (h.op == ND_OP_MEDIA_STATUS) {
        resp[7] = ND_RESULT_OK;
        nd_put_le32(resp + hlen + 0, ms->generation);
        nd_put_le16(resp + hlen + 4,
                    (uint16_t)(ND_MEDIA_SLOT_BACKED | (ms->loaded ? ND_MEDIA_LOADED : 0)));
        nd_put_le32(resp + hlen + 6, ms->loaded ? ms->cd_sectors : 0);
        return (int)(hlen + 10);
    }

    if (h.op == ND_OP_READ) {
        size_t off = (size_t)h.start_lba * ND_BLOCK_SIZE;
        size_t len = (size_t)h.count * ND_BLOCK_SIZE;
        if (!ms->loaded) {
            const char *err = "medium ejected; reconnect";
            resp[7] = ND_RESULT_FAIL;
            memcpy(resp + hlen, err, strlen(err));
            return (int)(hlen + strlen(err));
        }
        if (off + len > ms->image_len || len > ND_MAX_PAYLOAD) {
            const char *err = "read out of bounds";
            resp[7] = ND_RESULT_FAIL;
            memcpy(resp + hlen, err, strlen(err));
            return (int)(hlen + strlen(err));
        }
        resp[7] = ND_RESULT_OK;
        memcpy(resp + hlen, ms->image + off, len);
        return (int)(hlen + len);
    }

    resp[7] = ND_RESULT_FAIL;
    return (int)hlen;
}

static void test_msf_and_bcd(void) {
    uint8_t m = 0, s = 0, f = 0;
    nd_lba_to_msf(0, &m, &s, &f);
    assert(m == 0 && s == 2 && f == 0); /* 150-frame pregap = 00:02:00 */

    nd_lba_to_msf(4500, &m, &s, &f); /* 4500 + 150 = 4650 frames = 62s = 01:02:00 */
    assert(m == 1 && s == 2 && f == 0);

    assert(nd_to_bcd(0) == 0x00);
    assert(nd_to_bcd(9) == 0x09);
    assert(nd_to_bcd(10) == 0x10);
    assert(nd_to_bcd(59) == 0x59);
    assert(nd_to_bcd(74) == 0x74);
}

static void test_packet_codec(void) {
    uint8_t buf[256];
    uint8_t mac[6] = {0x02, 0x11, 0x22, 0x33, 0x44, 0x55};
    size_t n;
    NdHeader h;

    n = nd_build_connect(buf, sizeof(buf), ND_PROTO_V3, 42, mac, "Classic Mac OS", "disc1");
    assert(n == ND_HEADER_V3_LEN + 6 + 44 + 6);
    assert(nd_parse_header(buf, n, &h) == ND_OK);
    assert(h.version == ND_PROTO_V3);
    assert(h.session == 0);
    assert(h.sequence == 42);
    assert(h.op == ND_OP_CONNECT);
    /* Verify optical clientType=2 and blockSize=512 at offset 16+6 */
    assert(nd_get_le16(buf + ND_HEADER_V3_LEN + 6) == ND_CLIENT_OPTICAL);
    assert(nd_get_le16(buf + ND_HEADER_V3_LEN + 8) == ND_BLOCK_SIZE);

    /* Oversized read (>2 blocks = >1024 bytes) must be rejected by builder */
    assert(nd_build_read(buf, sizeof(buf), ND_PROTO_V3, 32768, 43, 0, 3) == 0);
    assert(nd_build_read(buf, sizeof(buf), ND_PROTO_V3, 32768, 43, 0, 2) == ND_HEADER_V3_LEN + 6);
}

static void test_driver_gestalt_and_cd_metadata(void) {
    LanDiscCDState st;
    uint32_t val = 0;
    uint8_t drv_sts[22];
    uint8_t fmt[8];
    uint8_t toc[8];

    ldcd_init(&st, 0x7F000001u, 2002, "disc1", NULL, NULL);

    /* DriverGestalt must identify as CD-ROM ('cdrm'), not a plain disk */
    assert(ldcd_driver_gestalt(&st, LDCD_GESTALT_DEVTYPE, &val) == LDCD_NO_ERR);
    assert(val == LDCD_DEVTYPE_CDROM);
    assert(ldcd_driver_gestalt(&st, LDCD_GESTALT_MEDIATYPE, &val) == LDCD_NO_ERR);
    assert(val == LDCD_DEVTYPE_CDROM);
    assert(ldcd_driver_gestalt(&st, LDCD_GESTALT_INTERFACE, &val) == LDCD_NO_ERR);
    assert(val == LDCD_INTERFACE_NET);
    assert(ldcd_driver_gestalt(&st, LDCD_GESTALT_WIDE, &val) == LDCD_NO_ERR);
    assert(val == 1u);
    assert(ldcd_driver_gestalt(&st, LDCD_FOURCC('n','o','p','e'), &val) == LDCD_ERR_STATUS);

    /* DriveInfo: external/network + removable CD-ROM */
    assert(ldcd_drive_info(&st) == 0x00000408u);

    /* Empty drive: diskInPlace == 0, csReadTOC returns offLinErr */
    ldcd_fill_drv_status(&st, 8, -48, drv_sts);
    assert(drv_sts[2] == 0x80); /* writeProt */
    assert(drv_sts[3] == 0);    /* diskInPlace */
    assert(drv_sts[4] == 1);    /* installed */
    assert(ldcd_read_toc(&st, 1, 1, toc, sizeof(toc)) == LDCD_ERR_OFFLINE);

    /* Simulate loaded 4500-sector disc */
    st.mounted = 1;
    st.cd_sectors = 4500;
    ldcd_fill_drv_status(&st, 8, -48, drv_sts);
    assert(drv_sts[3] == 1);

    ldcd_format_list(&st, fmt);
    /* 4500 * 4 = 18000 = 0x00004650 */
    assert(fmt[0] == 0x00 && fmt[1] == 0x00 && fmt[2] == 0x46 && fmt[3] == 0x50);
    assert(fmt[4] == 0x42);

    assert(ldcd_read_toc(&st, 1, 1, toc, 4) == LDCD_NO_ERR);
    assert(toc[0] == 0x01 && toc[1] == 0x01);

    assert(ldcd_read_toc(&st, 2, 1, toc, 4) == LDCD_NO_ERR);
    assert(toc[0] == 0x01 && toc[1] == 0x02 && toc[2] == 0x00); /* 01:02:00 BCD */

    assert(ldcd_read_toc(&st, 3, 1, toc, 8) == LDCD_NO_ERR);
    assert(toc[0] == 0x14 && toc[1] == 0x00 && toc[2] == 0x02 && toc[3] == 0x00);
    assert(toc[4] == 0x14 && toc[5] == 0x01 && toc[6] == 0x02 && toc[7] == 0x00);
}

static void test_mount_read_retry_swap_eject(void) {
    uint8_t disc_a[8192];
    uint8_t disc_b[4096];
    uint8_t rbuf[8192];
    uint32_t actual = 0;
    size_t i;
    MockServer ms;
    LanDiscCDState st;

    for (i = 0; i < sizeof(disc_a); i++) disc_a[i] = (uint8_t)((i * 37u + 11u) & 0xFFu);
    for (i = 0; i < sizeof(disc_b); i++) disc_b[i] = (uint8_t)((i * 53u + 7u) & 0xFFu);

    memset(&ms, 0, sizeof(ms));
    ms.loaded = 1;
    ms.generation = 1;
    ms.cd_sectors = 4; /* 4 * 2048 = 8192 */
    ms.image = disc_a;
    ms.image_len = sizeof(disc_a);

    ldcd_init(&st, 0x7F000001u, 2002, "disc1", mock_udp, &ms);
    assert(ldcd_mount(&st) == LDCD_NO_ERR);
    assert(st.mounted == 1);
    assert(st.generation == 1);
    assert(ldcd_total_blocks_512(&st) == 16);

    /* Full 8192-byte read (spans 8 x 1024-byte UDP packets) with a simulated packet drop */
    ms.drop_next = 1;
    memset(rbuf, 0, sizeof(rbuf));
    assert(ldcd_read_bytes(&st, 0, sizeof(disc_a), rbuf, &actual) == LDCD_NO_ERR);
    assert(actual == sizeof(disc_a));
    assert(memcmp(rbuf, disc_a, sizeof(disc_a)) == 0);

    /* Unaligned read must be rejected */
    assert(ldcd_read_bytes(&st, 100, 512, rbuf, &actual) == LDCD_ERR_PARAM);

    /* Poll with no change */
    assert(ldcd_poll_media(&st) == LDCD_POLL_UNCHANGED);

    /* Server-side hot-swap to disc B (generation 2) */
    ms.generation = 2;
    ms.cd_sectors = 2;
    ms.image = disc_b;
    ms.image_len = sizeof(disc_b);

    assert(ldcd_poll_media(&st) == LDCD_POLL_CHANGED);
    assert(st.mounted == 1);
    assert(st.generation == 2);
    assert(ldcd_total_blocks_512(&st) == 8);

    memset(rbuf, 0, sizeof(rbuf));
    assert(ldcd_read_bytes(&st, 0, sizeof(disc_b), rbuf, &actual) == LDCD_NO_ERR);
    assert(actual == sizeof(disc_b));
    assert(memcmp(rbuf, disc_b, sizeof(disc_b)) == 0);

    /* Server-side eject */
    ms.loaded = 0;
    ms.generation = 3;
    assert(ldcd_poll_media(&st) == LDCD_POLL_EJECTED);
    assert(st.mounted == 0);
    assert(ldcd_read_bytes(&st, 0, 512, rbuf, &actual) == LDCD_ERR_OFFLINE);

    /* Server-side reload */
    ms.loaded = 1;
    ms.generation = 4;
    assert(ldcd_poll_media(&st) == LDCD_POLL_INSERTED);
    assert(st.mounted == 1);
    assert(st.generation == 4);

    assert(ldcd_eject(&st) == LDCD_NO_ERR);
    assert(st.mounted == 0);
}

int main(void) {
    test_msf_and_bcd();
    test_packet_codec();
    test_driver_gestalt_and_cd_metadata();
    test_mount_read_retry_swap_eject();
    printf("test_cd_driver: all unit tests passed\n");
    return 0;
}
