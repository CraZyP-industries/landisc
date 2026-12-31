/*
 * landiscctl.c - LanDisc Native Windows NT 4.0 / 2000 / XP Driver Control CLI
 *
 * Consistent with LANDISC.EXE (DOS) and LanDiscTray.exe (Win32).
 *
 * Usage:
 *   landiscctl attach <server[:port]> <slot> [drive:]
 *   landiscctl detach <drive:|unit>
 *   landiscctl refresh <drive:|unit>
 *   landiscctl status
 *   landiscctl slots <server[:port]>
 *   landiscctl install
 *   landiscctl uninstall
 *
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

#include "../shared/landisc_ioctl.h"
#include "../service/iscsi_client.h"

static void print_usage(void) {
    printf("CraZyP LanDisc Native NT 4.0/2000/XP CD-ROM Driver Control\n"
           "Usage:\n"
           "  landiscctl attach <server[:port]> <slot> [drive:]\n"
           "  landiscctl detach <drive:|unit>\n"
           "  landiscctl refresh <drive:|unit>\n"
           "  landiscctl status\n"
           "  landiscctl slots <server[:port]>\n"
           "  landiscctl install\n"
           "  landiscctl uninstall\n"
           "  landiscctl trace\n");
}

static int send_pipe_cmd(const char *cmd) {
    HANDLE pipe;
    char reply[2048];
    DWORD wrote = 0, got = 0;

    if (!WaitNamedPipeA(LANDISC_PIPE_NAME, 3000)) {
        fprintf(stderr, "Error: LanDiscSvc is not running (pipe %s unavailable).\n", LANDISC_PIPE_NAME);
        return 1;
    }

    pipe = CreateFileA(LANDISC_PIPE_NAME, GENERIC_READ | GENERIC_WRITE,
                       0, NULL, OPEN_EXISTING, 0, NULL);
    if (pipe == INVALID_HANDLE_VALUE) {
        fprintf(stderr, "Error: cannot connect to %s (err=%lu).\n",
                LANDISC_PIPE_NAME, (unsigned long)GetLastError());
        return 1;
    }

    if (!WriteFile(pipe, cmd, (DWORD)strlen(cmd), &wrote, NULL)) {
        fprintf(stderr, "Error: write failed (err=%lu).\n", (unsigned long)GetLastError());
        CloseHandle(pipe);
        return 1;
    }

    if (ReadFile(pipe, reply, sizeof(reply) - 1, &got, NULL) && got > 0) {
        reply[got] = '\0';
        fputs(reply, stdout);
        CloseHandle(pipe);
        return (strncmp(reply, "OK", 2) == 0) ? 0 : 1;
    }

    fprintf(stderr, "Error: no response from LanDiscSvc.\n");
    CloseHandle(pipe);
    return 1;
}

static int cmd_slots(const char *addr) {
    char host[128];
    uint16_t port = LANDISC_ISCSI_DEFAULT_PORT;
    char targets[LANDISC_ISCSI_MAX_TARGETS][256];
    int n, i;

    if (ld_iscsi_parse_hostport(addr, host, sizeof(host), &port) != 0) {
        fprintf(stderr, "Error: invalid server address '%s'.\n", addr);
        return 1;
    }

    ld_iscsi_net_init();
    n = ld_iscsi_discover(host, port, 10000, targets, LANDISC_ISCSI_MAX_TARGETS);
    ld_iscsi_net_cleanup();

    if (n < 0) {
        fprintf(stderr, "Error: iSCSI discovery failed for %s:%u (code %d).\n",
                host, (unsigned)port, n);
        return 1;
    }
    if (n == 0) {
        printf("No slots advertised by %s:%u.\n", host, (unsigned)port);
        return 0;
    }
    printf("Available slots on %s:%u:\n", host, (unsigned)port);
    for (i = 0; i < n; i++) {
        const char *colon = strrchr(targets[i], ':');
        printf("  %-12s (%s)\n", colon ? colon + 1 : targets[i], targets[i]);
    }
    return 0;
}

static int get_exe_dir(char *out, DWORD out_sz) {
    DWORD n = GetModuleFileNameA(NULL, out, out_sz);
    char *slash;
    if (n == 0 || n >= out_sz) return -1;
    slash = strrchr(out, '\\');
    if (slash) *slash = '\0';
    return 0;
}

static int cmd_install(void) {
    SC_HANDLE scm, drv, svc;
    char dir[MAX_PATH], sys_path[MAX_PATH], svc_path[MAX_PATH];

    if (get_exe_dir(dir, sizeof(dir)) != 0) {
        fprintf(stderr, "Error: cannot resolve executable directory.\n");
        return 1;
    }
    snprintf(sys_path, sizeof(sys_path), "%s\\landisc.sys", dir);
    snprintf(svc_path, sizeof(svc_path), "%s\\landiscdrv.exe", dir);

    scm = OpenSCManagerA(NULL, NULL, SC_MANAGER_ALL_ACCESS);
    if (!scm) {
        fprintf(stderr, "Error: OpenSCManager failed (err=%lu). Run as Administrator.\n",
                (unsigned long)GetLastError());
        return 1;
    }

    drv = CreateServiceA(
        scm, LANDISC_SERVICE_DRV_NAME, "CraZyP LanDisc Virtual CD-ROM Driver",
        SERVICE_ALL_ACCESS, SERVICE_KERNEL_DRIVER, SERVICE_DEMAND_START,
        SERVICE_ERROR_NORMAL, sys_path, NULL, NULL, NULL, NULL, NULL
    );
    if (!drv && GetLastError() == ERROR_SERVICE_EXISTS) {
        drv = OpenServiceA(scm, LANDISC_SERVICE_DRV_NAME, SERVICE_ALL_ACCESS);
    }
    if (!drv) {
        fprintf(stderr, "Error: failed to register %s (err=%lu).\n",
                LANDISC_SERVICE_DRV_NAME, (unsigned long)GetLastError());
        CloseServiceHandle(scm);
        return 1;
    }
    if (!StartServiceA(drv, 0, NULL) && GetLastError() != ERROR_SERVICE_ALREADY_RUNNING) {
        fprintf(stderr, "Warning: could not start %s (err=%lu).\n",
                LANDISC_SERVICE_DRV_NAME, (unsigned long)GetLastError());
    }
    CloseServiceHandle(drv);

    svc = CreateServiceA(
        scm, LANDISC_SERVICE_SVC_NAME, "CraZyP LanDisc CD-ROM Bridge Service",
        SERVICE_ALL_ACCESS, SERVICE_WIN32_OWN_PROCESS, SERVICE_AUTO_START,
        SERVICE_ERROR_NORMAL, svc_path, NULL, NULL, LANDISC_SERVICE_DRV_NAME "\0", NULL, NULL
    );
    if (!svc && GetLastError() == ERROR_SERVICE_EXISTS) {
        svc = OpenServiceA(scm, LANDISC_SERVICE_SVC_NAME, SERVICE_ALL_ACCESS);
    }
    if (!svc) {
        fprintf(stderr, "Error: failed to register %s (err=%lu).\n",
                LANDISC_SERVICE_SVC_NAME, (unsigned long)GetLastError());
        CloseServiceHandle(scm);
        return 1;
    }
    if (!StartServiceA(svc, 0, NULL) && GetLastError() != ERROR_SERVICE_ALREADY_RUNNING) {
        fprintf(stderr, "Warning: could not start %s (err=%lu).\n",
                LANDISC_SERVICE_SVC_NAME, (unsigned long)GetLastError());
    }
    CloseServiceHandle(svc);
    CloseServiceHandle(scm);

    printf("Installed and started %s (%s) and %s (%s).\n",
           LANDISC_SERVICE_DRV_NAME, sys_path, LANDISC_SERVICE_SVC_NAME, svc_path);
    return 0;
}

static void stop_and_delete_service(SC_HANDLE scm, const char *name) {
    SC_HANDLE h = OpenServiceA(scm, name, SERVICE_ALL_ACCESS);
    SERVICE_STATUS st;
    if (!h) return;
    ControlService(h, SERVICE_CONTROL_STOP, &st);
    Sleep(500);
    DeleteService(h);
    CloseServiceHandle(h);
}

static int cmd_uninstall(void) {
    SC_HANDLE scm = OpenSCManagerA(NULL, NULL, SC_MANAGER_ALL_ACCESS);
    if (!scm) {
        fprintf(stderr, "Error: OpenSCManager failed (err=%lu). Run as Administrator.\n",
                (unsigned long)GetLastError());
        return 1;
    }
    stop_and_delete_service(scm, LANDISC_SERVICE_SVC_NAME);
    stop_and_delete_service(scm, LANDISC_SERVICE_DRV_NAME);
    CloseServiceHandle(scm);
    printf("Uninstalled %s and %s.\n", LANDISC_SERVICE_SVC_NAME, LANDISC_SERVICE_DRV_NAME);
    return 0;
}

static int cmd_trace(void) {
    HANDLE h = CreateFileA(LANDISC_CTL_WIN32_PATH, GENERIC_READ, FILE_SHARE_READ | FILE_SHARE_WRITE,
                           NULL, OPEN_EXISTING, FILE_ATTRIBUTE_NORMAL, NULL);
    LANDISC_TRACE_OUT out;
    DWORD bytes = 0, i;
    if (h == INVALID_HANDLE_VALUE) {
        fprintf(stderr, "Error: cannot open %s (err=%lu)\n", LANDISC_CTL_WIN32_PATH, (unsigned long)GetLastError());
        return 1;
    }
    memset(&out, 0, sizeof(out));
    if (!DeviceIoControl(h, IOCTL_LANDISC_READ_TRACE, NULL, 0, &out, sizeof(out), &bytes, NULL)) {
        fprintf(stderr, "Error: READ_TRACE failed (err=%lu)\n", (unsigned long)GetLastError());
        CloseHandle(h);
        return 1;
    }
    CloseHandle(h);
    printf("Trace total=%u count=%u\n", (unsigned)out.Total, (unsigned)out.Count);
    for (i = 0; i < out.Count; i++) {
        LANDISC_TRACE_ENTRY *e = &out.Entries[i];
        if (e->Flags == 1) {
            printf("#%03u SCSI op=%02X st/sk/asc=%08X exp=%u act=%u nt=%08X\n",
                   (unsigned)e->Seq, (unsigned)e->Extra, (unsigned)e->Code,
                   (unsigned)e->Arg1, (unsigned)e->Arg2, (unsigned)e->Status);
        } else {
            printf("#%03u IRP  mj=%02X mn=%02X u=%u code=%08X a1=%u a2=%u nt=%08X\n",
                   (unsigned)e->Seq, (unsigned)e->Major, (unsigned)e->Minor, (unsigned)e->Extra,
                   (unsigned)e->Code, (unsigned)e->Arg1, (unsigned)e->Arg2, (unsigned)e->Status);
        }
    }
    return 0;
}

int main(int argc, char **argv) {
    char cmd[512];

    if (argc < 2) {
        print_usage();
        return 1;
    }

    if (_stricmp(argv[1], "attach") == 0) {
        if (argc < 4) {
            fprintf(stderr, "Usage: landiscctl attach <server[:port]> <slot> [drive:]\n");
            return 1;
        }
        snprintf(cmd, sizeof(cmd), "ATTACH %s %s %s",
                 argv[2], argv[3], (argc >= 5) ? argv[4] : "-");
        return send_pipe_cmd(cmd);
    }
    if (_stricmp(argv[1], "detach") == 0) {
        if (argc < 3) {
            fprintf(stderr, "Usage: landiscctl detach <drive:|unit>\n");
            return 1;
        }
        snprintf(cmd, sizeof(cmd), "DETACH %s", argv[2]);
        return send_pipe_cmd(cmd);
    }
    if (_stricmp(argv[1], "refresh") == 0) {
        if (argc < 3) {
            fprintf(stderr, "Usage: landiscctl refresh <drive:|unit>\n");
            return 1;
        }
        snprintf(cmd, sizeof(cmd), "REFRESH %s", argv[2]);
        return send_pipe_cmd(cmd);
    }
    if (_stricmp(argv[1], "status") == 0) {
        return send_pipe_cmd("STATUS");
    }
    if (_stricmp(argv[1], "slots") == 0) {
        if (argc < 3) {
            fprintf(stderr, "Usage: landiscctl slots <server[:port]>\n");
            return 1;
        }
        return cmd_slots(argv[2]);
    }
    if (_stricmp(argv[1], "install") == 0) {
        return cmd_install();
    }
    if (_stricmp(argv[1], "uninstall") == 0) {
        return cmd_uninstall();
    }
    if (_stricmp(argv[1], "trace") == 0) {
        return cmd_trace();
    }

    print_usage();
    return 1;
}
