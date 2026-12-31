/*
 * test_lancdx.c - Clean-room Linux C99 unit tests + live NetDrive v3 UDP
 * integration test for CraZyP LanDisc Windows 3.x / DOS MSCDEX layer.
 */

#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#include <sys/socket.h>
#include <sys/time.h>
#include <netinet/in.h>
#include <arpa/inet.h>

#include "../core/lancdx_core.h"

static int g_passed = 0;
#define CHECK(cond) do {     if (!(cond)) {         fprintf(stderr, "FAIL at %s:%d: %s\n", __FILE__, __LINE__, #cond);         exit(1);     }     g_passed++; } while (0)

/* ---- In-memory synthetic ISO 9660 disc with a damaged sector & hot-swap ---- */

typedef struct {
    uint8_t  sectors[32][2048];
    uint32_t bad_lba;
    int      changed_flag;
} MEM_DISC;

static void put_le16(uint8_t *p, uint16_t v) { p[0] = (uint8_t)v; p[1] = (uint8_t)(v >> 8); }
static void put_le32(uint8_t *p, uint32_t v) {
    p[0] = (uint8_t)v; p[1] = (uint8_t)(v >> 8);
    p[2] = (uint8_t)(v >> 16); p[3] = (uint8_t)(v >> 24);
}

static void build_synthetic_iso(MEM_DISC *d, const char *vol_label, const char *file_text) {
    uint8_t *pvd = d->sectors[16];
    uint8_t *root = d->sectors[18];
    uint8_t *fsec = d->sectors[19];
    size_t flen = strlen(file_text);

    memset(d, 0, sizeof(*d));
    d->bad_lba = 20; /* LBA 20 simulates a damaged/bad-EDC sector */

    /* Sector 16: ISO 9660 Primary Volume Descriptor */
    pvd[0] = 0x01;
    memcpy(&pvd[1], "CD001", 5);
    pvd[6] = 0x01;
    memset(&pvd[40], ' ', 32);
    memcpy(&pvd[40], vol_label, strlen(vol_label));
    put_le32(&pvd[80], 32);
    put_le16(&pvd[128], 2048);
    /* Root directory record at offset 156 */
    pvd[156] = 34;
    put_le32(&pvd[156 + 2], 18);   /* root LBA 18 */
    put_le32(&pvd[156 + 10], 2048);
    pvd[156 + 25] = 0x02;
    pvd[156 + 32] = 1;
    pvd[156 + 33] = 0;

    /* Sector 18: Root directory containing README.TXT;1 (LBA 19) and BAD.BIN;1 (LBA 20) */
    {
        uint8_t *e1 = &root[0];
        const char *n1 = "README.TXT;1";
        uint8_t l1 = (uint8_t)strlen(n1);
        e1[0] = (uint8_t)(33 + l1 + ((33 + l1) & 1));
        put_le32(&e1[2], 19);
        put_le32(&e1[10], (uint32_t)flen);
        e1[25] = 0x00;
        e1[32] = l1;
        memcpy(&e1[33], n1, l1);

        uint8_t *e2 = &root[e1[0]];
        const char *n2 = "BAD.BIN;1";
        uint8_t l2 = (uint8_t)strlen(n2);
        e2[0] = (uint8_t)(33 + l2 + ((33 + l2) & 1));
        put_le32(&e2[2], 20);
        put_le32(&e2[10], 2048);
        e2[25] = 0x00;
        e2[32] = l2;
        memcpy(&e2[33], n2, l2);
    }

    memcpy(fsec, file_text, flen);
}

static int mem_read_sector(void *ctx, uint32_t lba, uint8_t out[2048]) {
    MEM_DISC *d = (MEM_DISC *)ctx;
    if (lba == d->bad_lba) return LANCDX_ERR_READ_FAULT;
    if (lba >= 32) return LANCDX_ERR_SEC_NOT_FND;
    memcpy(out, d->sectors[lba], 2048);
    return LANCDX_OK;
}

static int mem_media_changed(void *ctx) {
    MEM_DISC *d = (MEM_DISC *)ctx;
    if (d->changed_flag) {
        d->changed_flag = 0;
        return LANCDX_MEDIA_CHANGED;
    }
    return LANCDX_MEDIA_UNCHANGED;
}

