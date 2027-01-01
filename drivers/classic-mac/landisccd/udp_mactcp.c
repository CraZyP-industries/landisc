/*
 * udp_mactcp.c - MacTCP .IPP UDP backend for Classic Mac OS (System 7.0 - 9.2.2)
 * MIT License - CraZyP Productions
 *
 * Clean-room implementation using the public MacTCP Programmer's Guide
 * .IPP driver csCodes (UDPCreate=20, UDPRead=21, UDPBfrReturn=22, UDPWrite=23,
 * UDPRelease=24) via PBControlSync. Works natively on MacTCP (7.0-7.5.1) and
 * via Open Transport's built-in MacTCP compatibility layer (7.5.3-9.2.2).
 */

#include "udp_mac.h"

#include <Devices.h>
#include <Errors.h>
#include <Memory.h>
#include <string.h>

#define MACTCP_UDP_BUF_SIZE 8192L

/* MacTCP .IPP UDP csCodes (Apple MacTCP Programmer's Guide) */
#define kUDPCreate     20
#define kUDPRead       21
#define kUDPBfrReturn  22
#define kUDPWrite      23
#define kUDPRelease    24
#define kCmdTimeout   (-23016)

typedef struct {
    unsigned short length;
    Ptr            ptr;
} MacWDS;

/* Clean-room MacTCP UDPiopb layout (big-endian 68k, 2-byte aligned) */
#pragma pack(push, 2)
typedef struct {
    QElemPtr       qLink;
    short          qType;
    short          ioTrap;
    Ptr            ioCmdAddr;
    Ptr            ioCompletion;
    OSErr          ioResult;
    StringPtr      ioNamePtr;
    short          ioVRefNum;
    short          ioCRefNum;
    short          csCode;
    unsigned long  udpStream;
    union {
        struct {
            Ptr            rcvBuff;
            unsigned long  rcvBuffLen;
            Ptr            notifyProc;
            unsigned short localPort;
            Ptr            userDataPtr;
            unsigned short endingPort;
        } create;
        struct {
            unsigned short reserved;
            unsigned long  remoteHost;
            unsigned short remotePort;
            Ptr            wdsPtr;
            Boolean        checkSum;
            unsigned char  pad;
            unsigned short sendLength;
            Ptr            userDataPtr;
            unsigned short localPort;
        } send;
        struct {
            unsigned short timeOut;
            unsigned long  remoteHost;
            unsigned short remotePort;
            Ptr            rcvBuff;
            unsigned short rcvBuffLen;
            unsigned short secondTimeStamp;
            Ptr            userDataPtr;
            unsigned long  destHost;
            unsigned short destPort;
        } receive;
        struct {
            Ptr            rcvBuff;
            unsigned long  rcvBuffLen;
        } release;
    } csParam;
} MacUDPIOPB;
#pragma pack(pop)

typedef struct {
    short         ref_num;
    unsigned long stream;
    Ptr           rcv_buf;
} MacTCPUDPState;

int mac_udp_mactcp_init(MacUDPTransport *t) {
    static const unsigned char kIPPName[] = "\x04.IPP";
    short ref = 0;
    OSErr err;
    MacTCPUDPState *ms;
    MacUDPIOPB pb;

    err = OpenDriver(kIPPName, &ref);
    if (err != noErr) return 0;

    /* System heap: the driver outlives the installer app, whose heap is freed on quit. */
    ms = (MacTCPUDPState *)NewPtrSysClear(sizeof(MacTCPUDPState));
    if (!ms) return 0;

    ms->rcv_buf = NewPtrSys(MACTCP_UDP_BUF_SIZE);
    if (!ms->rcv_buf) {
        DisposePtr((Ptr)ms);
        return 0;
    }

    memset(&pb, 0, sizeof(pb));
    pb.ioCRefNum = ref;
    pb.csCode    = kUDPCreate;
    pb.csParam.create.rcvBuff    = ms->rcv_buf;
    pb.csParam.create.rcvBuffLen = MACTCP_UDP_BUF_SIZE;
    pb.csParam.create.localPort  = 0;

    err = PBControlSync((ParmBlkPtr)&pb);
    if (err != noErr) {
        DisposePtr(ms->rcv_buf);
        DisposePtr((Ptr)ms);
        return 0;
    }

    ms->ref_num = ref;
    ms->stream  = pb.udpStream;
    t->stack    = LDCD_NET_MACTCP;
    t->handle   = ms;
    return 1;
}

