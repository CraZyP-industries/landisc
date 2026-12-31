/*
 * iscsi_client.c - Clean-room RFC 3720 iSCSI Initiator Client (POSIX & Win32)
 */

#include "iscsi_client.h"
#include "../shared/scsi_util.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#ifdef _WIN32
#include <ws2tcpip.h>
#define LD_CLOSESOCK(s) closesocket(s)
#else
#include <unistd.h>
#include <errno.h>
#include <sys/types.h>
#include <sys/socket.h>
#include <sys/time.h>
#include <netdb.h>
#include <netinet/in.h>
#include <netinet/tcp.h>
#include <arpa/inet.h>
#define LD_CLOSESOCK(s) close(s)
#endif

/* RFC 3720 PDU opcodes */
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

int ld_iscsi_net_init(void) {
#ifdef _WIN32
    WSADATA wsa;
    return (WSAStartup(MAKEWORD(2, 2), &wsa) == 0) ? 0 : -1;
#else
    return 0;
#endif
}

void ld_iscsi_net_cleanup(void) {
#ifdef _WIN32
    WSACleanup();
#endif
}

void ld_iscsi_format_iqn(const char *slot_or_iqn, char *out, size_t out_sz) {
    if (!out || out_sz == 0) return;
    if (!slot_or_iqn || slot_or_iqn[0] == '\0') {
        out[0] = '\0';
        return;
    }
    if (strncmp(slot_or_iqn, "iqn.", 4) == 0) {
        snprintf(out, out_sz, "%s", slot_or_iqn);
    } else {
        snprintf(out, out_sz, "%s:%s", LANDISC_ISCSI_IQN_PREFIX, slot_or_iqn);
    }
}

