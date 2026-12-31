/*
 * landiscdrv.c - LanDisc Windows NT 4.0 / 2000 / XP User-Mode iSCSI Bridge Service
 *
 * Bridges SCSI requests from landisc.sys (\Device\LanDiscCtl) over RFC 3720
 * iSCSI (TCP port 3260) to one or more LanDisc server slots, and serves control
 * commands from landiscctl.exe over \\.\pipe\LanDiscDrv.
 *
 * Usage:
 *   landiscdrv.exe              (runs as Windows NT service "LanDiscSvc")
 *   landiscdrv.exe --console    (runs interactively in a console window)
 *
 * License: MIT (CraZyP LanDisc)
 */

#ifndef WIN32_LEAN_AND_MEAN
#define WIN32_LEAN_AND_MEAN
#endif
#include <winsock2.h>
#include <windows.h>
#include <winioctl.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <ctype.h>

#include "../shared/landisc_ioctl.h"
#include "../shared/scsi_util.h"
#include "iscsi_client.h"

typedef struct _UNIT_WORKER {
    int              active;
    volatile LONG    stop_flag;
    uint32_t         unit_index;
    char             drive_letter;
    char             host[128];
    uint16_t         port;
    char             slot[128];
    HANDLE           thread;
    HANDLE           ctl_handle;
    LD_ISCSI_SESSION session;
} UNIT_WORKER;

static CRITICAL_SECTION g_lock;
static UNIT_WORKER      g_units[LANDISC_MAX_UNITS];
static volatile LONG    g_shutdown = 0;
static int              g_console_mode = 0;

static SERVICE_STATUS        g_svc_status;
static SERVICE_STATUS_HANDLE g_svc_handle = NULL;

static void log_msg(const char *fmt, ...) {
    if (!g_console_mode) return;
    va_list ap;
    va_start(ap, fmt);
    vfprintf(stderr, fmt, ap);
    fprintf(stderr, "\n");
    va_end(ap);
}

static HANDLE open_ctl_device(void) {
    return CreateFileA(
        LANDISC_CTL_WIN32_PATH,
        GENERIC_READ | GENERIC_WRITE,
        FILE_SHARE_READ | FILE_SHARE_WRITE,
        NULL,
        OPEN_EXISTING,
        FILE_ATTRIBUTE_NORMAL,
        NULL
    );
}

