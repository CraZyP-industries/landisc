/*
 * iscsi9x_client.c - Clean-room RFC 3720 iSCSI Initiator Client (POSIX & Win9x)
 */

#include "iscsi9x_client.h"
#include "../shared/scsi9x_util.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#ifdef _WIN32
#define LD9X_CLOSESOCK(s) closesocket(s)
#else
#include <unistd.h>
#include <sys/types.h>
#include <sys/socket.h>
#include <sys/time.h>
#include <netdb.h>
#include <netinet/in.h>
#include <netinet/tcp.h>
#include <arpa/inet.h>
#define LD9X_CLOSESOCK(s) close(s)
#endif

#define ISCSI_OP_NOP_OUT    0x00u
#define ISCSI_OP_SCSI_CMD   0x01u
#define ISCSI_OP_LOGIN_REQ  0x03u
#define ISCSI_OP_TEXT_REQ   0x04u
#define ISCSI_OP_LOGOUT_REQ 0x06u

#define ISCSI_OP_NOP_IN     0x20u
#define ISCSI_OP_SCSI_RESP  0x21u
#define ISCSI_OP_LOGIN_RESP 0x23u
#define ISCSI_OP_TEXT_RESP  0x24u
#define ISCSI_OP_DATA_IN    0x25u
#define ISCSI_OP_LOGOUT_RSP 0x26u

int ld9x_iscsi_net_init(void) {
#ifdef _WIN32
    WSADATA wsa;
    /* Request Winsock 1.1 so Windows 95 OSR1 works without Winsock 2 update */
    return (WSAStartup(MAKEWORD(1, 1), &wsa) == 0) ? 0 : -1;
#else
    return 0;
#endif
}

void ld9x_iscsi_net_cleanup(void) {
#ifdef _WIN32
    WSACleanup();
#endif
}

void ld9x_iscsi_format_iqn(const char *slot_or_iqn, char *out, size_t out_sz) {
    if (!out || out_sz == 0) return;
    if (!slot_or_iqn || slot_or_iqn[0] == '\0') {
        out[0] = '\0';
        return;
    }
    if (strncmp(slot_or_iqn, "iqn.", 4) == 0) {
        snprintf(out, out_sz, "%s", slot_or_iqn);
    } else {
        snprintf(out, out_sz, "%s:%s", LANDISC9X_ISCSI_IQN_PREFIX, slot_or_iqn);
    }
}

int ld9x_iscsi_parse_hostport(const char *addr, char *host_out, size_t host_sz, uint16_t *port_out) {
    const char *colon;
    size_t hlen;
    unsigned long p;

    if (!addr || !host_out || host_sz == 0 || !port_out || addr[0] == '\0') return -1;
    *port_out = (uint16_t)LANDISC9X_ISCSI_DEFAULT_PORT;
    colon = strrchr(addr, ':');
    if (colon != NULL) {
        char *endp = NULL;
        hlen = (size_t)(colon - addr);
        if (hlen == 0 || hlen >= host_sz) return -1;
        memcpy(host_out, addr, hlen);
        host_out[hlen] = '\0';
        p = strtoul(colon + 1, &endp, 10);
        if (!endp || *endp != '\0' || p == 0 || p > 65535ul) return -1;
        *port_out = (uint16_t)p;
    } else {
        hlen = strlen(addr);
        if (hlen >= host_sz) return -1;
        memcpy(host_out, addr, hlen + 1);
    }
    return 0;
}

static void sock_tune(ld9x_sock_t s, int timeout_ms) {
#ifdef _WIN32
    DWORD tv = (DWORD)(timeout_ms > 0 ? timeout_ms : 15000);
    BOOL nodelay = TRUE;
    setsockopt(s, SOL_SOCKET, SO_RCVTIMEO, (const char *)&tv, sizeof(tv));
    setsockopt(s, SOL_SOCKET, SO_SNDTIMEO, (const char *)&tv, sizeof(tv));
    setsockopt(s, IPPROTO_TCP, TCP_NODELAY, (const char *)&nodelay, sizeof(nodelay));
#else
    struct timeval tv;
    int nodelay = 1;
    int ms = (timeout_ms > 0) ? timeout_ms : 15000;
    tv.tv_sec = ms / 1000;
    tv.tv_usec = (ms % 1000) * 1000;
    setsockopt(s, SOL_SOCKET, SO_RCVTIMEO, &tv, sizeof(tv));
    setsockopt(s, SOL_SOCKET, SO_SNDTIMEO, &tv, sizeof(tv));
    setsockopt(s, IPPROTO_TCP, TCP_NODELAY, &nodelay, sizeof(nodelay));
#endif
}

