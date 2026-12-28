/*
 * net_mactcp.c - MacTCP backend (System 7.0 - 7.5.1, 68k and PowerPC)
 * MIT License - CraZyP Productions
 */

#include "net_transport.h"

#include <Errors.h>

#include <Devices.h>
#include <Memory.h>
#include <MacTCP.h>
#include <string.h>
#include <stdio.h>

#define MACTCP_RCV_BUF_SIZE 8192L
#define MACTCP_TIMEOUT_SEC  15

static short   gMacTCPRef = 0;
static Boolean gMacTCPReady = false;

Boolean net_mactcp_init(void) {
    OSErr err;
    if (gMacTCPReady) return true;
    static const unsigned char kMacTCPDrvr[] = "\004.IPP";
    err = OpenDriver(kMacTCPDrvr, &gMacTCPRef);
    if (err != noErr) {
        gMacTCPRef = 0;
        return false;
    }
    gMacTCPReady = true;
    return true;
}

void net_mactcp_shutdown(void) {
    /* MacTCP .IPP driver stays resident; nothing to close. */
    gMacTCPReady = false;
    gMacTCPRef = 0;
}

OSErr net_mactcp_connect(NetConn *conn, const char *host, unsigned short port,
                         char *errbuf, short errsz) {
    unsigned long ip = 0;
    TCPiopb pb;
    OSErr err;
    Ptr rcvBuf;

    if (!gMacTCPReady) {
        if (errbuf && errsz > 0) snprintf(errbuf, (size_t)errsz, "MacTCP driver is not open");
        return openErr;
    }

    if (!net_parse_ipv4(host, &ip)) {
        if (errbuf && errsz > 0) {
            snprintf(errbuf, (size_t)errsz,
                     "MacTCP requires an IPv4 address (e.g. 192.168.1.10)");
        }
        return paramErr;
    }

    rcvBuf = NewPtr(MACTCP_RCV_BUF_SIZE);
    if (!rcvBuf) {
        if (errbuf && errsz > 0) snprintf(errbuf, (size_t)errsz, "Out of memory for MacTCP buffer");
        return memFullErr;
    }

    memset(&pb, 0, sizeof(pb));
    pb.ioCRefNum = gMacTCPRef;
    pb.csCode = TCPCreate;
    pb.csParam.create.rcvBuff = rcvBuf;
    pb.csParam.create.rcvBuffLen = MACTCP_RCV_BUF_SIZE;
    err = PBControlSync((ParmBlkPtr)&pb);
    if (err != noErr) {
        DisposePtr(rcvBuf);
        if (errbuf && errsz > 0) {
            snprintf(errbuf, (size_t)errsz, "MacTCP TCPCreate failed (%d)", (int)err);
        }
        return err;
    }

    conn->stack = kNetStackMacTCP;
    conn->stream = (unsigned long)pb.tcpStream;
    conn->driverRef = gMacTCPRef;
    conn->rcvBuf = rcvBuf;

    memset(&pb, 0, sizeof(pb));
    pb.ioCRefNum = gMacTCPRef;
    pb.tcpStream = (StreamPtr)conn->stream;
    pb.csCode = TCPActiveOpen;
    pb.csParam.open.ulpTimeoutValue = MACTCP_TIMEOUT_SEC;
    pb.csParam.open.ulpTimeoutAction = 1; /* abort on timeout */
    pb.csParam.open.validityFlags = timeoutValue | timeoutAction;
    pb.csParam.open.commandTimeoutValue = MACTCP_TIMEOUT_SEC;
    pb.csParam.open.remoteHost = (ip_addr)ip;
    pb.csParam.open.remotePort = (tcp_port)port;

    err = PBControlSync((ParmBlkPtr)&pb);
    if (err != noErr) {
        net_mactcp_close(conn);
        if (errbuf && errsz > 0) {
            snprintf(errbuf, (size_t)errsz, "Connect to %s:%u failed (MacTCP %d)",
                     host, (unsigned)port, (int)err);
        }
        return err;
    }
    return noErr;
}

OSErr net_mactcp_send(NetConn *conn, const void *buf, long len) {
    const unsigned char *p = (const unsigned char *)buf;
    long left = len;

    while (left > 0) {
        unsigned short chunk = (left > 4096L) ? 4096 : (unsigned short)left;
        wdsEntry wds[2];
        TCPiopb pb;
        OSErr err;

        wds[0].length = chunk;
        wds[0].ptr = (Ptr)p;
        wds[1].length = 0;
        wds[1].ptr = NULL;

        memset(&pb, 0, sizeof(pb));
        pb.ioCRefNum = conn->driverRef;
        pb.tcpStream = (StreamPtr)conn->stream;
        pb.csCode = TCPSend;
        pb.csParam.send.ulpTimeoutValue = MACTCP_TIMEOUT_SEC;
        pb.csParam.send.ulpTimeoutAction = 1;
        pb.csParam.send.validityFlags = timeoutValue | timeoutAction;
        pb.csParam.send.pushFlag = true;
        pb.csParam.send.wdsPtr = (Ptr)wds;

        err = PBControlSync((ParmBlkPtr)&pb);
        if (err != noErr) return err;

        p += chunk;
        left -= (long)chunk;
    }
    return noErr;
}

OSErr net_mactcp_recv(NetConn *conn, void *buf, long max_len, long *out_len) {
    TCPiopb pb;
    OSErr err;
    unsigned short want = (max_len > 32767L) ? 32767 : (unsigned short)max_len;

    *out_len = 0;
    memset(&pb, 0, sizeof(pb));
    pb.ioCRefNum = conn->driverRef;
    pb.tcpStream = (StreamPtr)conn->stream;
    pb.csCode = TCPRcv;
    pb.csParam.receive.commandTimeoutValue = MACTCP_TIMEOUT_SEC;
    pb.csParam.receive.rcvBuff = (Ptr)buf;
    pb.csParam.receive.rcvBuffLen = want;

    err = PBControlSync((ParmBlkPtr)&pb);
    if (err == noErr) {
        *out_len = (long)pb.csParam.receive.rcvBuffLen;
        return noErr;
    }
    if (err == connectionClosing || err == connectionDoesntExist || err == connectionTerminated) {
        *out_len = (long)pb.csParam.receive.rcvBuffLen;
        return noErr;
    }
    return err;
}

void net_mactcp_close(NetConn *conn) {
    if (conn->stream != 0 && conn->driverRef != 0) {
        TCPiopb pb;

        memset(&pb, 0, sizeof(pb));
        pb.ioCRefNum = conn->driverRef;
        pb.tcpStream = (StreamPtr)conn->stream;
        pb.csCode = TCPClose;
        pb.csParam.close.ulpTimeoutValue = 5;
        pb.csParam.close.ulpTimeoutAction = 1;
        pb.csParam.close.validityFlags = timeoutValue | timeoutAction;
        PBControlSync((ParmBlkPtr)&pb);

        memset(&pb, 0, sizeof(pb));
        pb.ioCRefNum = conn->driverRef;
        pb.tcpStream = (StreamPtr)conn->stream;
        pb.csCode = TCPRelease;
        PBControlSync((ParmBlkPtr)&pb);
    }
    if (conn->rcvBuf) {
        DisposePtr(conn->rcvBuf);
        conn->rcvBuf = NULL;
    }
    conn->stream = 0;
    conn->driverRef = 0;
}
