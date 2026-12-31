/*
 * test_ntdrv.c - Clean-room Linux C99 unit & loopback protocol tests for
 * CraZyP LanDisc Native Windows NT 4.0/2000/XP CD-ROM Driver.
 *
 * Also supports --live <host:port> <slot> to run an end-to-end iSCSI client
 * verification against a real LanDisc iSCSI server.
 */

#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <assert.h>
#include <unistd.h>
#include <pthread.h>
#include <sys/socket.h>
#include <netinet/in.h>
#include <arpa/inet.h>

#include "../shared/landisc_ioctl.h"
#include "../shared/scsi_util.h"
#include "../service/iscsi_client.h"

static int g_passed = 0;

#define CHECK(cond) do {     if (!(cond)) {         fprintf(stderr, "FAIL at %s:%d: %s\n", __FILE__, __LINE__, #cond);         exit(1);     }     g_passed++; } while (0)

static void test_struct_layout(void) {
    CHECK(sizeof(LANDISC_ATTACH_UNIT) == 8);
    CHECK(sizeof(LANDISC_UNIT_SELECT) == 4);
    CHECK(sizeof(LANDISC_SCSI_REQUEST) == 40);
    CHECK(sizeof(LANDISC_SCSI_RESPONSE) == 52);
}

static void test_cdb_builders(void) {
    uint8_t cdb[LANDISC_MAX_CDB];
    uint8_t len = 0;
    uint32_t sec_bytes = 0;

    ld_cdb_test_unit_ready(cdb, &len);
    CHECK(len == 6 && cdb[0] == 0x00);

    ld_cdb_inquiry(cdb, &len, 36);
    CHECK(len == 6 && cdb[0] == 0x12 && cdb[4] == 36);

    ld_cdb_read_capacity(cdb, &len);
    CHECK(len == 10 && cdb[0] == 0x25);

    ld_cdb_read10(cdb, &len, 0x00012345u, 16);
    CHECK(len == 10 && cdb[0] == 0x28);
    CHECK(ld_be32(&cdb[2]) == 0x00012345u);
    CHECK(ld_be16(&cdb[7]) == 16);

    CHECK(ld_cdb_read_cd(cdb, &len, 150, 2, LD_TRACK_MODE_CDDA, &sec_bytes) == 0);
    CHECK(len == 12 && cdb[0] == 0xBE && sec_bytes == 2352u);
    CHECK(ld_be32(&cdb[2]) == 150 && cdb[8] == 2 && cdb[9] == 0xF8u && cdb[10] == 0x00u);

    CHECK(ld_cdb_read_cd(cdb, &len, 300, 1, LD_TRACK_MODE_RAW_SUB, &sec_bytes) == 0);
    CHECK(sec_bytes == 2448u && cdb[10] == 0x01u);

    CHECK(ld_cdb_read_cd(cdb, &len, 300, 1, LD_TRACK_MODE_RAW_C2_SUB, &sec_bytes) == 0);
    CHECK(sec_bytes == 2352u + 294u + 96u && cdb[9] == 0xFAu && cdb[10] == 0x01u);

    CHECK(ld_cdb_read_cd(cdb, &len, 0, 1, 99, &sec_bytes) != 0);

    ld_cdb_read_toc(cdb, &len, 1, 2, 0, 804);
    CHECK(len == 10 && cdb[0] == 0x43 && cdb[1] == 0x02 && cdb[2] == 0x02 && ld_be16(&cdb[7]) == 804);

    ld_cdb_read_subchannel(cdb, &len, 1, 1, 1, 0, 48);
    CHECK(len == 10 && cdb[0] == 0x42 && cdb[1] == 0x02 && cdb[2] == 0x40 && cdb[3] == 0x01 && ld_be16(&cdb[7]) == 48);

    ld_cdb_start_stop(cdb, &len, 1, 0);
    CHECK(len == 6 && cdb[0] == 0x1B && cdb[4] == 0x02);

    ld_cdb_prevent_allow(cdb, &len, 1);
    CHECK(len == 6 && cdb[0] == 0x1E && cdb[4] == 0x01);
}

