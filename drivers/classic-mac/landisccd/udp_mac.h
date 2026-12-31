/*
 * udp_mac.h - Classic Mac OS UDP transport (Open Transport + MacTCP fallback)
 * MIT License - CraZyP Productions
 */

#ifndef LANDISC_UDP_MAC_H
#define LANDISC_UDP_MAC_H

#include <stddef.h>
#include <stdint.h>

#define LDCD_NET_NONE   0
#define LDCD_NET_OT     1
#define LDCD_NET_MACTCP 2

typedef struct {
    int      stack;
    void    *handle;      /* OT EndpointRef or MacTCP UDP stream state */
    uint8_t  mac_addr[6];
} MacUDPTransport;

int  mac_udp_init(MacUDPTransport *t);
void mac_udp_shutdown(MacUDPTransport *t);

int  mac_udp_exchange(void *ctx,
                      uint32_t server_ip_be,
                      uint16_t server_port,
                      const uint8_t *req, size_t req_len,
                      uint8_t *resp, size_t resp_cap,
                      uint32_t timeout_ms);

/* Backend hooks */
int  mac_udp_ot_init(MacUDPTransport *t);
void mac_udp_ot_shutdown(MacUDPTransport *t);
int  mac_udp_ot_exchange(MacUDPTransport *t,
                         uint32_t server_ip_be,
                         uint16_t server_port,
                         const uint8_t *req, size_t req_len,
                         uint8_t *resp, size_t resp_cap,
                         uint32_t timeout_ms);

int  mac_udp_mactcp_init(MacUDPTransport *t);
void mac_udp_mactcp_shutdown(MacUDPTransport *t);
int  mac_udp_mactcp_exchange(MacUDPTransport *t,
                             uint32_t server_ip_be,
                             uint16_t server_port,
                             const uint8_t *req, size_t req_len,
                             uint8_t *resp, size_t resp_cap,
                             uint32_t timeout_ms);

#endif /* LANDISC_UDP_MAC_H */
