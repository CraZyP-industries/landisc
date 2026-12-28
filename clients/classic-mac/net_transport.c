/*
 * net_transport.c - TCP stack dispatch and IPv4 helper
 * MIT License - CraZyP Productions
 */

#include "net_transport.h"

#include <Errors.h>

#include <string.h>
#include <stdio.h>

static NetStack gActiveStack = kNetStackNone;
static Boolean  gNetInited = false;

Boolean net_parse_ipv4(const char *host, unsigned long *out_ip) {
    unsigned long parts[4];
    int idx = 0;
    const char *p = host;

    if (!host || !host[0]) return false;
    while (*p && idx < 4) {
        unsigned long val = 0;
        int digits = 0;
        while (*p >= '0' && *p <= '9') {
            val = val * 10UL + (unsigned long)(*p - '0');
            if (val > 255UL) return false;
            p++;
            digits++;
        }
        if (digits == 0) return false;
        parts[idx++] = val;
        if (idx < 4) {
            if (*p != '.') return false;
            p++;
        }
    }
    if (idx != 4 || *p != '\0') return false;
    *out_ip = (parts[0] << 24) | (parts[1] << 16) | (parts[2] << 8) | parts[3];
    return true;
}

NetStack net_init(void) {
    if (gNetInited) return gActiveStack;
    gNetInited = true;

    if (net_ot_init()) {
        gActiveStack = kNetStackOT;
        return gActiveStack;
    }
    if (net_mactcp_init()) {
        gActiveStack = kNetStackMacTCP;
        return gActiveStack;
    }
    gActiveStack = kNetStackNone;
    return gActiveStack;
}

void net_shutdown(void) {
    if (!gNetInited) return;
    if (gActiveStack == kNetStackOT) {
        net_ot_shutdown();
    } else if (gActiveStack == kNetStackMacTCP) {
        net_mactcp_shutdown();
    }
    gActiveStack = kNetStackNone;
    gNetInited = false;
}

NetStack net_active_stack(void) {
    return gActiveStack;
}

const char *net_stack_name(NetStack stack) {
    switch (stack) {
    case kNetStackOT:     return "Open Transport";
    case kNetStackMacTCP: return "MacTCP";
    default:              return "None";
    }
}

OSErr net_connect(NetConn *conn, const char *host, unsigned short port,
                  char *errbuf, short errsz) {
    memset(conn, 0, sizeof(*conn));
    if (errbuf && errsz > 0) errbuf[0] = '\0';

    if (!gNetInited) net_init();
    if (gActiveStack == kNetStackOT) {
        return net_ot_connect(conn, host, port, errbuf, errsz);
    }
    if (gActiveStack == kNetStackMacTCP) {
        return net_mactcp_connect(conn, host, port, errbuf, errsz);
    }
    if (errbuf && errsz > 0) {
        snprintf(errbuf, (size_t)errsz, "No TCP/IP stack (Open Transport or MacTCP) available");
    }
    return openErr;
}

OSErr net_send(NetConn *conn, const void *buf, long len) {
    if (conn->stack == kNetStackOT) return net_ot_send(conn, buf, len);
    if (conn->stack == kNetStackMacTCP) return net_mactcp_send(conn, buf, len);
    return paramErr;
}

OSErr net_recv(NetConn *conn, void *buf, long max_len, long *out_len) {
    if (out_len) *out_len = 0;
    if (conn->stack == kNetStackOT) return net_ot_recv(conn, buf, max_len, out_len);
    if (conn->stack == kNetStackMacTCP) return net_mactcp_recv(conn, buf, max_len, out_len);
    return paramErr;
}

void net_close(NetConn *conn) {
    if (conn->stack == kNetStackOT) net_ot_close(conn);
    else if (conn->stack == kNetStackMacTCP) net_mactcp_close(conn);
    memset(conn, 0, sizeof(*conn));
}