static void test_sense_mapping(void) {
    /* Fixed-format bad-EDC sector error: 03/11/05 with valid LBA = 850 */
    uint8_t bad_edc[18] = {
        0xF0, 0x00, 0x03,
        0x00, 0x00, 0x03, 0x52, /* LBA 850 */
        0x0A, 0x00, 0x00, 0x00, 0x00,
        0x11, 0x05, 0x00, 0x00, 0x00, 0x00
    };
    LANDISC_SENSE_INFO info;
    CHECK(ld_parse_sense(bad_edc, sizeof(bad_edc), &info) == 0);
    CHECK(info.ResponseCode == 0x70 && info.SenseKey == 0x03);
    CHECK(info.Asc == 0x11 && info.Ascq == 0x05);
    CHECK(info.InfoValid == 1 && info.Information == 850u);
    CHECK(ld_sense_to_ntstatus(LD_SCSI_STATUS_CHECK_CONDITION, bad_edc, sizeof(bad_edc)) == LD_NTSTATUS_DEVICE_DATA_ERROR);

    /* Medium not present: 02/3A/00 */
    uint8_t no_media[18] = { 0x70, 0, 0x02, 0,0,0,0, 10, 0,0,0,0, 0x3A, 0x00, 0,0,0,0 };
    CHECK(ld_sense_to_ntstatus(LD_SCSI_STATUS_CHECK_CONDITION, no_media, sizeof(no_media)) == LD_NTSTATUS_NO_MEDIA_IN_DEVICE);

    /* Unit attention media changed: 06/28/00 */
    uint8_t ua_changed[18] = { 0x70, 0, 0x06, 0,0,0,0, 10, 0,0,0,0, 0x28, 0x00, 0,0,0,0 };
    CHECK(ld_sense_to_ntstatus(LD_SCSI_STATUS_CHECK_CONDITION, ua_changed, sizeof(ua_changed)) == LD_NTSTATUS_VERIFY_REQUIRED);

    /* LBA out of range: 05/21/00 */
    uint8_t lba_oor[18] = { 0x70, 0, 0x05, 0,0,0,0, 10, 0,0,0,0, 0x21, 0x00, 0,0,0,0 };
    CHECK(ld_sense_to_ntstatus(LD_SCSI_STATUS_CHECK_CONDITION, lba_oor, sizeof(lba_oor)) == LD_NTSTATUS_INVALID_PARAMETER);

    /* Status GOOD */
    CHECK(ld_sense_to_ntstatus(LD_SCSI_STATUS_GOOD, NULL, 0) == LD_NTSTATUS_SUCCESS);
}

static void test_iqn_and_hostport(void) {
    char buf[256];
    char host[128];
    uint16_t port = 0;

    ld_iscsi_format_iqn("disc1", buf, sizeof(buf));
    CHECK(strcmp(buf, "iqn.2026-12.productions.crazyp.landisc:disc1") == 0);

    ld_iscsi_format_iqn("iqn.2026-12.example:custom", buf, sizeof(buf));
    CHECK(strcmp(buf, "iqn.2026-12.example:custom") == 0);

    CHECK(ld_iscsi_parse_hostport("192.168.1.50", host, sizeof(host), &port) == 0);
    CHECK(strcmp(host, "192.168.1.50") == 0 && port == 3260);

    CHECK(ld_iscsi_parse_hostport("landisc.local:13260", host, sizeof(host), &port) == 0);
    CHECK(strcmp(host, "landisc.local") == 0 && port == 13260);

    CHECK(ld_iscsi_parse_hostport("bad:99999", host, sizeof(host), &port) != 0);
}

/* ---- Minimal in-process RFC 3720 mock target for loopback testing ---- */

static int mock_recv_all(int s, uint8_t *buf, size_t n) {
    size_t got = 0;
    while (got < n) {
        ssize_t r = recv(s, buf + got, n - got, 0);
        if (r <= 0) return -1;
        got += (size_t)r;
    }
    return 0;
}

static int mock_send_pdu(int s, uint8_t bhs[48], const uint8_t *data, uint32_t dlen) {
    uint8_t zeros[4] = {0, 0, 0, 0};
    uint32_t pad = (4u - (dlen & 3u)) & 3u;
    bhs[5] = (uint8_t)((dlen >> 16) & 0xFFu);
    bhs[6] = (uint8_t)((dlen >> 8) & 0xFFu);
    bhs[7] = (uint8_t)(dlen & 0xFFu);
    if (send(s, bhs, 48, 0) != 48) return -1;
    if (dlen > 0 && send(s, data, dlen, 0) != (ssize_t)dlen) return -1;
    if (pad > 0 && send(s, zeros, pad, 0) != (ssize_t)pad) return -1;
    return 0;
}

typedef struct {
    int listen_fd;
    int max_conns;
} mock_srv_arg;