static DWORD WINAPI unit_worker_proc(LPVOID param) {
    UNIT_WORKER *w = (UNIT_WORKER *)param;
    size_t req_buf_sz  = sizeof(LANDISC_SCSI_REQUEST) + LANDISC_MAX_DATA;
    size_t resp_buf_sz = sizeof(LANDISC_SCSI_RESPONSE) + LANDISC_MAX_DATA;
    uint8_t *req_buf  = (uint8_t *)malloc(req_buf_sz);
    uint8_t *resp_buf = (uint8_t *)malloc(resp_buf_sz);

    if (!req_buf || !resp_buf) {
        free(req_buf);
        free(resp_buf);
        return 1;
    }

    log_msg("[unit %u] worker started (%c: -> %s:%u slot %s)",
            w->unit_index, w->drive_letter ? w->drive_letter : '?',
            w->host, (unsigned)w->port, w->slot);

    while (!w->stop_flag && !g_shutdown) {
        LANDISC_UNIT_SELECT sel;
        DWORD bytes_ret = 0;
        BOOL ok;

        sel.UnitIndex = w->unit_index;
        ok = DeviceIoControl(
            w->ctl_handle,
            IOCTL_LANDISC_FETCH_REQUEST,
            &sel, sizeof(sel),
            req_buf, (DWORD)req_buf_sz,
            &bytes_ret,
            NULL
        );

        if (!ok) {
            DWORD err = GetLastError();
            if (err == ERROR_SEM_TIMEOUT || err == WAIT_TIMEOUT || err == ERROR_IO_PENDING) {
                continue;
            }
            if (w->stop_flag || g_shutdown) {
                break;
            }
            Sleep(100);
            continue;
        }

        if (bytes_ret < sizeof(LANDISC_SCSI_REQUEST)) {
            continue;
        }

        {
            LANDISC_SCSI_REQUEST *req = (LANDISC_SCSI_REQUEST *)req_buf;
            LANDISC_SCSI_RESPONSE *resp = (LANDISC_SCSI_RESPONSE *)resp_buf;
            uint8_t *data_out = (req->DataDirection == LANDISC_DIR_OUT) ? (req_buf + sizeof(LANDISC_SCSI_REQUEST)) : NULL;
            uint8_t *data_in  = (req->DataDirection == LANDISC_DIR_IN)  ? (resp_buf + sizeof(LANDISC_SCSI_RESPONSE)) : NULL;
            LD_ISCSI_SCSI_RESULT res;
            int rc;

            memset(resp, 0, sizeof(*resp));
            resp->RequestId = req->RequestId;
            resp->UnitIndex = w->unit_index;

            if (!w->session.connected) {
                if (ld_iscsi_connect(&w->session, w->host, w->port, w->slot, 10000) != 0) {
                    resp->TransportStatus = LANDISC_XPORT_DISCONNECTED;
                    DeviceIoControl(w->ctl_handle, IOCTL_LANDISC_COMPLETE_REQUEST,
                                    resp, sizeof(*resp), NULL, 0, &bytes_ret, NULL);
                    continue;
                }
            }

            rc = ld_iscsi_scsi_cmd(
                &w->session,
                req->Cdb, req->CdbLength,
                req->DataDirection,
                data_out, (req->DataDirection == LANDISC_DIR_OUT) ? req->ExpectedDataLen : 0u,
                data_in,  (req->DataDirection == LANDISC_DIR_IN)  ? req->ExpectedDataLen : 0u,
                &res
            );

            /* Retry once after transparent reconnect on dropped TCP connection */
            if (rc != 0 && !w->stop_flag && !g_shutdown) {
                ld_iscsi_close(&w->session);
                if (ld_iscsi_connect(&w->session, w->host, w->port, w->slot, 10000) == 0) {
                    rc = ld_iscsi_scsi_cmd(
                        &w->session,
                        req->Cdb, req->CdbLength,
                        req->DataDirection,
                        data_out, (req->DataDirection == LANDISC_DIR_OUT) ? req->ExpectedDataLen : 0u,
                        data_in,  (req->DataDirection == LANDISC_DIR_IN)  ? req->ExpectedDataLen : 0u,
                        &res
                    );
                }
            }

            if (rc == 0) {
                resp->TransportStatus = LANDISC_XPORT_OK;
                resp->ScsiStatus      = res.scsi_status;
                resp->SenseLength     = res.sense_len;
                if (res.sense_len > 0) {
                    memcpy(resp->SenseData, res.sense, res.sense_len);
                }
                resp->DataLength = (req->DataDirection == LANDISC_DIR_IN) ? res.data_in_len : 0u;
            } else {
                resp->TransportStatus = LANDISC_XPORT_DISCONNECTED;
                resp->DataLength      = 0;
            }

            DeviceIoControl(
                w->ctl_handle,
                IOCTL_LANDISC_COMPLETE_REQUEST,
                resp, (DWORD)(sizeof(*resp) + resp->DataLength),
                NULL, 0,
                &bytes_ret,
                NULL
            );
        }
    }

    ld_iscsi_close(&w->session);
    free(req_buf);
    free(resp_buf);
    log_msg("[unit %u] worker exited", w->unit_index);
    return 0;
}

static int find_unit_by_spec(const char *spec) {
    int i;
    if (!spec || spec[0] == '\0') return -1;
    if (isdigit((unsigned char)spec[0]) && spec[1] == '\0') {
        int idx = spec[0] - '0';
        if (idx >= 0 && idx < LANDISC_MAX_UNITS && g_units[idx].active) {
            return idx;
        }
        return -1;
    }
    if (isalpha((unsigned char)spec[0])) {
        char letter = (char)toupper((unsigned char)spec[0]);
        for (i = 0; i < LANDISC_MAX_UNITS; i++) {
            if (g_units[i].active && g_units[i].drive_letter == letter) {
                return i;
            }
        }
    }
    return -1;
}