static ld9x_sock_t tcp_open(const char *host, uint16_t port, int timeout_ms) {
    struct sockaddr_in sin;
    ld9x_sock_t s;
    unsigned long ip;

    memset(&sin, 0, sizeof(sin));
    sin.sin_family = AF_INET;
    sin.sin_port = htons(port);

    ip = inet_addr(host);
    if (ip != INADDR_NONE) {
        sin.sin_addr.s_addr = ip;
    } else {
        struct hostent *he = gethostbyname(host);
        if (!he || !he->h_addr_list || !he->h_addr_list[0]) return LD9X_INVALID_SOCK;
        memcpy(&sin.sin_addr, he->h_addr_list[0], sizeof(sin.sin_addr));
    }

    s = socket(AF_INET, SOCK_STREAM, IPPROTO_TCP);
    if (s == LD9X_INVALID_SOCK) return LD9X_INVALID_SOCK;
    sock_tune(s, timeout_ms);
    if (connect(s, (struct sockaddr *)&sin, sizeof(sin)) != 0) {
        LD9X_CLOSESOCK(s);
        return LD9X_INVALID_SOCK;
    }
    return s;
}

static int send_all(ld9x_sock_t s, const uint8_t *buf, size_t len) {
    size_t sent = 0;
    while (sent < len) {
        int n = send(s, (const char *)(buf + sent), (int)(len - sent), 0);
        if (n <= 0) return -1;
        sent += (size_t)n;
    }
    return 0;
}

static int recv_all(ld9x_sock_t s, uint8_t *buf, size_t len) {
    size_t got = 0;
    while (got < len) {
        int n = recv(s, (char *)(buf + got), (int)(len - got), 0);
        if (n <= 0) return -1;
        got += (size_t)n;
    }
    return 0;
}

static int send_pdu(ld9x_sock_t s, uint8_t bhs[48], const uint8_t *data, uint32_t dlen) {
    static const uint8_t zeros[4] = {0, 0, 0, 0};
    uint32_t pad = (4u - (dlen & 3u)) & 3u;
    bhs[4] = 0;
    bhs[5] = (uint8_t)((dlen >> 16) & 0xFFu);
    bhs[6] = (uint8_t)((dlen >> 8) & 0xFFu);
    bhs[7] = (uint8_t)(dlen & 0xFFu);
    if (send_all(s, bhs, 48) != 0) return -1;
    if (dlen > 0 && data) {
        if (send_all(s, data, dlen) != 0) return -1;
        if (pad > 0 && send_all(s, zeros, pad) != 0) return -1;
    }
    return 0;
}

static int recv_pdu(ld9x_sock_t s, uint8_t bhs[48], uint8_t *data_buf, uint32_t cap, uint32_t *out_len) {
    uint32_t ahs, dlen, pad;
    uint8_t discard[256];
    if (recv_all(s, bhs, 48) != 0) return -1;
    ahs = (uint32_t)bhs[4] * 4u;
    while (ahs > 0) {
        uint32_t c = (ahs > sizeof(discard)) ? (uint32_t)sizeof(discard) : ahs;
        if (recv_all(s, discard, c) != 0) return -1;
        ahs -= c;
    }
    dlen = ((uint32_t)bhs[5] << 16) | ((uint32_t)bhs[6] << 8) | (uint32_t)bhs[7];
    pad = (4u - (dlen & 3u)) & 3u;
    if (dlen > 0) {
        uint32_t keep = (data_buf && dlen <= cap) ? dlen : (data_buf ? cap : 0u);
        uint32_t skip = dlen - keep;
        if (keep > 0 && recv_all(s, data_buf, keep) != 0) return -1;
        while (skip > 0) {
            uint32_t c = (skip > sizeof(discard)) ? (uint32_t)sizeof(discard) : skip;
            if (recv_all(s, discard, c) != 0) return -1;
            skip -= c;
        }
    }
    if (pad > 0 && recv_all(s, discard, pad) != 0) return -1;
    if (out_len) *out_len = dlen;
    return 0;
}

static size_t append_kv(uint8_t *buf, size_t cap, size_t off, const char *kv) {
    size_t n = strlen(kv) + 1;
    if (off + n > cap) return off;
    memcpy(buf + off, kv, n);
    return off + n;
}

