/*
 * landisc9xctl.c - LanDisc Windows 95 / 98 / ME Driver Control CLI
 *
 * Consistent with LANDISC.EXE (DOS) and LanDiscTray.exe (Win32).
 * Talks to landisc9x.exe over 127.0.0.1:2095 (Win9x-safe loopback TCP).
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

#include "../shared/landisc9x_ioctl.h"
#include "../service/iscsi9x_client.h"

static void usage(void) {
    printf("CraZyP LanDisc Windows 95/98/ME CD-ROM Driver Control\n"
           "Usage:\n"
           "  landisc9xctl attach <server[:port]> <slot> [drive:]\n"
           "  landisc9xctl detach <unit|drive:>\n"
           "  landisc9xctl refresh <unit|drive:>\n"
           "  landisc9xctl status\n"
           "  landisc9xctl slots <server[:port]>\n");
}

static int send_ctl_cmd(const char *cmd) {
    SOCKET s;
    struct sockaddr_in sin;
    char reply[2048];
    int n, ok = 0;

    if (ld9x_iscsi_net_init() != 0) {
        fprintf(stderr, "Error: Winsock init failed.\n");
        return 1;
    }

    s = socket(AF_INET, SOCK_STREAM, IPPROTO_TCP);
    if (s == INVALID_SOCKET) { ld9x_iscsi_net_cleanup(); return 1; }

    memset(&sin, 0, sizeof(sin));
    sin.sin_family      = AF_INET;
    sin.sin_addr.s_addr = inet_addr(LANDISC9X_CTL_HOST);
    sin.sin_port        = htons((u_short)LANDISC9X_CTL_PORT);
    if (connect(s, (struct sockaddr *)&sin, sizeof(sin)) != 0) {
        fprintf(stderr, "Error: landisc9x.exe is not running (%s:%u unreachable).\n",
                LANDISC9X_CTL_HOST, (unsigned)LANDISC9X_CTL_PORT);
        closesocket(s);
        ld9x_iscsi_net_cleanup();
        return 1;
    }

    send(s, cmd, (int)strlen(cmd), 0);
    n = recv(s, reply, sizeof(reply) - 1, 0);
    if (n > 0) {
        reply[n] = '\0';
        fputs(reply, stdout);
        ok = (strncmp(reply, "OK", 2) == 0);
    } else {
        fprintf(stderr, "Error: no response from landisc9x.exe.\n");
    }

    closesocket(s);
    ld9x_iscsi_net_cleanup();
    return ok ? 0 : 1;
}

static int cmd_slots(const char *addr) {
    char host[128];
    uint16_t port = (uint16_t)LANDISC9X_ISCSI_DEFAULT_PORT;
    char targets[LANDISC9X_ISCSI_MAX_TARGETS][256];
    int n, i;

    if (ld9x_iscsi_parse_hostport(addr, host, sizeof(host), &port) != 0) {
        fprintf(stderr, "Error: invalid server address '%s'.\n", addr);
        return 1;
    }
    ld9x_iscsi_net_init();
    n = ld9x_iscsi_discover(host, port, 10000, targets, LANDISC9X_ISCSI_MAX_TARGETS);
    ld9x_iscsi_net_cleanup();
    if (n < 0) {
        fprintf(stderr, "Error: iSCSI discovery failed for %s:%u (code %d).\n", host, (unsigned)port, n);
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

int main(int argc, char **argv) {
    char cmd[512];
    if (argc < 2) { usage(); return 1; }

    if (_stricmp(argv[1], "attach") == 0) {
        if (argc < 4) { fprintf(stderr, "Usage: landisc9xctl attach <server[:port]> <slot> [drive:]\n"); return 1; }
        snprintf(cmd, sizeof(cmd), "ATTACH %s %s %s\n", argv[2], argv[3], (argc >= 5) ? argv[4] : "-");
        return send_ctl_cmd(cmd);
    }
    if (_stricmp(argv[1], "detach") == 0) {
        if (argc < 3) { fprintf(stderr, "Usage: landisc9xctl detach <unit|drive:>\n"); return 1; }
        snprintf(cmd, sizeof(cmd), "DETACH %s\n", argv[2]);
        return send_ctl_cmd(cmd);
    }
    if (_stricmp(argv[1], "refresh") == 0) {
        if (argc < 3) { fprintf(stderr, "Usage: landisc9xctl refresh <unit|drive:>\n"); return 1; }
        snprintf(cmd, sizeof(cmd), "REFRESH %s\n", argv[2]);
        return send_ctl_cmd(cmd);
    }
    if (_stricmp(argv[1], "status") == 0) {
        return send_ctl_cmd("STATUS\n");
    }
    if (_stricmp(argv[1], "slots") == 0) {
        if (argc < 3) { fprintf(stderr, "Usage: landisc9xctl slots <server[:port]>\n"); return 1; }
        return cmd_slots(argv[2]);
    }
    usage();
    return 1;
}
