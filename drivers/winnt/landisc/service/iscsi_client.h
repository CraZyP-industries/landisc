/*
 * iscsi_client.h - Clean-room RFC 3720 iSCSI Initiator Client (POSIX & Win32)
 *
 * Speaks standard RFC 3720 iSCSI to LanDisc's TCP port 3260 target:
 *   - Discovery session (SendTargets=All)
 *   - Normal session login (AuthMethod=None, MaxRecvDataSegmentLength=262144)
 *   - SCSI Command / Data-In / SCSI Response PDUs (including Sense Data)
 *   - NOP-Out keepalive and clean Logout
 *
 * License: MIT (CraZyP LanDisc)
 */

#ifndef LANDISC_ISCSI_CLIENT_H
#define LANDISC_ISCSI_CLIENT_H

#include <stdint.h>
#include <stddef.h>
#include "../shared/landisc_ioctl.h"

#ifdef _WIN32
#include <winsock2.h>
typedef SOCKET ld_sock_t;
#define LD_INVALID_SOCK INVALID_SOCKET
#else
typedef int ld_sock_t;
#define LD_INVALID_SOCK (-1)
#endif

#define LANDISC_ISCSI_DEFAULT_PORT 3260
#define LANDISC_ISCSI_MAX_TARGETS  32
#define LANDISC_ISCSI_IQN_PREFIX   "iqn.2026-12.productions.crazyp.landisc"

typedef struct _LD_ISCSI_SESSION {
    ld_sock_t sock;
    char      host[128];
    uint16_t  port;
    char      target_iqn[256];
    char      initiator_iqn[128];
    uint32_t  cmd_sn;
    uint32_t  exp_stat_sn;
    uint32_t  next_itt;
    uint8_t   isid[6];
    uint32_t  max_recv_seg;
    int       connected;
} LD_ISCSI_SESSION;

typedef struct _LD_ISCSI_SCSI_RESULT {
    uint8_t  scsi_status;
    uint8_t  sense_len;
    uint8_t  sense[LANDISC_MAX_SENSE];
    uint32_t data_in_len;
} LD_ISCSI_SCSI_RESULT;

/* Initialize/cleanup socket subsystem (needed on Win32, no-op on POSIX) */
int  ld_iscsi_net_init(void);
void ld_iscsi_net_cleanup(void);

/* Build full target IQN from slot name (e.g. "disc1" -> "iqn.2026-12.productions.crazyp.landisc:disc1").
 * If slot_or_iqn already starts with "iqn.", it is copied verbatim. */
void ld_iscsi_format_iqn(const char *slot_or_iqn, char *out, size_t out_sz);

/* Parse "host" or "host:port" into host buffer and port (defaults to 3260). */
int  ld_iscsi_parse_hostport(const char *addr, char *host_out, size_t host_sz, uint16_t *port_out);

/* Connect and log in to a Normal session for target_iqn (or slot name). */
int  ld_iscsi_connect(LD_ISCSI_SESSION *sess, const char *host, uint16_t port,
                      const char *slot_or_iqn, int timeout_ms);

/* Log out and close TCP socket. */
void ld_iscsi_close(LD_ISCSI_SESSION *sess);

/* Execute one SCSI command over an open Normal session.
 * Returns 0 on transport success (inspect result->scsi_status for GOOD vs CHECK CONDITION),
 * or negative error code on TCP/protocol failure. */
int  ld_iscsi_scsi_cmd(LD_ISCSI_SESSION *sess,
                       const uint8_t *cdb, uint8_t cdb_len,
                       uint32_t data_dir,
                       const uint8_t *data_out, uint32_t data_out_len,
                       uint8_t *data_in, uint32_t data_in_max,
                       LD_ISCSI_SCSI_RESULT *result);

/* Discover available targets via SendTargets=All.
 * Fills targets[0..max_targets-1] with null-terminated TargetName strings.
 * Returns number of targets found (>= 0), or negative on error. */
int  ld_iscsi_discover(const char *host, uint16_t port, int timeout_ms,
                       char targets[][256], int max_targets);

#endif /* LANDISC_ISCSI_CLIENT_H */