static void *mock_iscsi_thread(void *arg) {
    mock_srv_arg *cfg = (mock_srv_arg *)arg;
    int c;
    for (c = 0; c < cfg->max_conns; c++) {
        int fd = accept(cfg->listen_fd, NULL, NULL);
        uint32_t stat_sn = 0;
        if (fd < 0) break;

        for (;;) {
            uint8_t h[48], r[48], body[2048];
            uint32_t dlen, pad;
            uint8_t op;
            if (mock_recv_all(fd, h, 48) != 0) break;
            dlen = ((uint32_t)h[5] << 16) | ((uint32_t)h[6] << 8) | h[7];
            pad = (4u - (dlen & 3u)) & 3u;
            if (dlen > sizeof(body)) break;
            if (dlen > 0 && mock_recv_all(fd, body, dlen) != 0) break;
            if (pad > 0 && mock_recv_all(fd, body, pad) != 0) break;

            op = (uint8_t)(h[0] & 0x3Fu);
            memset(r, 0, sizeof(r));
            memcpy(&r[16], &h[16], 4); /* ITT */
            ld_put_be32(&r[24], stat_sn++);

            if (op == 0x03) { /* Login */
                r[0] = 0x23;
                r[1] = 0x83;
                memcpy(&r[8], &h[8], 6);
                mock_send_pdu(fd, r, NULL, 0);
            } else if (op == 0x04) { /* Text SendTargets */
                const char txt[] = "TargetName=iqn.2026-12.productions.crazyp.landisc:disc1\0"
                                   "TargetName=iqn.2026-12.productions.crazyp.landisc:disc2\0";
                r[0] = 0x24;
                r[1] = 0x80;
                mock_send_pdu(fd, r, (const uint8_t *)txt, (uint32_t)(sizeof(txt) - 1));
            } else if (op == 0x06) { /* Logout */
                r[0] = 0x26;
                r[1] = 0x80;
                mock_send_pdu(fd, r, NULL, 0);
                break;
            } else if (op == 0x01) { /* SCSI Command */
                const uint8_t *cdb = &h[32];
                if (cdb[0] == 0x28) { /* READ(10) */
                    uint32_t lba = ld_be32(&cdb[2]);
                    if (lba == 850u) {
                        /* Simulate SafeDisc bad-EDC sector 03/11/05 */
                        uint8_t sense_seg[20] = {
                            0x00, 0x12,
                            0xF0, 0x00, 0x03, 0x00, 0x00, 0x03, 0x52,
                            0x0A, 0x00, 0x00, 0x00, 0x00, 0x11, 0x05,
                            0x00, 0x00, 0x00, 0x00
                        };
                        r[0] = 0x21;
                        r[1] = 0x80;
                        r[3] = 0x02; /* CHECK CONDITION */
                        mock_send_pdu(fd, r, sense_seg, sizeof(sense_seg));
                    } else {
                        uint8_t sec[2048];
                        memset(sec, 0xA5, sizeof(sec));
                        sec[0] = (uint8_t)(lba & 0xFFu);
                        r[0] = 0x25; /* Data-In with S=1 */
                        r[1] = 0x81;
                        r[3] = 0x00;
                        mock_send_pdu(fd, r, sec, sizeof(sec));
                    }
                } else if (cdb[0] == 0xBE) { /* READ CD raw 2352 */
                    uint8_t raw[2352];
                    memset(raw, 0x5A, sizeof(raw));
                    /* Sync header */
                    raw[0] = 0x00;
                    memset(&raw[1], 0xFF, 10);
                    raw[11] = 0x00;
                    r[0] = 0x25;
                    r[1] = 0x81;
                    r[3] = 0x00;
                    mock_send_pdu(fd, r, raw, sizeof(raw));
                } else {
                    r[0] = 0x21;
                    r[1] = 0x80;
                    r[3] = 0x00;
                    mock_send_pdu(fd, r, NULL, 0);
                }
            }
        }
        close(fd);
    }
    return NULL;
}