static void handle_attach(const char *addr, const char *slot, const char *drive_arg,
                          char *reply, size_t reply_sz) {
    char host[128];
    uint16_t port = LANDISC_ISCSI_DEFAULT_PORT;
    char letter = 0;
    HANDLE ctl;
    LANDISC_ATTACH_UNIT req;
    DWORD bytes = 0;
    LD_ISCSI_SESSION test_sess;

    if (ld_iscsi_parse_hostport(addr, host, sizeof(host), &port) != 0) {
        snprintf(reply, reply_sz, "ERR invalid server address\n");
        return;
    }
    if (drive_arg && drive_arg[0] != '\0' && strcmp(drive_arg, "-") != 0) {
        letter = (char)toupper((unsigned char)drive_arg[0]);
        if (letter < 'D' || letter > 'Z') {
            snprintf(reply, reply_sz, "ERR drive letter must be D:-Z:\n");
            return;
        }
    }

    /* Verify TCP/iSCSI connectivity before creating the kernel device */
    if (ld_iscsi_connect(&test_sess, host, port, slot, 10000) != 0) {
        snprintf(reply, reply_sz, "ERR failed to connect to iSCSI target %s:%u slot %s\n",
                 host, (unsigned)port, slot);
        return;
    }

    /* Consume any initial Unit Attention (06/28/00) so the first CDFS mount succeeds cleanly */
    {
        uint8_t tur_cdb[6];
        LD_ISCSI_SCSI_RESULT tur_res;
        memset(tur_cdb, 0, sizeof(tur_cdb));
        ld_iscsi_scsi_cmd(&test_sess, tur_cdb, 6, LANDISC_DIR_NONE, NULL, 0, NULL, 0, &tur_res);
    }

    ctl = open_ctl_device();
    if (ctl == INVALID_HANDLE_VALUE) {
        ld_iscsi_close(&test_sess);
        snprintf(reply, reply_sz, "ERR cannot open %s (is landisc.sys loaded? err=%lu)\n",
                 LANDISC_CTL_WIN32_PATH, (unsigned long)GetLastError());
        return;
    }

    memset(&req, 0, sizeof(req));
    req.UnitIndex   = 0xFFFFFFFFu;
    req.DriveLetter = (ld_u8)letter;
    if (!DeviceIoControl(ctl, IOCTL_LANDISC_ATTACH_UNIT, &req, sizeof(req),
                         &req, sizeof(req), &bytes, NULL)) {
        DWORD err = GetLastError();
        CloseHandle(ctl);
        ld_iscsi_close(&test_sess);
        snprintf(reply, reply_sz, "ERR IOCTL_LANDISC_ATTACH_UNIT failed (err=%lu)\n",
                 (unsigned long)err);
        return;
    }

    EnterCriticalSection(&g_lock);
    {
        UNIT_WORKER *w = &g_units[req.UnitIndex];
        memset(w, 0, sizeof(*w));
        w->active       = 1;
        w->stop_flag    = 0;
        w->unit_index   = req.UnitIndex;
        w->drive_letter = (char)req.DriveLetter;
        snprintf(w->host, sizeof(w->host), "%s", host);
        w->port         = port;
        snprintf(w->slot, sizeof(w->slot), "%s", slot);
        w->ctl_handle   = ctl;
        w->session      = test_sess;
        w->thread       = CreateThread(NULL, 0, unit_worker_proc, w, 0, NULL);
    }
    LeaveCriticalSection(&g_lock);

    snprintf(reply, reply_sz, "OK attached unit=%u drive=%c: target=%s:%u slot=%s\n",
             req.UnitIndex, req.DriveLetter ? req.DriveLetter : '-',
             host, (unsigned)port, slot);
}

static void handle_detach(const char *spec, char *reply, size_t reply_sz) {
    int idx;
    HANDLE th = NULL;
    HANDLE ctl = INVALID_HANDLE_VALUE;
    LANDISC_UNIT_SELECT sel;
    DWORD bytes = 0;

    EnterCriticalSection(&g_lock);
    idx = find_unit_by_spec(spec);
    if (idx < 0) {
        LeaveCriticalSection(&g_lock);
        snprintf(reply, reply_sz, "ERR no attached unit matching '%s'\n", spec ? spec : "");
        return;
    }
    g_units[idx].stop_flag = 1;
    th  = g_units[idx].thread;
    ctl = g_units[idx].ctl_handle;
    LeaveCriticalSection(&g_lock);

    sel.UnitIndex = (uint32_t)idx;
    {
        HANDLE det_ctl = open_ctl_device();
        if (det_ctl != INVALID_HANDLE_VALUE) {
            DeviceIoControl(det_ctl, IOCTL_LANDISC_DETACH_UNIT, &sel, sizeof(sel), NULL, 0, &bytes, NULL);
            CloseHandle(det_ctl);
        }
    }
    if (th != NULL) {
        WaitForSingleObject(th, 5000);
        CloseHandle(th);
    }
    if (ctl != INVALID_HANDLE_VALUE) {
        CloseHandle(ctl);
    }

    EnterCriticalSection(&g_lock);
    g_units[idx].active = 0;
    g_units[idx].thread = NULL;
    g_units[idx].ctl_handle = INVALID_HANDLE_VALUE;
    LeaveCriticalSection(&g_lock);

    snprintf(reply, reply_sz, "OK detached unit=%d\n", idx);
}

