#ifdef HAVE_OPENTRANSPORT_H
/*
 * udp_ot.c - Open Transport UDP backend for Classic Mac OS (7.5.3 - 9.2.2)
 * MIT License - CraZyP Productions
 *
 * Uses public Apple Open Transport APIs (Inside Macintosh: Networking with
 * Open Transport): kUDPName, OTOpenEndpoint, OTSndUData, OTRcvUData.
 */

#include "udp_mac.h"

#include <Events.h>
#include <Gestalt.h>
#include <OpenTransport.h>
#include <OpenTransportProviders.h>
#include <string.h>

int mac_udp_ot_init(MacUDPTransport *t) {
    long resp = 0;
    OSStatus err;
    OTConfigurationRef cfg;
    EndpointRef ep;
    TBind reqBind, retBind;
    InetAddress bindAddr;

    if (Gestalt(gestaltOpenTpt, &resp) != noErr) return 0;
    if ((resp & gestaltOpenTptPresentMask) == 0) return 0;
    if ((resp & gestaltOpenTptTCPPresentMask) == 0) return 0;

    err = InitOpenTransport();
    if (err != noErr) return 0;

    cfg = OTCreateConfiguration(kUDPName);
    if (cfg == kOTInvalidConfigurationPtr || cfg == kOTNoMemoryConfigurationPtr) {
        CloseOpenTransport();
        return 0;
    }

    ep = OTOpenEndpoint(cfg, 0, NULL, &err);
    if (err != noErr || ep == kOTInvalidEndpointRef) {
        CloseOpenTransport();
        return 0;
    }

    OTSetSynchronous(ep);
    OTSetNonBlocking(ep);

    OTInitInetAddress(&bindAddr, 0, 0); /* ephemeral local UDP port */
    memset(&reqBind, 0, sizeof(reqBind));
    memset(&retBind, 0, sizeof(retBind));
    reqBind.addr.buf = (UInt8 *)&bindAddr;
    reqBind.addr.len = sizeof(bindAddr);
    err = OTBind(ep, &reqBind, NULL);
    if (err != noErr) {
        OTCloseProvider(ep);
        CloseOpenTransport();
        return 0;
    }

    t->stack  = LDCD_NET_OT;
    t->handle = (void *)ep;
    return 1;
}

void mac_udp_ot_shutdown(MacUDPTransport *t) {
    if (t && t->stack == LDCD_NET_OT && t->handle) {
        OTUnbind((EndpointRef)t->handle);
        OTCloseProvider((EndpointRef)t->handle);
        CloseOpenTransport();
        t->handle = NULL;
        t->stack  = LDCD_NET_NONE;
    }
}

int mac_udp_ot_exchange(MacUDPTransport *t,
                        uint32_t server_ip_be,
                        uint16_t server_port,
                        const uint8_t *req, size_t req_len,
                        uint8_t *resp, size_t resp_cap,
                        uint32_t timeout_ms) {
    EndpointRef ep = (EndpointRef)t->handle;
    InetAddress dstAddr, srcAddr;
    TUnitData udata;
    OTFlags flags = 0;
    OSStatus err;
    unsigned long deadline;
    unsigned long ticks;

    if (!ep) return -1;

    /* Drain any stale queued datagrams before sending */
    for (;;) {
        uint8_t junk[64];
        memset(&udata, 0, sizeof(udata));
        udata.addr.buf     = (UInt8 *)&srcAddr;
        udata.addr.maxlen  = sizeof(srcAddr);
        udata.udata.buf    = junk;
        udata.udata.maxlen = sizeof(junk);
        err = OTRcvUData(ep, &udata, &flags);
        if (err != noErr) break;
    }

    OTInitInetAddress(&dstAddr, (InetPort)server_port, (InetHost)server_ip_be);
    memset(&udata, 0, sizeof(udata));
    udata.addr.buf    = (UInt8 *)&dstAddr;
    udata.addr.len    = sizeof(dstAddr);
    udata.udata.buf   = (UInt8 *)req;
    udata.udata.len   = (size_t)req_len;

    err = OTSndUData(ep, &udata);
    if (err != noErr) {
        return -1;
    }

    ticks = (timeout_ms * 60UL + 999UL) / 1000UL;
    if (ticks < 1) ticks = 1;
    deadline = TickCount() + ticks;

    while ((long)(deadline - TickCount()) > 0) {
        memset(&udata, 0, sizeof(udata));
        udata.addr.buf     = (UInt8 *)&srcAddr;
        udata.addr.maxlen  = sizeof(srcAddr);
        udata.udata.buf    = resp;
        udata.udata.maxlen = resp_cap;
        flags = 0;

        err = OTRcvUData(ep, &udata, &flags);
        if (err == noErr) {
            return (int)udata.udata.len;
        }
        if (err == kOTNoDataErr) {
            continue;
        }
        if (err == kOTLookErr) {
            OTResult look = OTLook(ep);
            if (look == T_UDERR) {
                TUDErr uderr;
                memset(&uderr, 0, sizeof(uderr));
                OTRcvUDErr(ep, &uderr);
            }
            continue;
        }
        return -1;
    }

    return 0; /* timed out */
}

#else
#include "udp_mac.h"
int  mac_udp_ot_init(MacUDPTransport *t) { (void)t; return 0; }
void mac_udp_ot_shutdown(MacUDPTransport *t) { (void)t; }
int  mac_udp_ot_exchange(MacUDPTransport *t, uint32_t ip, uint16_t port,
                         const uint8_t *req, size_t req_len,
                         uint8_t *resp, size_t resp_cap, uint32_t timeout_ms) {
    (void)t; (void)ip; (void)port; (void)req; (void)req_len;
    (void)resp; (void)resp_cap; (void)timeout_ms;
    return -1;
}
#endif
