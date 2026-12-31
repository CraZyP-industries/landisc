/*
 * landisc9x.c - LanDisc Windows 95 / 98 / ME User-Mode iSCSI Bridge Daemon
 *
 * Opens \\.\LANDISC.VXD via DeviceIoControl, bridges SCSI requests over
 * RFC 3720 iSCSI (TCP :3260), and listens on 127.0.0.1:2095 for commands from
 * landisc9xctl.exe (Win9x does not support CreateNamedPipe servers).
 *
 * Built for PE32 subsystem 4.00 (Windows 95+) with zero NT-only APIs.
 * License: MIT (CraZyP LanDisc)
 */

#ifndef WIN32_LEAN_AND_MEAN
#define WIN32_LEAN_AND_MEAN
#endif
#include <winsock2.h>
#include <windows.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <ctype.h>

#include "../shared/landisc9x_ioctl.h"
#include "../shared/scsi9x_util.h"
#include "iscsi9x_client.h"

typedef struct _UNIT_WORKER {
    int                active;
    volatile LONG      stop_flag;
    uint32_t           unit_index;
    char               drive_letter;
    char               host[128];
    uint16_t           port;
    char               slot[128];
    HANDLE             thread;
    LD9X_ISCSI_SESSION session;
} UNIT_WORKER;

static CRITICAL_SECTION g_lock;
static HANDLE           g_vxd = INVALID_HANDLE_VALUE;
static UNIT_WORKER      g_units[LANDISC9X_MAX_UNITS];
static volatile LONG    g_shutdown = 0;

static DWORD WINAPI unit_worker_proc(LPVOID param) {
    UNIT_WORKER *w = (UNIT_WORKER *)param;
    size_t req_sz  = sizeof(LANDISC9X_SCSI_REQUEST) + LANDISC9X_MAX_DATA;
    size_t resp_sz = sizeof(LANDISC9X_SCSI_RESPONSE) + LANDISC9X_MAX_DATA;
    uint8_t *req_buf  = (uint8_t *)malloc(req_sz);
    uint8_t *resp_buf = (uint8_t *)malloc(resp_sz);

    if (!req_buf || !resp_buf) {
        free(req_buf);
        free(resp_buf);
        return 1;
    }

    while (!w->stop_flag && !g_shutdown) {
        LANDISC9X_UNIT_SELECT sel;
        DWORD bytes = 0;

        sel.UnitIndex = w->unit_index;
        if (!DeviceIoControl(g_vxd, IOCTL_LANDISC9X_FETCH_REQUEST,
                             &sel, sizeof(sel), req_buf, (DWORD)req_sz, &bytes, NULL)) {
            Sleep(10);
            continue;
        }
        if (bytes < sizeof(LANDISC9X_SCSI_REQUEST)) {
            Sleep(10);
            continue;
        }

        {
            LANDISC9X_SCSI_REQUEST *req = (LANDISC9X_SCSI_REQUEST *)req_buf;
            LANDISC9X_SCSI_RESPONSE *resp = (LANDISC9X_SCSI_RESPONSE *)resp_buf;
            uint8_t *data_out = (req->DataDirection == LANDISC9X_DIR_OUT) ? (req_buf + sizeof(*req)) : NULL;
            uint8_t *data_in  = (req->DataDirection == LANDISC9X_DIR_IN)  ? (resp_buf + sizeof(*resp)) : NULL;
            LD9X_ISCSI_SCSI_RESULT res;
            int rc;

            memset(resp, 0, sizeof(*resp));
            resp->RequestId = req->RequestId;
            resp->UnitIndex = w->unit_index;

            if (!w->session.connected) {
                if (ld9x_iscsi_connect(&w->session, w->host, w->port, w->slot, 10000) != 0) {
                    resp->TransportStatus = LANDISC9X_XPORT_DISCONNECTED;
                    DeviceIoControl(g_vxd, IOCTL_LANDISC9X_COMPLETE_REQUEST,
                                    resp, sizeof(*resp), NULL, 0, &bytes, NULL);
                    continue;
                }
            }

            rc = ld9x_iscsi_scsi_cmd(&w->session, req->Cdb, req->CdbLength, req->DataDirection,
                                     data_out, (req->DataDirection == LANDISC9X_DIR_OUT) ? req->ExpectedDataLen : 0u,
                                     data_in,  (req->DataDirection == LANDISC9X_DIR_IN)  ? req->ExpectedDataLen : 0u,
                                     &res);
            if (rc != 0 && !w->stop_flag && !g_shutdown) {
                ld9x_iscsi_close(&w->session);
                if (ld9x_iscsi_connect(&w->session, w->host, w->port, w->slot, 10000) == 0) {
                    rc = ld9x_iscsi_scsi_cmd(&w->session, req->Cdb, req->CdbLength, req->DataDirection,
                                             data_out, (req->DataDirection == LANDISC9X_DIR_OUT) ? req->ExpectedDataLen : 0u,
                                             data_in,  (req->DataDirection == LANDISC9X_DIR_IN)  ? req->ExpectedDataLen : 0u,
                                             &res);
                }
            }

            if (rc == 0) {
                resp->TransportStatus = LANDISC9X_XPORT_OK;
                resp->ScsiStatus      = res.scsi_status;
                resp->SenseLength     = res.sense_len;
                if (res.sense_len > 0) memcpy(resp->SenseData, res.sense, res.sense_len);
                resp->DataLength = (req->DataDirection == LANDISC9X_DIR_IN) ? res.data_in_len : 0u;
            } else {
                resp->TransportStatus = LANDISC9X_XPORT_DISCONNECTED;
                resp->DataLength      = 0;
            }

            DeviceIoControl(g_vxd, IOCTL_LANDISC9X_COMPLETE_REQUEST,
                            resp, (DWORD)(sizeof(*resp) + resp->DataLength), NULL, 0, &bytes, NULL);
        }
    }

    ld9x_iscsi_close(&w->session);
    free(req_buf);
    free(resp_buf);
    return 0;
}