static void handle_refresh(const char *spec, char *reply, size_t reply_sz) {
    int idx;
    HANDLE ctl;
    LANDISC_UNIT_SELECT sel;
    DWORD bytes = 0;

    EnterCriticalSection(&g_lock);
    idx = find_unit_by_spec(spec);
    if (idx < 0) {
        LeaveCriticalSection(&g_lock);
        snprintf(reply, reply_sz, "ERR no attached unit matching '%s'\n", spec ? spec : "");
        return;
    }
    LeaveCriticalSection(&g_lock);

    ctl = open_ctl_device();
    if (ctl == INVALID_HANDLE_VALUE) {
        snprintf(reply, reply_sz, "ERR cannot open %s (err=%lu)\n",
                 LANDISC_CTL_WIN32_PATH, (unsigned long)GetLastError());
        return;
    }

    sel.UnitIndex = (uint32_t)idx;
    if (!DeviceIoControl(ctl, IOCTL_LANDISC_NOTIFY_MEDIA_CHANGE, &sel, sizeof(sel),
                         NULL, 0, &bytes, NULL)) {
        DWORD err = GetLastError();
        CloseHandle(ctl);
        snprintf(reply, reply_sz, "ERR refresh failed (err=%lu)\n", (unsigned long)err);
        return;
    }
    CloseHandle(ctl);
    snprintf(reply, reply_sz, "OK refreshed unit=%d\n", idx);
}

static void handle_status(char *reply, size_t reply_sz) {
    size_t off = 0;
    int i, count = 0;

    EnterCriticalSection(&g_lock);
    off += (size_t)snprintf(reply + off, reply_sz - off, "OK\n");
    for (i = 0; i < LANDISC_MAX_UNITS; i++) {
        if (g_units[i].active) {
            off += (size_t)snprintf(reply + off, reply_sz - off,
                                    "unit=%u drive=%c: server=%s:%u slot=%s connected=%d\n",
                                    g_units[i].unit_index,
                                    g_units[i].drive_letter ? g_units[i].drive_letter : '-',
                                    g_units[i].host, (unsigned)g_units[i].port,
                                    g_units[i].slot, g_units[i].session.connected);
            count++;
        }
    }
    if (count == 0) {
        snprintf(reply + off, reply_sz - off, "(no units attached)\n");
    }
    LeaveCriticalSection(&g_lock);
}

static void process_pipe_command(const char *line, char *reply, size_t reply_sz) {
    char cmd[32], a1[160], a2[160], a3[32];
    int n;

    cmd[0] = a1[0] = a2[0] = a3[0] = '\0';
    n = sscanf(line, "%31s %159s %159s %31s", cmd, a1, a2, a3);
    if (n < 1) {
        snprintf(reply, reply_sz, "ERR empty command\n");
        return;
    }

    if (_stricmp(cmd, "ATTACH") == 0 && n >= 3) {
        handle_attach(a1, a2, (n >= 4) ? a3 : NULL, reply, reply_sz);
    } else if (_stricmp(cmd, "DETACH") == 0 && n >= 2) {
        handle_detach(a1, reply, reply_sz);
    } else if (_stricmp(cmd, "REFRESH") == 0 && n >= 2) {
        handle_refresh(a1, reply, reply_sz);
    } else if (_stricmp(cmd, "STATUS") == 0) {
        handle_status(reply, reply_sz);
    } else {
        snprintf(reply, reply_sz, "ERR unknown command\n");
    }
}