static void test_iso9660_and_hotswap(void) {
    MEM_DISC disc;
    LANCDX_DEV_OPS ops = { &disc, mem_read_sector, NULL, mem_media_changed };
    LANCDX_VOLUME vol;
    LANCDX_DIR_ENTRY ent;
    uint8_t buf[128];
    uint32_t got = 0;

    build_synthetic_iso(&disc, "LANDISC_W31", "Hello from Windows 3.1 LanDisc!");
    lancdx_vol_init(&vol, &ops);

    /* Mount & verify PVD */
    CHECK(lancdx_vol_ensure_mounted(&vol) == LANCDX_OK);
    CHECK(strcmp(vol.pvd.volume_id, "LANDISC_W31") == 0);
    CHECK(vol.mount_count == 1);

    /* Lookup and read README.TXT */
    CHECK(lancdx_lookup_path(&vol, "/README.TXT", &ent) == LANCDX_OK);
    CHECK(lancdx_read_file(&vol, &ent, 0, buf, sizeof(buf) - 1, &got) == LANCDX_OK);
    buf[got] = '\0';
    CHECK(strcmp((char *)buf, "Hello from Windows 3.1 LanDisc!") == 0);

    /* Reading damaged sector BAD.BIN must fail with LANCDX_ERR_READ_FAULT */
    CHECK(lancdx_lookup_path(&vol, "BAD.BIN", &ent) == LANCDX_OK);
    CHECK(lancdx_read_file(&vol, &ent, 0, buf, 64, &got) == LANCDX_ERR_READ_FAULT);

    /* Simulate hot-swap: swap disc label & set media_changed -> PVD cache invalidates */
    build_synthetic_iso(&disc, "DISC_TWO", "Second disc content");
    disc.changed_flag = 1;
    CHECK(lancdx_lookup_path(&vol, "/README.TXT", &ent) == LANCDX_OK);
    CHECK(vol.mount_count == 2);
    CHECK(strcmp(vol.pvd.volume_id, "DISC_TWO") == 0);
    CHECK(lancdx_read_file(&vol, &ent, 0, buf, sizeof(buf) - 1, &got) == LANCDX_OK);
    buf[got] = '\0';
    CHECK(strcmp((char *)buf, "Second disc content") == 0);
}

/* ---- Live NetDrive v3 UDP client test against real Go internal/netdrive.Server ---- */

typedef struct {
    int                sock;
    struct sockaddr_in srv;
    uint16_t           session;
    uint16_t           seq;
    uint64_t           last_gen;
    int                have_gen;
} ND_CLIENT;

static int nd_rpc(ND_CLIENT *nd, const uint8_t *req, size_t rlen, uint8_t *resp, size_t rcap, size_t *out_len) {
    ssize_t n;
    if (sendto(nd->sock, req, rlen, 0, (struct sockaddr *)&nd->srv, sizeof(nd->srv)) != (ssize_t)rlen) return -1;
    n = recvfrom(nd->sock, resp, rcap, 0, NULL, NULL);
    if (n < 16) return -1;
    if (out_len) *out_len = (size_t)n;
    return 0;
}

static int nd_read_sector(void *ctx, uint32_t lba, uint8_t out2048[2048]) {
    ND_CLIENT *nd = (ND_CLIENT *)ctx;
    int half;
    /* Match LANDRV.SYS: two 1024-byte NetDrive v3 op 3 reads per 2048-byte CD sector */
    for (half = 0; half < 2; half++) {
        uint8_t req[16], resp[1100];
        size_t rlen = 0;
        uint32_t blk = lba * 4u + (uint32_t)half * 2u;
        memset(req, 0, sizeof(req));
        put_le16(&req[0], 3);           /* version 3 */
        put_le16(&req[2], nd->session);
        put_le16(&req[4], ++nd->seq);
        req[6] = 3;                     /* opRead */
        put_le32(&req[8], blk);         /* 1024-byte optical block index */
        put_le16(&req[12], 2);          /* 2 * 512 = 1024 bytes */
        if (nd_rpc(nd, req, 16, resp, sizeof(resp), &rlen) != 0) return LANCDX_ERR_READ_FAULT;
        if (resp[7] != 0 || rlen < 16 + 1024) return LANCDX_ERR_READ_FAULT;
        memcpy(out2048 + half * 1024, &resp[16], 1024);
    }
    return LANCDX_OK;
}