static int find_unit(const char *spec) {
    uint32_t i;
    if (!spec || spec[0] == '\0') return -1;
    if (isdigit((unsigned char)spec[0]) && spec[1] == '\0') {
        uint32_t idx = (uint32_t)(spec[0] - '0');
        if (idx < LANDISC9X_MAX_UNITS && g_units[idx].active) return (int)idx;
        return -1;
    }
    if (isalpha((unsigned char)spec[0])) {
        char letter = (char)toupper((unsigned char)spec[0]);
        for (i = 0; i < LANDISC9X_MAX_UNITS; i++) {
            if (g_units[i].active && g_units[i].drive_letter == letter) return (int)i;
        }
    }
    return -1;
}

static void handle_attach(const char *addr, const char *slot, const char *drv, char *reply, size_t rsz) {
    char host[128];
    uint16_t port = (uint16_t)LANDISC9X_ISCSI_DEFAULT_PORT;
    char letter = 0;
    LD9X_ISCSI_SESSION sess;
    LANDISC9X_ATTACH_UNIT req;
    DWORD bytes = 0;

    if (ld9x_iscsi_parse_hostport(addr, host, sizeof(host), &port) != 0) {
        snprintf(reply, rsz, "ERR invalid server address\n");
        return;
    }
    if (drv && drv[0] != '\0' && strcmp(drv, "-") != 0) {
        letter = (char)toupper((unsigned char)drv[0]);
        if (letter < 'D' || letter > 'Z') {
            snprintf(reply, rsz, "ERR drive letter must be D:-Z:\n");
            return;
        }
    }
    if (ld9x_iscsi_connect(&sess, host, port, slot, 10000) != 0) {
        snprintf(reply, rsz, "ERR failed to connect to %s:%u slot %s\n", host, (unsigned)port, slot);
        return;
    }

    memset(&req, 0, sizeof(req));
    req.UnitIndex   = 0xFFFFFFFFu;
    req.DriveLetter = (uint8_t)letter;
    if (!DeviceIoControl(g_vxd, IOCTL_LANDISC9X_ATTACH_UNIT, &req, sizeof(req),
                         &req, sizeof(req), &bytes, NULL)) {
        ld9x_iscsi_close(&sess);
        snprintf(reply, rsz, "ERR VXD attach failed (err=%lu)\n", (unsigned long)GetLastError());
        return;
    }

    EnterCriticalSection(&g_lock);
    {
        UNIT_WORKER *w = &g_units[req.UnitIndex];
        memset(w, 0, sizeof(*w));
        w->active       = 1;
        w->unit_index   = req.UnitIndex;
        w->drive_letter = (char)req.DriveLetter;
        snprintf(w->host, sizeof(w->host), "%s", host);
        w->port         = port;
        snprintf(w->slot, sizeof(w->slot), "%s", slot);
        w->session      = sess;
        w->thread       = CreateThread(NULL, 0, unit_worker_proc, w, 0, NULL);
    }
    LeaveCriticalSection(&g_lock);

    snprintf(reply, rsz, "OK attached unit=%u drive=%c: target=%s:%u slot=%s\n",
             req.UnitIndex, req.DriveLetter ? req.DriveLetter : '-', host, (unsigned)port, slot);
}