static void run_pipe_server(void) {
    while (!g_shutdown) {
        HANDLE pipe = CreateNamedPipeA(
            LANDISC_PIPE_NAME,
            PIPE_ACCESS_DUPLEX,
            PIPE_TYPE_MESSAGE | PIPE_READMODE_MESSAGE | PIPE_WAIT,
            4, 4096, 4096, 1000, NULL
        );
        if (pipe == INVALID_HANDLE_VALUE) {
            Sleep(500);
            continue;
        }
        if (ConnectNamedPipe(pipe, NULL) || GetLastError() == ERROR_PIPE_CONNECTED) {
            char req[512];
            char reply[2048];
            DWORD got = 0, wrote = 0;
            if (ReadFile(pipe, req, sizeof(req) - 1, &got, NULL) && got > 0) {
                req[got] = '\0';
                process_pipe_command(req, reply, sizeof(reply));
                WriteFile(pipe, reply, (DWORD)strlen(reply), &wrote, NULL);
                FlushFileBuffers(pipe);
            }
            DisconnectNamedPipe(pipe);
        }
        CloseHandle(pipe);
    }
}

static void detach_all_units(void) {
    int i;
    char dummy[128];
    for (i = 0; i < LANDISC_MAX_UNITS; i++) {
        if (g_units[i].active) {
            char spec[8];
            snprintf(spec, sizeof(spec), "%d", i);
            handle_detach(spec, dummy, sizeof(dummy));
        }
    }
}

static VOID WINAPI svc_ctrl_handler(DWORD ctrl) {
    if (ctrl == SERVICE_CONTROL_STOP || ctrl == SERVICE_CONTROL_SHUTDOWN) {
        g_svc_status.dwCurrentState = SERVICE_STOP_PENDING;
        SetServiceStatus(g_svc_handle, &g_svc_status);
        g_shutdown = 1;
        /* Wake blocking ConnectNamedPipe */
        {
            HANDLE h = CreateFileA(LANDISC_PIPE_NAME, GENERIC_READ | GENERIC_WRITE,
                                   0, NULL, OPEN_EXISTING, 0, NULL);
            if (h != INVALID_HANDLE_VALUE) CloseHandle(h);
        }
    }
}

static VOID WINAPI svc_main(DWORD argc, LPSTR *argv) {
    (void)argc;
    (void)argv;
    g_svc_handle = RegisterServiceCtrlHandlerA(LANDISC_SERVICE_SVC_NAME, svc_ctrl_handler);
    if (!g_svc_handle) return;

    memset(&g_svc_status, 0, sizeof(g_svc_status));
    g_svc_status.dwServiceType      = SERVICE_WIN32_OWN_PROCESS;
    g_svc_status.dwCurrentState     = SERVICE_RUNNING;
    g_svc_status.dwControlsAccepted = SERVICE_ACCEPT_STOP | SERVICE_ACCEPT_SHUTDOWN;
    SetServiceStatus(g_svc_handle, &g_svc_status);

    run_pipe_server();
    detach_all_units();

    g_svc_status.dwCurrentState = SERVICE_STOPPED;
    SetServiceStatus(g_svc_handle, &g_svc_status);
}

static BOOL WINAPI console_ctrl_handler(DWORD type) {
    (void)type;
    g_shutdown = 1;
    {
        HANDLE h = CreateFileA(LANDISC_PIPE_NAME, GENERIC_READ | GENERIC_WRITE,
                               0, NULL, OPEN_EXISTING, 0, NULL);
        if (h != INVALID_HANDLE_VALUE) CloseHandle(h);
    }
    return TRUE;
}

int main(int argc, char **argv) {
    InitializeCriticalSection(&g_lock);
    ld_iscsi_net_init();

    if (argc > 1 && (_stricmp(argv[1], "--console") == 0 || _stricmp(argv[1], "-c") == 0)) {
        g_console_mode = 1;
        SetConsoleCtrlHandler(console_ctrl_handler, TRUE);
        log_msg("LanDisc NT CD-ROM bridge service running in console mode (Ctrl+C to stop).");
        run_pipe_server();
        detach_all_units();
    } else {
        SERVICE_TABLE_ENTRYA tbl[] = {
            { LANDISC_SERVICE_SVC_NAME, svc_main },
            { NULL, NULL }
        };
        if (!StartServiceCtrlDispatcherA(tbl)) {
            fprintf(stderr, "LanDisc NT CD-ROM bridge service.\n"
                            "Run with --console for interactive mode, or install via landiscctl install.\n");
            ld_iscsi_net_cleanup();
            DeleteCriticalSection(&g_lock);
            return 1;
        }
    }

    ld_iscsi_net_cleanup();
    DeleteCriticalSection(&g_lock);
    return 0;
}
