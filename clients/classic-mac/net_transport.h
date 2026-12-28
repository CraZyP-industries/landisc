/*
 * net_transport.h - Classic Mac OS TCP transport abstraction
 *
 * Runtime auto-detection:
 *   1. Open Transport (System 7.5.3 - Mac OS 9.2.2, 68k and PowerPC)
 *   2. MacTCP         (System 7.0 - 7.5.1, 68k and PowerPC)
 *   3. None           (caller falls back to _LANDISC File Manager share)
 *
 * MIT License - CraZyP Productions
 */

#ifndef LANDISC_NET_TRANSPORT_H
#define LANDISC_NET_TRANSPORT_H

#include <MacTypes.h>

typedef enum {
    kNetModeAuto      = 0, /* Try OT -> MacTCP -> _LANDISC fallback */
    kNetModeShareOnly = 1  /* Always use _LANDISC File Manager share */
} NetMode;

typedef enum {
    kNetStackNone   = 0,
    kNetStackOT     = 1,
    kNetStackMacTCP = 2
} NetStack;

typedef struct {
    NetStack      stack;
    void         *ep;         /* Open Transport EndpointRef */
    unsigned long stream;     /* MacTCP StreamPtr */
    short         driverRef;  /* MacTCP .IPP driver refNum */
    Ptr           rcvBuf;     /* MacTCP stream receive buffer */
} NetConn;

/* Detect and initialize the best available TCP/IP stack. */
NetStack net_init(void);

/* Shut down any initialized TCP/IP stack before exit. */
void net_shutdown(void);

/* Return the currently initialized stack. */
NetStack net_active_stack(void);

/* Human-readable stack name ("Open Transport", "MacTCP", or "None"). */
const char *net_stack_name(NetStack stack);

/* Parse a dotted-quad IPv4 address into a 32-bit network-order integer. */
Boolean net_parse_ipv4(const char *host, unsigned long *out_ip);

/* Open a synchronous TCP connection to host:port. */
OSErr net_connect(NetConn *conn, const char *host, unsigned short port,
                  char *errbuf, short errsz);

/* Send all len bytes on an open connection. */
OSErr net_send(NetConn *conn, const void *buf, long len);

/* Receive up to max_len bytes. Sets *out_len = 0 and returns noErr on EOF. */
OSErr net_recv(NetConn *conn, void *buf, long max_len, long *out_len);

/* Close and release connection resources. */
void net_close(NetConn *conn);

/* Internal backend hooks (implemented in net_ot.c and net_mactcp.c). */
Boolean net_ot_init(void);
void    net_ot_shutdown(void);
OSErr   net_ot_connect(NetConn *conn, const char *host, unsigned short port,
                       char *errbuf, short errsz);
OSErr   net_ot_send(NetConn *conn, const void *buf, long len);
OSErr   net_ot_recv(NetConn *conn, void *buf, long max_len, long *out_len);
void    net_ot_close(NetConn *conn);

Boolean net_mactcp_init(void);
void    net_mactcp_shutdown(void);
OSErr   net_mactcp_connect(NetConn *conn, const char *host, unsigned short port,
                           char *errbuf, short errsz);
OSErr   net_mactcp_send(NetConn *conn, const void *buf, long len);
OSErr   net_mactcp_recv(NetConn *conn, void *buf, long max_len, long *out_len);
void    net_mactcp_close(NetConn *conn);

#endif /* LANDISC_NET_TRANSPORT_H */
