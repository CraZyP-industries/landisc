/*
 * net_ot.c - Open Transport TCP backend (System 7.5.3 - Mac OS 9.2.2)
 * MIT License - CraZyP Productions
 */

#include "net_transport.h"

#include <Errors.h>

#include <Gestalt.h>
#include <OpenTransport.h>
#include <OpenTransportProviders.h>
#include <string.h>
#include <stdio.h>

static Boolean gOTReady = false;

Boolean net_ot_init(void) {
    long resp = 0;
    OSStatus err;

    if (gOTReady) return true;
    if (Gestalt(gestaltOpenTpt, &resp) != noErr) return false;
    if ((resp & gestaltOpenTptPresentMask) == 0) return false;
    if ((resp & gestaltOpenTptTCPPresentMask) == 0) return false;

    err = InitOpenTransport();
    if (err != noErr) return false;

    gOTReady = true;
    return true;
}

void net_ot_shutdown(void) {
    if (gOTReady) {
        CloseOpenTransport();
        gOTReady = false;
    }
}

static OSStatus ot_resolve_host(const char *host, InetHost *out_host) {
    unsigned long ip = 0;
    InetSvcRef svc;
    OSStatus err = noErr;
    InetHostInfo hinfo;
    char host_copy[128];
    size_t len;

    if (net_parse_ipv4(host, &ip)) {
        *out_host = (InetHost)ip;
        return noErr;
    }

    len = strlen(host);
    if (len == 0 || len >= sizeof(host_copy)) return paramErr;
    memcpy(host_copy, host, len + 1);

    svc = OTOpenInternetServices(kDefaultInternetServicesPath, 0, &err);
    if (err != noErr || svc == kOTInvalidProviderRef) {
        return (err != noErr) ? err : kOTBadReferenceErr;
    }
    OTSetSynchronous(svc);
    OTSetBlocking(svc);

    memset(&hinfo, 0, sizeof(hinfo));
    err = OTInetStringToAddress(svc, host_copy, &hinfo);
    OTCloseProvider(svc);
    if (err != noErr) return err;

    *out_host = hinfo.addrs[0];
    return (*out_host != 0) ? noErr : kOTBadAddressErr;
}

OSErr net_ot_connect(NetConn *conn, const char *host, unsigned short port,
                     char *errbuf, short errsz) {
    InetHost host_ip = 0;
    OTConfigurationRef cfg;
    EndpointRef ep;
    OSStatus err = noErr;
    InetAddress addr;
    TCall sndCall;

    if (!gOTReady) {
        if (errbuf && errsz > 0) snprintf(errbuf, (size_t)errsz, "Open Transport is not initialized");
        return openErr;
    }

    err = ot_resolve_host(host, &host_ip);
    if (err != noErr) {
        if (errbuf && errsz > 0) {
            snprintf(errbuf, (size_t)errsz, "Could not resolve %s (OT %ld)", host, (long)err);
        }
        return (OSErr)err;
    }

    cfg = OTCreateConfiguration(kTCPName);
    if (cfg == kOTInvalidConfigurationPtr || cfg == kOTNoMemoryConfigurationPtr) {
        if (errbuf && errsz > 0) snprintf(errbuf, (size_t)errsz, "OTCreateConfiguration failed");
        return memFullErr;
    }

    ep = OTOpenEndpoint(cfg, 0, NULL, &err);
    if (err != noErr || ep == kOTInvalidEndpointRef) {
        if (errbuf && errsz > 0) {
            snprintf(errbuf, (size_t)errsz, "OTOpenEndpoint failed (%ld)", (long)err);
        }
        return (OSErr)((err != noErr) ? err : openErr);
    }

    OTSetSynchronous(ep);
    OTSetBlocking(ep);

    err = OTBind(ep, NULL, NULL);
    if (err != noErr) {
        OTCloseProvider(ep);
        if (errbuf && errsz > 0) {
            snprintf(errbuf, (size_t)errsz, "OTBind failed (%ld)", (long)err);
        }
        return (OSErr)err;
    }

    OTInitInetAddress(&addr, (InetPort)port, host_ip);
    memset(&sndCall, 0, sizeof(sndCall));
    sndCall.addr.buf = (UInt8 *)&addr;
    sndCall.addr.len = sizeof(addr);

    err = OTConnect(ep, &sndCall, NULL);
    if (err != noErr) {
        OTCloseProvider(ep);
        if (errbuf && errsz > 0) {
            snprintf(errbuf, (size_t)errsz, "Connect to %s:%u failed (OT %ld)",
                     host, (unsigned)port, (long)err);
        }
        return (OSErr)err;
    }

    conn->stack = kNetStackOT;
    conn->ep = (void *)ep;
    return noErr;
}

OSErr net_ot_send(NetConn *conn, const void *buf, long len) {
    EndpointRef ep = (EndpointRef)conn->ep;
    const unsigned char *p = (const unsigned char *)buf;
    long left = len;

    while (left > 0) {
        OTResult sent = OTSnd(ep, (void *)p, (OTByteCount)left, 0);
        if (sent < 0) {
            if (sent == kOTFlowErr) continue;
            return (OSErr)sent;
        }
        if (sent == 0) return ioErr;
        p += sent;
        left -= sent;
    }
    return noErr;
}

OSErr net_ot_recv(NetConn *conn, void *buf, long max_len, long *out_len) {
    EndpointRef ep = (EndpointRef)conn->ep;
    OTFlags flags = 0;
    OTResult got;

    *out_len = 0;
    for (;;) {
        got = OTRcv(ep, buf, (OTByteCount)max_len, &flags);
        if (got >= 0) {
            *out_len = (long)got;
            return noErr;
        }
        if (got == kOTNoDataErr) {
            *out_len = 0;
            return noErr;
        }
        if (got == kOTLookErr) {
            OTResult look = OTLook(ep);
            if (look == T_ORDREL) {
                OTRcvOrderlyDisconnect(ep);
                *out_len = 0;
                return noErr;
            }
            if (look == T_DISCONNECT) {
                OTRcvDisconnect(ep, NULL);
                *out_len = 0;
                return noErr;
            }
            continue;
        }
        return (OSErr)got;
    }
}

void net_ot_close(NetConn *conn) {
    if (conn->ep) {
        EndpointRef ep = (EndpointRef)conn->ep;
        OTSndOrderlyDisconnect(ep);
        OTCloseProvider(ep);
        conn->ep = NULL;
    }
}