static void handle_detach(const char *spec, char *reply, size_t rsz) {
    int idx;
    HANDLE th = NULL;
    LANDISC9X_UNIT_SELECT sel;
    DWORD bytes = 0;

    EnterCriticalSection(&g_lock);
    idx = find_unit(spec);
    if (idx < 0) {
        LeaveCriticalSection(&g_lock);
        snprintf(reply, rsz, "ERR no attached unit matching '%s'\n", spec ? spec : "");
        return;
    }
    g_units[idx].stop_flag = 1;
    th = g_units[idx].thread;
    LeaveCriticalSection(&g_lock);

    if (th) { WaitForSingleObject(th, 5000); CloseHandle(th); }
    sel.UnitIndex = (uint32_t)idx;
    DeviceIoControl(g_vxd, IOCTL_LANDISC9X_DETACH_UNIT, &sel, sizeof(sel), NULL, 0, &bytes, NULL);

    EnterCriticalSection(&g_lock);
    g_units[idx].active = 0;
    g_units[idx].thread = NULL;
    LeaveCriticalSection(&g_lock);

    snprintf(reply, rsz, "OK detached unit=%d\n", idx);
}

static void handle_refresh(const char *spec, char *reply, size_t rsz) {
    int idx;
    LANDISC9X_UNIT_SELECT sel;
    DWORD bytes = 0;

    EnterCriticalSection(&g_lock);
    idx = find_unit(spec);
    LeaveCriticalSection(&g_lock);
    if (idx < 0) {
        snprintf(reply, rsz, "ERR no attached unit matching '%s'\n", spec ? spec : "");
        return;
    }
    sel.UnitIndex = (uint32_t)idx;
    if (!DeviceIoControl(g_vxd, IOCTL_LANDISC9X_NOTIFY_MEDIA_CHANGE, &sel, sizeof(sel), NULL, 0, &bytes, NULL)) {
        snprintf(reply, rsz, "ERR refresh failed (err=%lu)\n", (unsigned long)GetLastError());
        return;
    }
    snprintf(reply, rsz, "OK refreshed unit=%d\n", idx);
}

static void handle_status(char *reply, size_t rsz) {
    uint32_t i;
    int cnt = 0;
    size_t off = (size_t)snprintf(reply, rsz, "OK\n");
    EnterCriticalSection(&g_lock);
    for (i = 0; i < LANDISC9X_MAX_UNITS; i++) {
        if (g_units[i].active) {
            off += (size_t)snprintf(reply + off, rsz - off,
                                    "unit=%u drive=%c: server=%s:%u slot=%s connected=%d\n",
                                    g_units[i].unit_index,
                                    g_units[i].drive_letter ? g_units[i].drive_letter : '-',
                                    g_units[i].host, (unsigned)g_units[i].port,
                                    g_units[i].slot, g_units[i].session.connected);
            cnt++;
        }
    }
    LeaveCriticalSection(&g_lock);
    if (cnt == 0) snprintf(reply + off, rsz - off, "(no units attached)\n");
}