static int nd_media_changed(void *ctx) {
    ND_CLIENT *nd = (ND_CLIENT *)ctx;
    uint8_t req[16], resp[64];
    size_t rlen = 0;
    uint64_t gen = 0;
    memset(req, 0, sizeof(req));
    put_le16(&req[0], 3);
    put_le16(&req[2], nd->session);
    put_le16(&req[4], ++nd->seq);
    req[6] = 9; /* opMediaStatus */
    if (nd_rpc(nd, req, 16, resp, sizeof(resp), &rlen) != 0 || resp[7] != 0 || rlen < 24) {
        return LANCDX_MEDIA_UNCHANGED;
    }
    memcpy(&gen, &resp[16], 8);
    if (nd->have_gen && gen != nd->last_gen) {
        nd->last_gen = gen;
        return LANCDX_MEDIA_CHANGED;
    }
    nd->last_gen = gen;
    nd->have_gen = 1;
    return LANCDX_MEDIA_UNCHANGED;
}

static int run_live_netdrive(const char *addr, const char *slot) {
    ND_CLIENT nd;
    char host[128];
    const char *colon = strrchr(addr, ':');
    uint16_t port;
    struct timeval tv = { 5, 0 };
    uint8_t req[128], resp[128];
    size_t rlen = 0;
    LANCDX_DEV_OPS ops;
    LANCDX_VOLUME vol;
    LANCDX_DIR_ENTRY ent;
    uint8_t buf[128];
    uint32_t got = 0;

    if (!colon) return 1;
    memcpy(host, addr, (size_t)(colon - addr));
    host[colon - addr] = '\0';
    port = (uint16_t)atoi(colon + 1);

    memset(&nd, 0, sizeof(nd));
    nd.sock = socket(AF_INET, SOCK_DGRAM, 0);
    CHECK(nd.sock >= 0);
    setsockopt(nd.sock, SOL_SOCKET, SO_RCVTIMEO, &tv, sizeof(tv));
    nd.srv.sin_family = AF_INET;
    nd.srv.sin_port = htons(port);
    nd.srv.sin_addr.s_addr = inet_addr(host);

    /* NetDrive v3 Connect (op 1, 16B hdr + 6B MAC + 2B type + 2B blksz + 40B OS + slot) */
    memset(req, 0, sizeof(req));
    put_le16(&req[0], 3);           /* version 3 */
    put_le16(&req[2], 0);           /* session 0 */
    put_le16(&req[4], ++nd.seq);
    req[6] = 1;                     /* opConnect */
    put_le16(&req[22], 2);          /* clientOptical = 2 */
    put_le16(&req[24], 512);        /* 512-byte DOS NetDrive blocks */
    snprintf((char *)&req[26], 40, "MS-DOS/Win3.1");
    snprintf((char *)&req[66], sizeof(req) - 66, "%s", slot);
    CHECK(nd_rpc(&nd, req, 66 + strlen(slot) + 1, resp, sizeof(resp), &rlen) == 0);
    CHECK(resp[7] == 0);
    nd.session = (uint16_t)(resp[2] | (resp[3] << 8));
    CHECK(nd.session != 0);

    ops.ctx = &nd;
    ops.read_sector = nd_read_sector;
    ops.read_raw = NULL;
    ops.media_changed = nd_media_changed;
    lancdx_vol_init(&vol, &ops);

    CHECK(lancdx_vol_ensure_mounted(&vol) == LANCDX_OK);
    CHECK(strcmp(vol.pvd.volume_id, "WIN3X_TEST") == 0);
    CHECK(lancdx_lookup_path(&vol, "/HELLO.TXT", &ent) == LANCDX_OK);
    CHECK(lancdx_read_file(&vol, &ent, 0, buf, sizeof(buf) - 1, &got) == LANCDX_OK);
    buf[got] = '\0';
    CHECK(strcmp((char *)buf, "LanDisc Win3.x NetDrive OK") == 0);

    close(nd.sock);
    printf("Win3.x live NetDrive UDP integration passed (%d assertions)\n", g_passed);
    return 0;
}

int main(int argc, char **argv) {
    if (argc == 4 && strcmp(argv[1], "--live-netdrive") == 0) {
        return run_live_netdrive(argv[2], argv[3]);
    }
    test_iso9660_and_hotswap();
    printf("All %d Win3.x LANCDX unit assertions passed.\n", g_passed);
    return 0;
}
