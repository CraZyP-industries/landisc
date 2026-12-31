/*
 * iscsi9x_client.h - Clean-room RFC 3720 iSCSI Initiator Client (POSIX & Win9x)
 *
 * Uses Winsock 1.1/2.2 on Windows 95/98/ME and BSD sockets on POSIX.
 * License: MIT (CraZyP LanDisc)
 */

#ifndef LANDISC9X_ISCSI_CLIENT_H
#define LANDISC9X_ISCSI_CLIENT_H

#include <stdint.h>
#include <stddef.h>
#include "../shared/landisc9x_ioctl.h"

#ifdef _WIN32
#include <winsock2.h>
typedef SOCKET ld9x_sock_t;
#define LD9X_INVALID_SOCK INVALID_SOCKET
#else
typedef int ld9x_sock_t;
#define LD9X_INVALID_SOCK (-1)
#endif

#define LANDISC9X_ISCSI_DEFAULT_PORT 3260u
#define LANDISC9X_ISCSI_MAX_TARGETS  32
#define LANDISC9X_ISCSI_IQN_PREFIX   "iqn.2026-12.productions.crazyp.landisc"

typedef struct _LD9X_ISCSI_SESSION {
    ld9x_sock_t sock;
    char        host[128];
    uint16_t    port;
    char        target_iqn[256];
    char        initiator_iqn[128];
    uint32_t    cmd_sn;
    uint32_t    exp_stat_sn;
    uint32_t    next_itt;
    uint8_t     isid[6];
    int         connected;
} LD9X_ISCSI_SESSION;

typedef struct _LD9X_ISCSI_SCSI_RESULT {
    uint8_t  scsi_status;
    uint8_t  sense_len;
    uint8_t  sense[LANDISC9X_MAX_SENSE];
    uint32_t data_in_len;
} LD9X_ISCSI_SCSI_RESULT;

int  ld9x_iscsi_net_init(void);
void ld9x_iscsi_net_cleanup(void);
void ld9x_iscsi_format_iqn(const char *slot_or_iqn, char *out, size_t out_sz);
int  ld9x_iscsi_parse_hostport(const char *addr, char *host_out, size_t host_sz, uint16_t *port_out);

int  ld9x_iscsi_connect(LD9X_ISCSI_SESSION *sess, const char *host, uint16_t port,
                        const char *slot_or_iqn, int timeout_ms);
void ld9x_iscsi_close(LD9X_ISCSI_SESSION *sess);
int  ld9x_iscsi_scsi_cmd(LD9X_ISCSI_SESSION *sess,
                         const uint8_t *cdb, uint8_t cdb_len,
                         uint32_t data_dir,
                         const uint8_t *data_out, uint32_t data_out_len,
                         uint8_t *data_in, uint32_t data_in_max,
                         LD9X_ISCSI_SCSI_RESULT *result);
int  ld9x_iscsi_discover(const char *host, uint16_t port, int timeout_ms,
                         char targets[][256], int max_targets);

#endif /* LANDISC9X_ISCSI_CLIENT_H */