static void test_iscsi_loopback(void) {
    struct sockaddr_in sin;
    socklen_t slen = sizeof(sin);
    int lfd = socket(AF_INET, SOCK_STREAM, 0);
    int yes = 1;
    pthread_t th;
    mock_srv_arg arg;
    uint16_t port;

    CHECK(lfd >= 0);
    setsockopt(lfd, SOL_SOCKET, SO_REUSEADDR, &yes, sizeof(yes));
    memset(&sin, 0, sizeof(sin));
    sin.sin_family = AF_INET;
    sin.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    sin.sin_port = 0;
    CHECK(bind(lfd, (struct sockaddr *)&sin, sizeof(sin)) == 0);
    CHECK(listen(lfd, 4) == 0);
    CHECK(getsockname(lfd, (struct sockaddr *)&sin, &slen) == 0);
    port = ntohs(sin.sin_port);

    arg.listen_fd = lfd;
    arg.max_conns = 2;
    CHECK(pthread_create(&th, NULL, mock_iscsi_thread, &arg) == 0);

    /* 1. Discovery */
    {
        char targets[8][256];
        int n = ld_iscsi_discover("127.0.0.1", port, 5000, targets, 8);
        CHECK(n == 2);
        CHECK(strcmp(targets[0], "iqn.2026-12.productions.crazyp.landisc:disc1") == 0);
        CHECK(strcmp(targets[1], "iqn.2026-12.productions.crazyp.landisc:disc2") == 0);
    }

    /* 2. Normal session: good READ(10), bad-EDC READ(10), raw READ CD (0xBE) */
    {
        LD_ISCSI_SESSION sess;
        LD_ISCSI_SCSI_RESULT res;
        uint8_t cdb[LANDISC_MAX_CDB];
        uint8_t cdb_len = 0;
        uint8_t sec[2048];
        uint8_t raw[2352];
        uint32_t sec_bytes = 0;

        CHECK(ld_iscsi_connect(&sess, "127.0.0.1", port, "disc1", 5000) == 0);

        /* Good sector LBA 16 */
        ld_cdb_read10(cdb, &cdb_len, 16, 1);
        CHECK(ld_iscsi_scsi_cmd(&sess, cdb, cdb_len, LANDISC_DIR_IN, NULL, 0, sec, sizeof(sec), &res) == 0);
        CHECK(res.scsi_status == LD_SCSI_STATUS_GOOD && res.data_in_len == 2048 && sec[0] == 16 && sec[1] == 0xA5);

        /* Bad-EDC sector LBA 850 -> CHECK CONDITION 03/11/05 -> STATUS_DEVICE_DATA_ERROR */
        ld_cdb_read10(cdb, &cdb_len, 850, 1);
        CHECK(ld_iscsi_scsi_cmd(&sess, cdb, cdb_len, LANDISC_DIR_IN, NULL, 0, sec, sizeof(sec), &res) == 0);
        CHECK(res.scsi_status == LD_SCSI_STATUS_CHECK_CONDITION && res.sense_len >= 14);
        CHECK(ld_sense_to_ntstatus(res.scsi_status, res.sense, res.sense_len) == LD_NTSTATUS_DEVICE_DATA_ERROR);
        {
            LANDISC_SENSE_INFO si;
            CHECK(ld_parse_sense(res.sense, res.sense_len, &si) == 0);
            CHECK(si.SenseKey == 0x03 && si.Asc == 0x11 && si.Ascq == 0x05 && si.Information == 850u);
        }

        /* Raw 2352-byte READ CD (0xBE) */
        CHECK(ld_cdb_read_cd(cdb, &cdb_len, 16, 1, LD_TRACK_MODE_CDDA, &sec_bytes) == 0);
        CHECK(ld_iscsi_scsi_cmd(&sess, cdb, cdb_len, LANDISC_DIR_IN, NULL, 0, raw, sizeof(raw), &res) == 0);
        CHECK(res.scsi_status == LD_SCSI_STATUS_GOOD && res.data_in_len == 2352);
        CHECK(raw[0] == 0x00 && raw[1] == 0xFF && raw[11] == 0x00);

        ld_iscsi_close(&sess);
    }

    pthread_join(th, NULL);
    close(lfd);
}