void mac_udp_mactcp_shutdown(MacUDPTransport *t) {
    if (t && t->stack == LDCD_NET_MACTCP && t->handle) {
        MacTCPUDPState *ms = (MacTCPUDPState *)t->handle;
        MacUDPIOPB pb;
        memset(&pb, 0, sizeof(pb));
        pb.ioCRefNum = ms->ref_num;
        pb.udpStream = ms->stream;
        pb.csCode    = kUDPRelease;
        (void)PBControlSync((ParmBlkPtr)&pb);
        if (ms->rcv_buf) DisposePtr(ms->rcv_buf);
        DisposePtr((Ptr)ms);
        t->handle = NULL;
        t->stack  = LDCD_NET_NONE;
    }
}

int mac_udp_mactcp_exchange(MacUDPTransport *t,
                            uint32_t server_ip_be,
                            uint16_t server_port,
                            const uint8_t *req, size_t req_len,
                            uint8_t *resp, size_t resp_cap,
                            uint32_t timeout_ms) {
    MacTCPUDPState *ms = (MacTCPUDPState *)t->handle;
    MacUDPIOPB pb;
    MacWDS wds[2];
    OSErr err;
    unsigned short secs;
    size_t copy_len;

    if (!ms) return -1;

    wds[0].length = (unsigned short)req_len;
    wds[0].ptr    = (Ptr)req;
    wds[1].length = 0;
    wds[1].ptr    = NULL;

    memset(&pb, 0, sizeof(pb));
    pb.ioCRefNum = ms->ref_num;
    pb.udpStream = ms->stream;
    pb.csCode    = kUDPWrite;
    pb.csParam.send.remoteHost = server_ip_be;
    pb.csParam.send.remotePort = server_port;
    pb.csParam.send.wdsPtr     = (Ptr)wds;
    pb.csParam.send.checkSum   = true;

    err = PBControlSync((ParmBlkPtr)&pb);
    if (err != noErr) return -1;

    secs = (unsigned short)((timeout_ms + 999u) / 1000u);
    if (secs < 1) secs = 1;

    memset(&pb, 0, sizeof(pb));
    pb.ioCRefNum = ms->ref_num;
    pb.udpStream = ms->stream;
    pb.csCode    = kUDPRead;
    pb.csParam.receive.timeOut = secs;

    err = PBControlSync((ParmBlkPtr)&pb);
    if (err == kCmdTimeout) {
        return 0;
    }
    if (err != noErr) {
        return -1;
    }

    copy_len = (size_t)pb.csParam.receive.rcvBuffLen;
    if (copy_len > resp_cap) copy_len = resp_cap;
    if (copy_len > 0 && pb.csParam.receive.rcvBuff) {
        memcpy(resp, pb.csParam.receive.rcvBuff, copy_len);
    }

    pb.csCode = kUDPBfrReturn;
    (void)PBControlSync((ParmBlkPtr)&pb);

    return (int)copy_len;
}

int mac_udp_init(MacUDPTransport *t) {
    memset(t, 0, sizeof(*t));
    if (mac_udp_ot_init(t))     return 1;
    if (mac_udp_mactcp_init(t)) return 1;
    return 0;
}

void mac_udp_shutdown(MacUDPTransport *t) {
    if (!t) return;
    if (t->stack == LDCD_NET_OT)     mac_udp_ot_shutdown(t);
    if (t->stack == LDCD_NET_MACTCP) mac_udp_mactcp_shutdown(t);
}

int mac_udp_exchange(void *ctx,
                     uint32_t server_ip_be,
                     uint16_t server_port,
                     const uint8_t *req, size_t req_len,
                     uint8_t *resp, size_t resp_cap,
                     uint32_t timeout_ms) {
    MacUDPTransport *t = (MacUDPTransport *)ctx;
    if (!t) return -1;
    if (t->stack == LDCD_NET_OT) {
        return mac_udp_ot_exchange(t, server_ip_be, server_port,
                                   req, req_len, resp, resp_cap, timeout_ms);
    }
    if (t->stack == LDCD_NET_MACTCP) {
        return mac_udp_mactcp_exchange(t, server_ip_be, server_port,
                                       req, req_len, resp, resp_cap, timeout_ms);
    }
    return -1;
}