static void dispatch_line(const char *line, char *reply, size_t rsz) {
    char cmd[32], a1[160], a2[160], a3[32];
    int n;
    cmd[0] = a1[0] = a2[0] = a3[0] = '\0';
    n = sscanf(line, "%31s %159s %159s %31s", cmd, a1, a2, a3);
    if (n < 1) { snprintf(reply, rsz, "ERR empty command\n"); return; }
    if (_stricmp(cmd, "ATTACH") == 0 && n >= 3) handle_attach(a1, a2, (n >= 4) ? a3 : NULL, reply, rsz);
    else if (_stricmp(cmd, "DETACH") == 0 && n >= 2) handle_detach(a1, reply, rsz);
    else if (_stricmp(cmd, "REFRESH") == 0 && n >= 2) handle_refresh(a1, reply, rsz);
    else if (_stricmp(cmd, "STATUS") == 0) handle_status(reply, rsz);
    else snprintf(reply, rsz, "ERR unknown command\n");
}

static BOOL WINAPI ctrl_handler(DWORD type) {
    (void)type;
    g_shutdown = 1;
    return TRUE;
}

int main(void) {
    SOCKET lfd;
    struct sockaddr_in sin;

    InitializeCriticalSection(&g_lock);
    if (ld9x_iscsi_net_init() != 0) {
        fprintf(stderr, "Error: Winsock initialization failed.\n");
        return 1;
    }

    g_vxd = CreateFileA(LANDISC9X_VXD_PATH, 0, 0, NULL, 0, FILE_FLAG_DELETE_ON_CLOSE, NULL);
    if (g_vxd == INVALID_HANDLE_VALUE) {
        fprintf(stderr, "Error: cannot load %s (err=%lu). Copy LANDISC.VXD to WINDOWS\\SYSTEM.\n",
                LANDISC9X_VXD_PATH, (unsigned long)GetLastError());
        ld9x_iscsi_net_cleanup();
        return 1;
    }

    lfd = socket(AF_INET, SOCK_STREAM, IPPROTO_TCP);
    if (lfd == INVALID_SOCKET) {
        CloseHandle(g_vxd);
        ld9x_iscsi_net_cleanup();
        return 1;
    }
    memset(&sin, 0, sizeof(sin));
    sin.sin_family      = AF_INET;
    sin.sin_addr.s_addr = inet_addr(LANDISC9X_CTL_HOST);
    sin.sin_port        = htons((u_short)LANDISC9X_CTL_PORT);
    if (bind(lfd, (struct sockaddr *)&sin, sizeof(sin)) != 0 || listen(lfd, 4) != 0) {
        fprintf(stderr, "Error: cannot bind control socket %s:%u.\n",
                LANDISC9X_CTL_HOST, (unsigned)LANDISC9X_CTL_PORT);
        closesocket(lfd);
        CloseHandle(g_vxd);
        ld9x_iscsi_net_cleanup();
        return 1;
    }

    SetConsoleCtrlHandler(ctrl_handler, TRUE);
    printf("CraZyP LanDisc Windows 9x bridge running (control %s:%u). Ctrl+C to stop.\n",
           LANDISC9X_CTL_HOST, (unsigned)LANDISC9X_CTL_PORT);

    while (!g_shutdown) {
        fd_set rfds;
        struct timeval tv;
        FD_ZERO(&rfds);
        FD_SET(lfd, &rfds);
        tv.tv_sec = 0;
        tv.tv_usec = 250000;
        if (select(0, &rfds, NULL, NULL, &tv) > 0) {
            SOCKET cfd = accept(lfd, NULL, NULL);
            if (cfd != INVALID_SOCKET) {
                char req[512], reply[2048];
                int got = recv(cfd, req, sizeof(req) - 1, 0);
                if (got > 0) {
                    req[got] = '\0';
                    dispatch_line(req, reply, sizeof(reply));
                    send(cfd, reply, (int)strlen(reply), 0);
                }
                closesocket(cfd);
            }
        }
    }

    {
        uint32_t i;
        char dummy[128], spec[8];
        for (i = 0; i < LANDISC9X_MAX_UNITS; i++) {
            if (g_units[i].active) {
                snprintf(spec, sizeof(spec), "%u", i);
                handle_detach(spec, dummy, sizeof(dummy));
            }
        }
    }

    closesocket(lfd);
    CloseHandle(g_vxd);
    ld9x_iscsi_net_cleanup();
    DeleteCriticalSection(&g_lock);
    return 0;
}