static int perform_login(LD9X_ISCSI_SESSION *sess, int is_discovery) {
    uint8_t bhs[48], resp_bhs[48], req_data[1024], resp_data[1024];
    uint32_t resp_len = 0;
    size_t off = 0;
    char kv[320];

    memset(bhs, 0, sizeof(bhs));
    bhs[0] = 0x40u | ISCSI_OP_LOGIN_REQ;
    bhs[1] = 0x80u | 0x03u;
    memcpy(&bhs[8], sess->isid, 6);
    ld9x_put_be32(&bhs[16], sess->next_itt++);
    ld9x_put_be16(&bhs[20], 1);
    ld9x_put_be32(&bhs[24], sess->cmd_sn);
    ld9x_put_be32(&bhs[28], sess->exp_stat_sn);

    snprintf(kv, sizeof(kv), "InitiatorName=%s", sess->initiator_iqn);
    off = append_kv(req_data, sizeof(req_data), off, kv);
    off = append_kv(req_data, sizeof(req_data), off, "AuthMethod=None");
    off = append_kv(req_data, sizeof(req_data), off, "HeaderDigest=None");
    off = append_kv(req_data, sizeof(req_data), off, "DataDigest=None");
    off = append_kv(req_data, sizeof(req_data), off, "MaxRecvDataSegmentLength=262144");
    if (is_discovery) {
        off = append_kv(req_data, sizeof(req_data), off, "SessionType=Discovery");
    } else {
        off = append_kv(req_data, sizeof(req_data), off, "SessionType=Normal");
        snprintf(kv, sizeof(kv), "TargetName=%s", sess->target_iqn);
        off = append_kv(req_data, sizeof(req_data), off, kv);
        off = append_kv(req_data, sizeof(req_data), off, "InitialR2T=Yes");
        off = append_kv(req_data, sizeof(req_data), off, "ImmediateData=Yes");
    }

    if (send_pdu(sess->sock, bhs, req_data, (uint32_t)off) != 0) return -1;
    if (recv_pdu(sess->sock, resp_bhs, resp_data, sizeof(resp_data), &resp_len) != 0) return -1;
    if ((resp_bhs[0] & 0x3Fu) != ISCSI_OP_LOGIN_RESP || resp_bhs[36] != 0) return -2;

    sess->exp_stat_sn = ld9x_be32(&resp_bhs[24]) + 1u;
    return 0;
}

int ld9x_iscsi_connect(LD9X_ISCSI_SESSION *sess, const char *host, uint16_t port,
                       const char *slot_or_iqn, int timeout_ms) {
    if (!sess || !host || !slot_or_iqn) return -1;
    memset(sess, 0, sizeof(*sess));
    sess->sock = LD9X_INVALID_SOCK;
    snprintf(sess->host, sizeof(sess->host), "%s", host);
    sess->port = port ? port : (uint16_t)LANDISC9X_ISCSI_DEFAULT_PORT;
    ld9x_iscsi_format_iqn(slot_or_iqn, sess->target_iqn, sizeof(sess->target_iqn));
    snprintf(sess->initiator_iqn, sizeof(sess->initiator_iqn),
             "iqn.2026-12.productions.crazyp.landisc:win9x-vxd");
    sess->isid[0] = 0x40;
    sess->isid[3] = 0x95;
    sess->isid[5] = 0x01;
    sess->cmd_sn = 1;
    sess->next_itt = 1;

    sess->sock = tcp_open(sess->host, sess->port, timeout_ms);
    if (sess->sock == LD9X_INVALID_SOCK) return -1;
    if (perform_login(sess, 0) != 0) {
        LD9X_CLOSESOCK(sess->sock);
        sess->sock = LD9X_INVALID_SOCK;
        return -2;
    }
    sess->connected = 1;
    return 0;
}

void ld9x_iscsi_close(LD9X_ISCSI_SESSION *sess) {
    if (!sess) return;
    if (sess->sock != LD9X_INVALID_SOCK) {
        if (sess->connected) {
            uint8_t bhs[48], resp[48];
            uint32_t dlen = 0;
            memset(bhs, 0, sizeof(bhs));
            bhs[0] = 0x40u | ISCSI_OP_LOGOUT_REQ;
            bhs[1] = 0x80u;
            ld9x_put_be32(&bhs[16], sess->next_itt++);
            ld9x_put_be32(&bhs[24], sess->cmd_sn);
            ld9x_put_be32(&bhs[28], sess->exp_stat_sn);
            if (send_pdu(sess->sock, bhs, NULL, 0) == 0) {
                (void)recv_pdu(sess->sock, resp, NULL, 0, &dlen);
            }
        }
        LD9X_CLOSESOCK(sess->sock);
        sess->sock = LD9X_INVALID_SOCK;
    }
    sess->connected = 0;
}

