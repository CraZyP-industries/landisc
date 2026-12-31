/*
 * landisccd_probe.c - POSIX UDP test harness for live integration testing
 * MIT License - CraZyP Productions
 *
 * Exercises the exact Classic Mac OS CD-ROM driver core (cd_core.c + nd_proto.c)
 * over a real UDP socket against a live LanDisc NetDrive server.
 */

#include "cd_core.h"

#include <arpa/inet.h>
#include <errno.h>
#include <netinet/in.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/select.h>
#include <sys/socket.h>
#include <unistd.h>

typedef struct {
    int fd;
} PosixUDP;

static int posix_udp_exchange(void *ctx,
                              uint32_t server_ip_be,
                              uint16_t server_port,
                              const uint8_t *req, size_t req_len,
                              uint8_t *resp, size_t resp_cap,
                              uint32_t timeout_ms) {
    PosixUDP *u = (PosixUDP *)ctx;
    struct sockaddr_in dst;
    fd_set rfds;
    struct timeval tv;
    ssize_t n;
    int r;

    memset(&dst, 0, sizeof(dst));
    dst.sin_family      = AF_INET;
    dst.sin_port        = htons(server_port);
    dst.sin_addr.s_addr = htonl(server_ip_be);

    if (sendto(u->fd, req, req_len, 0, (struct sockaddr *)&dst, sizeof(dst)) < 0) {
        return -1;
    }

    FD_ZERO(&rfds);
    FD_SET(u->fd, &rfds);
    tv.tv_sec  = (long)(timeout_ms / 1000u);
    tv.tv_usec = (long)((timeout_ms % 1000u) * 1000u);

    r = select(u->fd + 1, &rfds, NULL, NULL, &tv);
    if (r == 0) return 0;
    if (r < 0)  return -1;

    n = recvfrom(u->fd, resp, resp_cap, 0, NULL, NULL);
    if (n < 0) return -1;
    return (int)n;
}

int main(int argc, char **argv) {
    PosixUDP u;
    LanDiscCDState st;
    struct in_addr ina;
    uint16_t port;
    const char *slot;
    const char *out_path;
    FILE *fp;
    uint8_t buf[8192];
    uint64_t off = 0;
    uint64_t total;
    uint8_t toc[8];
    uint32_t devtype = 0;

    if (argc < 5) {
        fprintf(stderr, "usage: %s <ip> <port> <slot> <out_file>\n", argv[0]);
        return 2;
    }
    if (inet_pton(AF_INET, argv[1], &ina) != 1) {
        fprintf(stderr, "invalid ip: %s\n", argv[1]);
        return 2;
    }
    port = (uint16_t)atoi(argv[2]);
    slot = argv[3];
    out_path = argv[4];

    u.fd = socket(AF_INET, SOCK_DGRAM, 0);
    if (u.fd < 0) {
        perror("socket");
        return 1;
    }

    ldcd_init(&st, ntohl(ina.s_addr), port, slot, posix_udp_exchange, &u);
    if (ldcd_mount(&st) != LDCD_NO_ERR) {
        fprintf(stderr, "mount failed: %s\n", st.last_error);
        close(u.fd);
        return 1;
    }

    if (ldcd_driver_gestalt(&st, LDCD_GESTALT_DEVTYPE, &devtype) != LDCD_NO_ERR ||
        devtype != LDCD_DEVTYPE_CDROM) {
        fprintf(stderr, "unexpected DriverGestalt devt: 0x%08x\n", devtype);
        close(u.fd);
        return 1;
    }
    if (ldcd_read_toc(&st, 2, 1, toc, 4) != LDCD_NO_ERR) {
        fprintf(stderr, "csReadTOC failed\n");
        close(u.fd);
        return 1;
    }

    fp = fopen(out_path, "wb");
    if (!fp) {
        perror("fopen");
        close(u.fd);
        return 1;
    }

    total = (uint64_t)ldcd_total_blocks_512(&st) * ND_BLOCK_SIZE;
    while (off < total) {
        uint32_t want = (uint32_t)((total - off > sizeof(buf)) ? sizeof(buf) : (total - off));
        uint32_t got = 0;
        if (ldcd_read_bytes(&st, off, want, buf, &got) != LDCD_NO_ERR || got == 0) {
            fprintf(stderr, "read failed at offset %llu: %s\n",
                    (unsigned long long)off, st.last_error);
            fclose(fp);
            close(u.fd);
            return 1;
        }
        if (fwrite(buf, 1, got, fp) != got) {
            perror("fwrite");
            fclose(fp);
            close(u.fd);
            return 1;
        }
        off += got;
    }

    fclose(fp);
    printf("OK sectors=%u gen=%u leadout_bcd=%02x:%02x:%02x bytes=%llu\n",
           st.cd_sectors, st.generation, toc[0], toc[1], toc[2], (unsigned long long)off);
    ldcd_eject(&st);
    close(u.fd);
    return 0;
}