static int run_live_check(const char *addr, const char *slot) {
    char host[128];
    uint16_t port = 3260;
    char targets[16][256];
    LD_ISCSI_SESSION sess;
    LD_ISCSI_SCSI_RESULT res;
    uint8_t cdb[LANDISC_MAX_CDB];
    uint8_t cdb_len = 0;
    uint8_t buf[2352];
    uint32_t sec_bytes = 0;
    int n;

    if (ld_iscsi_parse_hostport(addr, host, sizeof(host), &port) != 0) {
        fprintf(stderr, "Invalid host:port: %s\n", addr);
        return 1;
    }

    n = ld_iscsi_discover(host, port, 5000, targets, 16);
    CHECK(n >= 1);

    CHECK(ld_iscsi_connect(&sess, host, port, slot, 5000) == 0);

    /* INQUIRY */
    ld_cdb_inquiry(cdb, &cdb_len, 36);
    CHECK(ld_iscsi_scsi_cmd(&sess, cdb, cdb_len, LANDISC_DIR_IN, NULL, 0, buf, 36, &res) == 0);
    CHECK(res.scsi_status == LD_SCSI_STATUS_GOOD && res.data_in_len >= 36 && (buf[0] & 0x1F) == 0x05);

    /* TEST UNIT READY (first may return UNIT ATTENTION 06/28/00, retry once) */
    ld_cdb_test_unit_ready(cdb, &cdb_len);
    CHECK(ld_iscsi_scsi_cmd(&sess, cdb, cdb_len, LANDISC_DIR_NONE, NULL, 0, NULL, 0, &res) == 0);
    if (res.scsi_status == LD_SCSI_STATUS_CHECK_CONDITION) {
        CHECK(ld_iscsi_scsi_cmd(&sess, cdb, cdb_len, LANDISC_DIR_NONE, NULL, 0, NULL, 0, &res) == 0);
    }
    CHECK(res.scsi_status == LD_SCSI_STATUS_GOOD);

    /* READ CAPACITY */
    ld_cdb_read_capacity(cdb, &cdb_len);
    CHECK(ld_iscsi_scsi_cmd(&sess, cdb, cdb_len, LANDISC_DIR_IN, NULL, 0, buf, 8, &res) == 0);
    CHECK(res.scsi_status == LD_SCSI_STATUS_GOOD && res.data_in_len == 8 && ld_be32(&buf[4]) == 2048u);

    /* READ TOC */
    ld_cdb_read_toc(cdb, &cdb_len, 1, 0, 0, 64);
    CHECK(ld_iscsi_scsi_cmd(&sess, cdb, cdb_len, LANDISC_DIR_IN, NULL, 0, buf, 64, &res) == 0);
    CHECK(res.scsi_status == LD_SCSI_STATUS_GOOD && res.data_in_len >= 12);

    /* READ(10) LBA 0 */
    ld_cdb_read10(cdb, &cdb_len, 0, 1);
    CHECK(ld_iscsi_scsi_cmd(&sess, cdb, cdb_len, LANDISC_DIR_IN, NULL, 0, buf, 2048, &res) == 0);
    CHECK(res.scsi_status == LD_SCSI_STATUS_GOOD && res.data_in_len == 2048);

    /* READ CD (0xBE) raw 2352-byte read LBA 0 */
    CHECK(ld_cdb_read_cd(cdb, &cdb_len, 0, 1, LD_TRACK_MODE_CDDA, &sec_bytes) == 0);
    CHECK(ld_iscsi_scsi_cmd(&sess, cdb, cdb_len, LANDISC_DIR_IN, NULL, 0, buf, 2352, &res) == 0);
    CHECK(res.scsi_status == LD_SCSI_STATUS_GOOD && res.data_in_len == 2352);

    /* READ SUB-CHANNEL (0x42) */
    ld_cdb_read_subchannel(cdb, &cdb_len, 1, 1, 1, 0, 16);
    CHECK(ld_iscsi_scsi_cmd(&sess, cdb, cdb_len, LANDISC_DIR_IN, NULL, 0, buf, 16, &res) == 0);
    CHECK(res.scsi_status == LD_SCSI_STATUS_GOOD && res.data_in_len >= 4);

    /* READ(10) bad-EDC sector LBA 2 -> must return CHECK CONDITION 03/11/05 with LBA 2 */
    ld_cdb_read10(cdb, &cdb_len, 2, 1);
    CHECK(ld_iscsi_scsi_cmd(&sess, cdb, cdb_len, LANDISC_DIR_IN, NULL, 0, buf, 2048, &res) == 0);
    CHECK(res.scsi_status == LD_SCSI_STATUS_CHECK_CONDITION && res.sense_len >= 14);
    CHECK(ld_sense_to_ntstatus(res.scsi_status, res.sense, res.sense_len) == LD_NTSTATUS_DEVICE_DATA_ERROR);
    {
        LANDISC_SENSE_INFO si;
        CHECK(ld_parse_sense(res.sense, res.sense_len, &si) == 0);
        CHECK(si.SenseKey == 0x03 && si.Asc == 0x11 && si.Ascq == 0x05 && si.Information == 2u);
    }

    ld_iscsi_close(&sess);
    printf("Live iSCSI integration checks passed (%d assertions)\n", g_passed);
    return 0;
}

int main(int argc, char **argv) {
    if (argc == 4 && strcmp(argv[1], "--live") == 0) {
        return run_live_check(argv[2], argv[3]);
    }
    test_struct_layout();
    test_cdb_builders();
    test_sense_mapping();
    test_iqn_and_hostport();
    test_iscsi_loopback();
    printf("All %d NT driver unit & protocol assertions passed.\n", g_passed);
    return 0;
}