int ld9x_iscsi_scsi_cmd(LD9X_ISCSI_SESSION *sess,
                        const uint8_t *cdb, uint8_t cdb_len,
                        uint32_t data_dir,
                        const uint8_t *data_out, uint32_t data_out_len,
                        uint8_t *data_in, uint32_t data_in_max,
                        LD9X_ISCSI_SCSI_RESULT *result) {
    uint8_t bhs[48], resp_bhs[48];
    uint32_t expected_len = 0, total_in = 0;

    if (!sess || !sess->connected || sess->sock == LD9X_INVALID_SOCK || !cdb || !result) return -1;
    if (cdb_len == 0 || cdb_len > LANDISC9X_MAX_CDB) return -1;

    memset(result, 0, sizeof(*result));
    memset(bhs, 0, sizeof(bhs));
    bhs[0] = ISCSI_OP_SCSI_CMD;
    bhs[1] = 0x80u;
    if (data_dir == LANDISC9X_DIR_IN && data_in_max > 0) {
        bhs[1] |= 0x40u;
        expected_len = data_in_max;
    } else if (data_dir == LANDISC9X_DIR_OUT && data_out_len > 0) {
        bhs[1] |= 0x20u;
        expected_len = data_out_len;
    }

    ld9x_put_be32(&bhs[16], sess->next_itt++);
    ld9x_put_be32(&bhs[20], expected_len);
    ld9x_put_be32(&bhs[24], sess->cmd_sn++);
    ld9x_put_be32(&bhs[28], sess->exp_stat_sn);
    memcpy(&bhs[32], cdb, cdb_len);

    if (send_pdu(sess->sock, bhs,
                 (data_dir == LANDISC9X_DIR_OUT) ? data_out : NULL,
                 (data_dir == LANDISC9X_DIR_OUT) ? data_out_len : 0u) != 0) {
        sess->connected = 0;
        return -2;
    }

    for (;;) {
        uint8_t op;
        uint32_t ahs, seg_len, pad;
        uint8_t discard[256];

        if (recv_all(sess->sock, resp_bhs, 48) != 0) { sess->connected = 0; return -3; }
        ahs = (uint32_t)resp_bhs[4] * 4u;
        while (ahs > 0) {
            uint32_t c = (ahs > sizeof(discard)) ? (uint32_t)sizeof(discard) : ahs;
            if (recv_all(sess->sock, discard, c) != 0) { sess->connected = 0; return -3; }
            ahs -= c;
        }
        op = (uint8_t)(resp_bhs[0] & 0x3Fu);
        seg_len = ((uint32_t)resp_bhs[5] << 16) | ((uint32_t)resp_bhs[6] << 8) | (uint32_t)resp_bhs[7];
        pad = (4u - (seg_len & 3u)) & 3u;

        if (op == ISCSI_OP_DATA_IN) {
            uint32_t buf_off = ld9x_be32(&resp_bhs[40]);
            uint32_t keep = 0, skip = seg_len;
            if (data_in && buf_off < data_in_max) {
                keep = data_in_max - buf_off;
                if (keep > seg_len) keep = seg_len;
                if (keep > 0) {
                    if (recv_all(sess->sock, data_in + buf_off, keep) != 0) { sess->connected = 0; return -3; }
                    if (buf_off + keep > total_in) total_in = buf_off + keep;
                }
                skip = seg_len - keep;
            }
            while (skip > 0) {
                uint32_t c = (skip > sizeof(discard)) ? (uint32_t)sizeof(discard) : skip;
                if (recv_all(sess->sock, discard, c) != 0) { sess->connected = 0; return -3; }
                skip -= c;
            }
            if (pad > 0 && recv_all(sess->sock, discard, pad) != 0) { sess->connected = 0; return -3; }
            if (resp_bhs[1] & 0x01u) {
                sess->exp_stat_sn = ld9x_be32(&resp_bhs[24]) + 1u;
                result->scsi_status = resp_bhs[3];
                result->data_in_len = total_in;
                return 0;
            }
        } else if (op == ISCSI_OP_SCSI_RESP) {
            uint8_t spkt[64];
            uint32_t rd = (seg_len <= sizeof(spkt)) ? seg_len : (uint32_t)sizeof(spkt);
            uint32_t skip = seg_len - rd;
            if (rd > 0 && recv_all(sess->sock, spkt, rd) != 0) { sess->connected = 0; return -3; }
            while (skip > 0) {
                uint32_t c = (skip > sizeof(discard)) ? (uint32_t)sizeof(discard) : skip;
                if (recv_all(sess->sock, discard, c) != 0) { sess->connected = 0; return -3; }
                skip -= c;
            }
            if (pad > 0 && recv_all(sess->sock, discard, pad) != 0) { sess->connected = 0; return -3; }
            sess->exp_stat_sn = ld9x_be32(&resp_bhs[24]) + 1u;
            result->scsi_status = resp_bhs[3];
            result->data_in_len = total_in;
            if (rd >= 2) {
                uint16_t slen = ld9x_be16(&spkt[0]);
                if (slen > rd - 2) slen = (uint16_t)(rd - 2);
                if (slen > LANDISC9X_MAX_SENSE) slen = LANDISC9X_MAX_SENSE;
                memcpy(result->sense, &spkt[2], slen);
                result->sense_len = (uint8_t)slen;
            }
            return 0;
        } else {
            uint32_t skip = seg_len;
            while (skip > 0) {
                uint32_t c = (skip > sizeof(discard)) ? (uint32_t)sizeof(discard) : skip;
                if (recv_all(sess->sock, discard, c) != 0) { sess->connected = 0; return -3; }
                skip -= c;
            }
            if (pad > 0 && recv_all(sess->sock, discard, pad) != 0) { sess->connected = 0; return -3; }
            if (op != ISCSI_OP_NOP_IN) return -4;
        }
    }
}