int ld_iscsi_parse_hostport(const char *addr, char *host_out, size_t host_sz, uint16_t *port_out) {
    const char *colon;
    size_t hlen;
    unsigned long p;

    if (!addr || !host_out || host_sz == 0 || !port_out || addr[0] == '\0') {
        return -1;
    }
    *port_out = LANDISC_ISCSI_DEFAULT_PORT;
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

static int sock_set_timeouts(ld_sock_t s, int timeout_ms) {
#ifdef _WIN32
    DWORD tv = (DWORD)timeout_ms;
    setsockopt(s, SOL_SOCKET, SO_RCVTIMEO, (const char *)&tv, sizeof(tv));
    setsockopt(s, SOL_SOCKET, SO_SNDTIMEO, (const char *)&tv, sizeof(tv));
    {
        BOOL nodelay = TRUE;
        setsockopt(s, IPPROTO_TCP, TCP_NODELAY, (const char *)&nodelay, sizeof(nodelay));
    }
#else
    struct timeval tv;
    int nodelay = 1;
    tv.tv_sec = timeout_ms / 1000;
    tv.tv_usec = (timeout_ms % 1000) * 1000;
    setsockopt(s, SOL_SOCKET, SO_RCVTIMEO, &tv, sizeof(tv));
    setsockopt(s, SOL_SOCKET, SO_SNDTIMEO, &tv, sizeof(tv));
    setsockopt(s, IPPROTO_TCP, TCP_NODELAY, &nodelay, sizeof(nodelay));
#endif
    return 0;
}

static ld_sock_t tcp_connect(const char *host, uint16_t port, int timeout_ms) {
    struct sockaddr_in sin;
    ld_sock_t s;
    unsigned long ip;

    memset(&sin, 0, sizeof(sin));
    sin.sin_family = AF_INET;
    sin.sin_port = htons(port);

    ip = inet_addr(host);
    if (ip != INADDR_NONE) {
        sin.sin_addr.s_addr = ip;
    } else {
        struct hostent *he = gethostbyname(host);
        if (!he || !he->h_addr_list || !he->h_addr_list[0]) {
            return LD_INVALID_SOCK;
        }
        memcpy(&sin.sin_addr, he->h_addr_list[0], sizeof(sin.sin_addr));
    }

    s = socket(AF_INET, SOCK_STREAM, IPPROTO_TCP);
    if (s == LD_INVALID_SOCK) {
        return LD_INVALID_SOCK;
    }
    sock_set_timeouts(s, timeout_ms > 0 ? timeout_ms : 15000);

    if (connect(s, (struct sockaddr *)&sin, sizeof(sin)) != 0) {
        LD_CLOSESOCK(s);
        return LD_INVALID_SOCK;
    }
    return s;
}

static int send_all(ld_sock_t s, const uint8_t *buf, size_t len) {
    size_t sent = 0;
    while (sent < len) {
        int n = send(s, (const char *)(buf + sent), (int)(len - sent), 0);
        if (n <= 0) {
            return -1;
        }
        sent += (size_t)n;
    }
    return 0;
}

static int recv_all(ld_sock_t s, uint8_t *buf, size_t len) {
    size_t got = 0;
    while (got < len) {
        int n = recv(s, (char *)(buf + got), (int)(len - got), 0);
        if (n <= 0) {
            return -1;
        }
        got += (size_t)n;
    }
    return 0;
}

static int send_pdu(ld_sock_t s, uint8_t bhs[48], const uint8_t *data, uint32_t data_len) {
    static const uint8_t zeros[4] = {0, 0, 0, 0};
    uint32_t pad = (4u - (data_len & 3u)) & 3u;

    bhs[4] = 0; /* TotalAHSLength */
    bhs[5] = (uint8_t)((data_len >> 16) & 0xFFu);
    bhs[6] = (uint8_t)((data_len >> 8) & 0xFFu);
    bhs[7] = (uint8_t)(data_len & 0xFFu);

    if (send_all(s, bhs, 48) != 0) return -1;
    if (data_len > 0 && data != NULL) {
        if (send_all(s, data, data_len) != 0) return -1;
        if (pad > 0 && send_all(s, zeros, pad) != 0) return -1;
    }
    return 0;
}

static int recv_pdu(ld_sock_t s, uint8_t bhs[48], uint8_t *data_buf, uint32_t data_cap,
                    uint32_t *out_data_len) {
    uint32_t ahs_bytes, dlen, pad;
    uint8_t discard[256];

    if (recv_all(s, bhs, 48) != 0) return -1;

    ahs_bytes = (uint32_t)bhs[4] * 4u;
    while (ahs_bytes > 0) {
        uint32_t chunk = (ahs_bytes > sizeof(discard)) ? (uint32_t)sizeof(discard) : ahs_bytes;
        if (recv_all(s, discard, chunk) != 0) return -1;
        ahs_bytes -= chunk;
    }

    dlen = ((uint32_t)bhs[5] << 16) | ((uint32_t)bhs[6] << 8) | (uint32_t)bhs[7];
    pad = (4u - (dlen & 3u)) & 3u;

    if (dlen > 0) {
        uint32_t to_keep = (data_buf && dlen <= data_cap) ? dlen : (data_buf ? data_cap : 0u);
        uint32_t to_skip = dlen - to_keep;
        if (to_keep > 0) {
            if (recv_all(s, data_buf, to_keep) != 0) return -1;
        }
        while (to_skip > 0) {
            uint32_t chunk = (to_skip > sizeof(discard)) ? (uint32_t)sizeof(discard) : to_skip;
            if (recv_all(s, discard, chunk) != 0) return -1;
            to_skip -= chunk;
        }
    }

    if (pad > 0) {
        if (recv_all(s, discard, pad) != 0) return -1;
    }

    if (out_data_len) *out_data_len = dlen;
    return 0;
}

static size_t append_kv(uint8_t *buf, size_t cap, size_t off, const char *kv) {
    size_t n = strlen(kv) + 1;
    if (off + n > cap) return off;
    memcpy(buf + off, kv, n);
    return off + n;
}

static int perform_login(LD_ISCSI_SESSION *sess, int is_discovery) {
    uint8_t bhs[48];
    uint8_t req_data[1024];
    uint8_t resp_bhs[48];
    uint8_t resp_data[1024];
    uint32_t resp_len = 0;
    size_t off = 0;
    char kv[320];
    uint32_t itt;

    memset(bhs, 0, sizeof(bhs));
    itt = sess->next_itt++;

    /* Single-stage login: Immediate=1, Opcode=0x03, Transit=1, CSG=0, NSG=3 */
    bhs[0] = 0x40u | ISCSI_OP_LOGIN_REQ;
    bhs[1] = 0x80u | 0x03u; /* T=1, C=0, CSG=0, NSG=3 (FullFeaturePhase) */
    memcpy(&bhs[8], sess->isid, 6);
    ld_put_be32(&bhs[16], itt);
    ld_put_be16(&bhs[20], 1); /* CID = 1 */
    ld_put_be32(&bhs[24], sess->cmd_sn);
    ld_put_be32(&bhs[28], sess->exp_stat_sn);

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

    if ((resp_bhs[0] & 0x3Fu) != ISCSI_OP_LOGIN_RESP) return -2;
    /* Check Status-Class (byte 36) == 0 (Success) */
    if (resp_bhs[36] != 0) return -3;

    sess->exp_stat_sn = ld_be32(&resp_bhs[24]) + 1u;
    return 0;
}

int ld_iscsi_connect(LD_ISCSI_SESSION *sess, const char *host, uint16_t port,
                     const char *slot_or_iqn, int timeout_ms) {
    if (!sess || !host || !slot_or_iqn) return -1;

    memset(sess, 0, sizeof(*sess));
    sess->sock = LD_INVALID_SOCK;
    snprintf(sess->host, sizeof(sess->host), "%s", host);
    sess->port = port ? port : LANDISC_ISCSI_DEFAULT_PORT;
    ld_iscsi_format_iqn(slot_or_iqn, sess->target_iqn, sizeof(sess->target_iqn));
    snprintf(sess->initiator_iqn, sizeof(sess->initiator_iqn),
             "iqn.2026-12.productions.crazyp.landisc:winnt-drv");
    sess->isid[0] = 0x40; /* Random ISID */
    sess->isid[1] = 0x00;
    sess->isid[2] = 0x01;
    sess->isid[3] = 0x37;
    sess->isid[4] = 0x00;
    sess->isid[5] = 0x01;
    sess->cmd_sn = 1;
    sess->exp_stat_sn = 0;
    sess->next_itt = 1;
    sess->max_recv_seg = LANDISC_MAX_DATA;

    sess->sock = tcp_connect(sess->host, sess->port, timeout_ms);
    if (sess->sock == LD_INVALID_SOCK) return -1;

    if (perform_login(sess, 0) != 0) {
        LD_CLOSESOCK(sess->sock);
        sess->sock = LD_INVALID_SOCK;
        return -2;
    }

    sess->connected = 1;
    return 0;
}

void ld_iscsi_close(LD_ISCSI_SESSION *sess) {
    if (!sess) return;
    if (sess->sock != LD_INVALID_SOCK) {
        if (sess->connected) {
            uint8_t bhs[48];
            uint8_t resp[48];
            uint32_t dlen = 0;
            memset(bhs, 0, sizeof(bhs));
            bhs[0] = 0x40u | ISCSI_OP_LOGOUT_REQ;
            bhs[1] = 0x80u; /* F=1, reason=0 (close session) */
            ld_put_be32(&bhs[16], sess->next_itt++);
            ld_put_be32(&bhs[24], sess->cmd_sn);
            ld_put_be32(&bhs[28], sess->exp_stat_sn);
            if (send_pdu(sess->sock, bhs, NULL, 0) == 0) {
                (void)recv_pdu(sess->sock, resp, NULL, 0, &dlen);
            }
        }
        LD_CLOSESOCK(sess->sock);
        sess->sock = LD_INVALID_SOCK;
    }
    sess->connected = 0;
}

int ld_iscsi_scsi_cmd(LD_ISCSI_SESSION *sess,
                      const uint8_t *cdb, uint8_t cdb_len,
                      uint32_t data_dir,
                      const uint8_t *data_out, uint32_t data_out_len,
                      uint8_t *data_in, uint32_t data_in_max,
                      LD_ISCSI_SCSI_RESULT *result) {
    uint8_t bhs[48];
    uint8_t resp_bhs[48];
    uint32_t itt;
    uint32_t expected_len = 0;
    uint32_t total_in = 0;

    if (!sess || !sess->connected || sess->sock == LD_INVALID_SOCK || !cdb || !result) {
        return -1;
    }
    if (cdb_len == 0 || cdb_len > LANDISC_MAX_CDB) {
        return -1;
    }

    memset(result, 0, sizeof(*result));
    memset(bhs, 0, sizeof(bhs));
    itt = sess->next_itt++;

    bhs[0] = ISCSI_OP_SCSI_CMD;
    bhs[1] = 0x80u; /* Final=1, ATTR=0 (Untagged) */
    if (data_dir == LANDISC_DIR_IN && data_in_max > 0) {
        bhs[1] |= 0x40u; /* R=1 (Read) */
        expected_len = data_in_max;
    } else if (data_dir == LANDISC_DIR_OUT && data_out_len > 0) {
        bhs[1] |= 0x20u; /* W=1 (Write) */
        expected_len = data_out_len;
    }

    ld_put_be32(&bhs[16], itt);
    ld_put_be32(&bhs[20], expected_len);
    ld_put_be32(&bhs[24], sess->cmd_sn++);
    ld_put_be32(&bhs[28], sess->exp_stat_sn);
    memcpy(&bhs[32], cdb, cdb_len);

    if (send_pdu(sess->sock, bhs,
                 (data_dir == LANDISC_DIR_OUT) ? data_out : NULL,
                 (data_dir == LANDISC_DIR_OUT) ? data_out_len : 0u) != 0) {
        sess->connected = 0;
        return -2;
    }

    for (;;) {
        uint8_t op;
        uint32_t seg_len = 0;

        /* Peek header first by reading full PDU into appropriate buffer */
        if (recv_all(sess->sock, resp_bhs, 48) != 0) {
            sess->connected = 0;
            return -3;
        }
        {
            uint32_t ahs_bytes = (uint32_t)resp_bhs[4] * 4u;
            uint8_t discard[256];
            while (ahs_bytes > 0) {
                uint32_t chunk = (ahs_bytes > sizeof(discard)) ? (uint32_t)sizeof(discard) : ahs_bytes;
                if (recv_all(sess->sock, discard, chunk) != 0) {
                    sess->connected = 0;
                    return -3;
                }
                ahs_bytes -= chunk;
            }
        }

        op = (uint8_t)(resp_bhs[0] & 0x3Fu);
        seg_len = ((uint32_t)resp_bhs[5] << 16) | ((uint32_t)resp_bhs[6] << 8) | (uint32_t)resp_bhs[7];
        {
            uint32_t pad = (4u - (seg_len & 3u)) & 3u;
            uint8_t discard[256];

            if (op == ISCSI_OP_DATA_IN) {
                uint32_t buf_off = ld_be32(&resp_bhs[40]);
                uint32_t keep = 0;
                uint32_t skip = seg_len;
                if (data_in && buf_off < data_in_max) {
                    keep = data_in_max - buf_off;
                    if (keep > seg_len) keep = seg_len;
                    if (keep > 0) {
                        if (recv_all(sess->sock, data_in + buf_off, keep) != 0) {
                            sess->connected = 0;
                            return -3;
                        }
                        if (buf_off + keep > total_in) {
                            total_in = buf_off + keep;
                        }
                    }
                    skip = seg_len - keep;
                }
                while (skip > 0) {
                    uint32_t chunk = (skip > sizeof(discard)) ? (uint32_t)sizeof(discard) : skip;
                    if (recv_all(sess->sock, discard, chunk) != 0) {
                        sess->connected = 0;
                        return -3;
                    }
                    skip -= chunk;
                }
                if (pad > 0 && recv_all(sess->sock, discard, pad) != 0) {
                    sess->connected = 0;
                    return -3;
                }
                /* If S-bit (0x01) is set in flags (byte 1), status is piggybacked */
                if (resp_bhs[1] & 0x01u) {
                    sess->exp_stat_sn = ld_be32(&resp_bhs[24]) + 1u;
                    result->scsi_status = resp_bhs[3];
                    result->data_in_len = total_in;
                    return 0;
                }
            } else if (op == ISCSI_OP_SCSI_RESP) {
                uint8_t sense_pkt[64];
                uint32_t to_read = (seg_len <= sizeof(sense_pkt)) ? seg_len : (uint32_t)sizeof(sense_pkt);
                uint32_t skip = seg_len - to_read;
                if (to_read > 0 && recv_all(sess->sock, sense_pkt, to_read) != 0) {
                    sess->connected = 0;
                    return -3;
                }
                while (skip > 0) {
                    uint32_t chunk = (skip > sizeof(discard)) ? (uint32_t)sizeof(discard) : skip;
                    if (recv_all(sess->sock, discard, chunk) != 0) {
                        sess->connected = 0;
                        return -3;
                    }
                    skip -= chunk;
                }
                if (pad > 0 && recv_all(sess->sock, discard, pad) != 0) {
                    sess->connected = 0;
                    return -3;
                }

                sess->exp_stat_sn = ld_be32(&resp_bhs[24]) + 1u;
                result->scsi_status = resp_bhs[3];
                result->data_in_len = total_in;

                /* RFC 3720 10.4.7: SenseData segment starts with 2-byte SenseLength */
                if (to_read >= 2) {
                    uint16_t slen = ld_be16(&sense_pkt[0]);
                    if (slen > to_read - 2) slen = (uint16_t)(to_read - 2);
                    if (slen > LANDISC_MAX_SENSE) slen = LANDISC_MAX_SENSE;
                    memcpy(result->sense, &sense_pkt[2], slen);
                    result->sense_len = (uint8_t)slen;
                }
                return 0;
            } else {
                /* Skip unexpected/NOP-In PDU body and keep waiting */
                uint32_t skip = seg_len;
                while (skip > 0) {
                    uint32_t chunk = (skip > sizeof(discard)) ? (uint32_t)sizeof(discard) : skip;
                    if (recv_all(sess->sock, discard, chunk) != 0) {
                        sess->connected = 0;
                        return -3;
                    }
                    skip -= chunk;
                }
                if (pad > 0 && recv_all(sess->sock, discard, pad) != 0) {
                    sess->connected = 0;
                    return -3;
                }
                if (op != ISCSI_OP_NOP_IN) {
                    return -4;
                }
            }
        }
    }
}

int ld_iscsi_discover(const char *host, uint16_t port, int timeout_ms,
                      char targets[][256], int max_targets) {
    LD_ISCSI_SESSION sess;
    uint8_t bhs[48];
    uint8_t resp_bhs[48];
    uint8_t req_data[64];
    uint8_t resp_data[4096];
    uint32_t resp_len = 0;
    size_t off = 0;
    int count = 0;

    if (!host || !targets || max_targets <= 0) return -1;

    memset(&sess, 0, sizeof(sess));
    sess.sock = LD_INVALID_SOCK;
    snprintf(sess.host, sizeof(sess.host), "%s", host);
    sess.port = port ? port : LANDISC_ISCSI_DEFAULT_PORT;
    snprintf(sess.initiator_iqn, sizeof(sess.initiator_iqn),
             "iqn.2026-12.productions.crazyp.landisc:winnt-drv");
    sess.isid[0] = 0x40;
    sess.isid[5] = 0x02;
    sess.cmd_sn = 1;
    sess.next_itt = 1;

    sess.sock = tcp_connect(sess.host, sess.port, timeout_ms);
    if (sess.sock == LD_INVALID_SOCK) return -1;

    if (perform_login(&sess, 1) != 0) {
        LD_CLOSESOCK(sess.sock);
        return -2;
    }
    sess.connected = 1;

    memset(bhs, 0, sizeof(bhs));
    bhs[0] = ISCSI_OP_TEXT_REQ;
    bhs[1] = 0x80u; /* F=1 */
    ld_put_be32(&bhs[16], sess.next_itt++);
    ld_put_be32(&bhs[20], 0xFFFFFFFFu); /* Target Transfer Tag */
    ld_put_be32(&bhs[24], sess.cmd_sn++);
    ld_put_be32(&bhs[28], sess.exp_stat_sn);

    off = append_kv(req_data, sizeof(req_data), 0, "SendTargets=All");
    if (send_pdu(sess.sock, bhs, req_data, (uint32_t)off) != 0) {
        ld_iscsi_close(&sess);
        return -3;
    }

    if (recv_pdu(sess.sock, resp_bhs, resp_data, sizeof(resp_data) - 1, &resp_len) != 0) {
        ld_iscsi_close(&sess);
        return -4;
    }
    if ((resp_bhs[0] & 0x3Fu) != ISCSI_OP_TEXT_RESP) {
        ld_iscsi_close(&sess);
        return -5;
    }
    if (resp_len >= sizeof(resp_data)) resp_len = sizeof(resp_data) - 1;
    resp_data[resp_len] = '\0';

    /* Parse null-separated TargetName=<iqn> entries */
    {
        uint32_t pos = 0;
        while (pos < resp_len && count < max_targets) {
            const char *entry = (const char *)&resp_data[pos];
            size_t elen = strlen(entry);
            if (strncmp(entry, "TargetName=", 11) == 0) {
                snprintf(targets[count], 256, "%s", entry + 11);
                count++;
            }
            pos += (uint32_t)elen + 1u;
        }
    }

    ld_iscsi_close(&sess);
    return count;
}