int ld9x_iscsi_discover(const char *host, uint16_t port, int timeout_ms,
                        char targets[][256], int max_targets) {
    LD9X_ISCSI_SESSION sess;
    uint8_t bhs[48], resp_bhs[48], req_data[64], resp_data[4096];
    uint32_t resp_len = 0, pos = 0;
    size_t off;
    int count = 0;

    if (!host || !targets || max_targets <= 0) return -1;
    memset(&sess, 0, sizeof(sess));
    sess.sock = LD9X_INVALID_SOCK;
    snprintf(sess.host, sizeof(sess.host), "%s", host);
    sess.port = port ? port : (uint16_t)LANDISC9X_ISCSI_DEFAULT_PORT;
    snprintf(sess.initiator_iqn, sizeof(sess.initiator_iqn),
             "iqn.2026-12.productions.crazyp.landisc:win9x-vxd");
    sess.isid[0] = 0x40;
    sess.isid[3] = 0x95;
    sess.isid[5] = 0x02;
    sess.cmd_sn = 1;
    sess.next_itt = 1;

    sess.sock = tcp_open(sess.host, sess.port, timeout_ms);
    if (sess.sock == LD9X_INVALID_SOCK) return -1;
    if (perform_login(&sess, 1) != 0) { LD9X_CLOSESOCK(sess.sock); return -2; }
    sess.connected = 1;

    memset(bhs, 0, sizeof(bhs));
    bhs[0] = ISCSI_OP_TEXT_REQ;
    bhs[1] = 0x80u;
    ld9x_put_be32(&bhs[16], sess.next_itt++);
    ld9x_put_be32(&bhs[20], 0xFFFFFFFFu);
    ld9x_put_be32(&bhs[24], sess.cmd_sn++);
    ld9x_put_be32(&bhs[28], sess.exp_stat_sn);

    off = append_kv(req_data, sizeof(req_data), 0, "SendTargets=All");
    if (send_pdu(sess.sock, bhs, req_data, (uint32_t)off) != 0 ||
        recv_pdu(sess.sock, resp_bhs, resp_data, sizeof(resp_data) - 1, &resp_len) != 0 ||
        (resp_bhs[0] & 0x3Fu) != ISCSI_OP_TEXT_RESP) {
        ld9x_iscsi_close(&sess);
        return -3;
    }

    if (resp_len >= sizeof(resp_data)) resp_len = sizeof(resp_data) - 1;
    resp_data[resp_len] = '\0';
    while (pos < resp_len && count < max_targets) {
        const char *entry = (const char *)&resp_data[pos];
        size_t elen = strlen(entry);
        if (strncmp(entry, "TargetName=", 11) == 0) {
            snprintf(targets[count], 256, "%s", entry + 11);
            count++;
        }
        pos += (uint32_t)elen + 1u;
    }

    ld9x_iscsi_close(&sess);
    return count;
}
