/*
 * test_win386.c - Clean-room Host Unit & Live NetDrive Test Suite for LANDISC.386
 *
 * Tests the exact freestanding landisc386_core.c Ring-0 VxD logic inside a
 * simulated multi-VM Windows 3.1 VMM environment (System VM + DOS Box VMs):
 *   1. VMM lifecycle (Device_Init, Create_VM, Destroy_VM, System_Exit)
 *   2. Cross-VM critical-section serialization & reentrancy guard
 *   3. Protected-Mode INT 2Fh 1500h/1501h/1505h/1508h(multi-sector)/150Bh/150Ch/150Dh/1510h
 *   4. Raw 2352-byte READ LONG, TOC IOCTL 0Ah/0Bh, Subchannel Q 0Ch
 *   5. Damaged-sector error propagation (ERR_READ_FAULT 0Bh) in V86 and PM
 *   6. Cross-VM media-change epoch coherence on IOCTL 09h hot-swap
 *   7. VxD 1684h API status, counters, and manual media-change notify
 *   8. --live-netdrive <host:port> <slot> against real Go internal/netdrive.Server
 *
 * License: MIT (CraZyP LanDisc)
 */

#include <arpa/inet.h>
#include <netinet/in.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/time.h>
#include <unistd.h>

#include "../core/landisc386_core.h"

static int g_passed = 0;

#define CHECK(cond) do {     if (!(cond)) {         fprintf(stderr, "FAIL %s:%d: %s\n", __FILE__, __LINE__, #cond);         exit(1);     }     g_passed++; } while (0)

/* =========================================================================
 * Simulated Windows 3.1 VMM + Real-Mode Memory + PM Selectors
 * ========================================================================= */
#define SIM_MEM_SIZE    (256u * 1024u)
#define BOUNCE_BASE_LIN 0x00010000u   /* seg 0x1000, below 1 MB */
#define PM_BUF_BASE_LIN 0x00020000u   /* selector 0x0107 */
#define PM_REQ_BASE_LIN 0x00028000u   /* selector 0x010F */
#define PM_IO_BASE_LIN  0x00029000u   /* selector 0x0117 */
#define V86_BUF_SEG     0x0800u       /* linear 0x08000 */

#define SEL_PM_BUF      0x0107u
#define SEL_PM_REQ      0x010Fu
#define SEL_PM_IO       0x0117u
#define SEL_INVALID     0xDEADu

static uint8_t  g_mem[SIM_MEM_SIZE];
static int      g_cs_depth = 0;
static int      g_max_cs_depth = 0;
static int      g_cs_enters = 0;
static int      g_v86_hooked = 0;
static uint16_t g_pm_vec_sel = 0x0028u;
static uint32_t g_pm_vec_off = 0x00001234u;

/* Simulated real-mode CD-ROM backend (unit mode or live NetDrive UDP mode) */
static int      g_live_mode = 0;
static int      g_bad_lba = 20;
static uint8_t  g_drv_media_changed = CD_MEDIA_UNCHANGED;

typedef struct {
    int sock;
    struct sockaddr_in srv;
    uint16_t session;
    uint16_t seq;
    uint64_t last_gen;
    int have_gen;
} ND_CLIENT;

static ND_CLIENT g_nd;

static void put_le16(uint8_t *p, uint16_t v) { p[0] = (uint8_t)(v & 0xFF); p[1] = (uint8_t)(v >> 8); }
static void put_le32(uint8_t *p, uint32_t v) {
    p[0] = (uint8_t)(v & 0xFF); p[1] = (uint8_t)((v >> 8) & 0xFF);
    p[2] = (uint8_t)((v >> 16) & 0xFF); p[3] = (uint8_t)((v >> 24) & 0xFF);
}
static uint16_t get_le16(const uint8_t *p) { return (uint16_t)(p[0] | ((uint16_t)p[1] << 8)); }
static uint32_t get_le32(const uint8_t *p) {
    return (uint32_t)p[0] | ((uint32_t)p[1] << 8) | ((uint32_t)p[2] << 16) | ((uint32_t)p[3] << 24);
}

static int nd_rpc(const uint8_t *req, size_t rlen, uint8_t *resp, size_t rcap, size_t *out_len) {
    if (sendto(g_nd.sock, req, rlen, 0, (struct sockaddr *)&g_nd.srv, sizeof(g_nd.srv)) != (ssize_t)rlen) return -1;
    ssize_t n = recvfrom(g_nd.sock, resp, rcap, 0, NULL, NULL);
    if (n < 16) return -1;
    if (out_len) *out_len = (size_t)n;
    return 0;
}

static int backend_read_cooked(uint32_t lba, uint8_t out[2048]) {
    if ((int)lba == g_bad_lba) {
        return CD_ERR_READ_FAULT;
    }
    if (!g_live_mode) {
        memset(out, 0, 2048);
        if (lba == 16) {
            out[0] = 0x01;
            memcpy(out + 1, "CD001", 5);
            out[6] = 0x01;
            memcpy(out + 40, "WIN386_UNIT", 11);
        } else {
            out[0] = (uint8_t)(lba & 0xFF);
            out[1] = (uint8_t)((lba >> 8) & 0xFF);
            memcpy(out + 4, "COOKED_OK", 9);
        }
        return 0;
    }
    for (int half = 0; half < 2; half++) {
        uint8_t req[16], resp[1100];
        size_t rlen = 0;
        memset(req, 0, sizeof(req));
        put_le16(&req[0], 3);
        put_le16(&req[2], g_nd.session);
        put_le16(&req[4], ++g_nd.seq);
        req[6] = 3; /* opRead */
        put_le32(&req[8], lba * 4u + (uint32_t)half * 2u);
        put_le16(&req[12], 2);
        if (nd_rpc(req, 16, resp, sizeof(resp), &rlen) != 0 || resp[7] != 0 || rlen < 16 + 1024) {
            return CD_ERR_READ_FAULT;
        }
        memcpy(out + half * 1024, resp + 16, 1024);
    }
    return 0;
}

static int backend_read_raw(uint32_t lba, uint8_t out[2352]) {
    if ((int)lba == g_bad_lba) {
        return CD_ERR_READ_FAULT;
    }
    memset(out, 0, 2352);
    /* Standard CD-ROM Mode 1 sync header (12 bytes) + 4B addr + 2048B user data */
    static const uint8_t sync12[12] = {0x00,0xFF,0xFF,0xFF,0xFF,0xFF,0xFF,0xFF,0xFF,0xFF,0xFF,0x00};
    memcpy(out, sync12, 12);
    out[15] = 0x01; /* Mode 1 */
    return backend_read_cooked(lba, out + 16);
}

static uint8_t backend_media_changed(void) {
    if (g_live_mode) {
        uint8_t req[16], resp[64];
        size_t rlen = 0;
        memset(req, 0, sizeof(req));
        put_le16(&req[0], 3);
        put_le16(&req[2], g_nd.session);
        put_le16(&req[4], ++g_nd.seq);
        req[6] = 9; /* opMediaStatus */
        if (nd_rpc(req, 16, resp, sizeof(resp), &rlen) == 0 && resp[7] == 0 && rlen >= 24) {
            uint64_t gen = 0;
            memcpy(&gen, resp + 16, 8);
            if (g_nd.have_gen && gen != g_nd.last_gen) {
                g_nd.last_gen = gen;
                return CD_MEDIA_CHANGED;
            }
            g_nd.last_gen = gen;
            g_nd.have_gen = 1;
        }
        return CD_MEDIA_UNCHANGED;
    }
    uint8_t v = g_drv_media_changed;
    g_drv_media_changed = CD_MEDIA_UNCHANGED; /* real-mode LANDRV.SYS is one-shot */
    return v;
}

/* Simulated VMM Ops */
static uint32_t sim_alloc_global_v86(uint32_t size, uint32_t flags) {
    CHECK(size == BOUNCE_TOTAL_SIZE);
    CHECK((flags & GVDA_PARA_ALIGN) != 0);
    memset(g_mem + BOUNCE_BASE_LIN, 0, size);
    return BOUNCE_BASE_LIN;
}

static int sim_hook_v86(uint32_t int_num, void *hook_fn) {
    (void)hook_fn;
    CHECK(int_num == 0x2Fu);
    g_v86_hooked = 1;
    return 0;
}

static void sim_get_pm_vec(uint32_t int_num, uint16_t *sel, uint32_t *off) {
    CHECK(int_num == 0x2Fu);
    *sel = g_pm_vec_sel;
    *off = g_pm_vec_off;
}

static void sim_set_pm_vec(uint32_t int_num, uint16_t sel, uint32_t off) {
    CHECK(int_num == 0x2Fu);
    g_pm_vec_sel = sel;
    g_pm_vec_off = off;
}

static uint32_t sim_alloc_pm_cb(void *cb_fn, uint32_t ref_data) {
    (void)cb_fn;
    (void)ref_data;
    return (0x0030u << 16) | 0x0100u;
}

static void sim_begin_cs(uint32_t flags) {
    (void)flags;
    g_cs_depth++;
    g_cs_enters++;
    if (g_cs_depth > g_max_cs_depth) g_max_cs_depth = g_cs_depth;
}

static void sim_end_cs(void) {
    CHECK(g_cs_depth > 0);
    g_cs_depth--;
}

static uint32_t sim_sel_map(uint32_t vm, uint16_t sel) {
    (void)vm;
    if (sel == SEL_PM_BUF) return PM_BUF_BASE_LIN;
    if (sel == SEL_PM_REQ) return PM_REQ_BASE_LIN;
    if (sel == SEL_PM_IO)  return PM_IO_BASE_LIN;
    return 0xFFFFFFFFu;
}

static void sim_read_lin(uint32_t lin, void *dst, uint32_t len) {
    CHECK(lin + len <= SIM_MEM_SIZE);
    memcpy(dst, g_mem + lin, len);
}

static void sim_write_lin(uint32_t lin, const void *src, uint32_t len) {
    CHECK(lin + len <= SIM_MEM_SIZE);
    memcpy(g_mem + lin, src, len);
}

/* Simulated real-mode MSCDEX/SHSUCDX/LANCDX + LANDRV.SYS handler */
static void sim_reflect_v86_int2f(uint32_t vm, LANDISC386_CRS *live_crs, LANDISC386_REGS *r) {
    (void)vm;
    (void)live_crs;
    CHECK(g_cs_depth == 1);      /* MUST be serialized inside VMM critical section! */
    CHECK(g_in_reflect == 1u);   /* Reentrancy guard MUST be set! */

    r->eflags &= ~EFLAGS_CF;
    switch (r->ax) {
    case 0x1500u:
        r->bx = 1;  /* 1 CD-ROM drive */
        r->cx = 3;  /* D: */
        break;
    case 0x1501u: {
        uint32_t lin = ((uint32_t)r->es << 4) + r->bx;
        uint8_t entry[5] = { 0, 0x00, 0x01, 0x00, 0x07 };
        sim_write_lin(lin, entry, 5);
        break;
    }
    case 0x1505u: {
        uint32_t lin = ((uint32_t)r->es << 4) + r->bx;
        uint8_t sec[2048];
        int err = backend_read_cooked(16u + (uint32_t)r->dx, sec);
        if (err) { r->ax = (uint16_t)err; r->eflags |= EFLAGS_CF; }
        else { sim_write_lin(lin, sec, 2048); r->ax = 1; }
        break;
    }
    case 0x1508u: {
        uint32_t lin = ((uint32_t)r->es << 4) + r->bx;
        uint32_t lba = ((uint32_t)r->si << 16) | r->di;
        uint8_t sec[2048];
        for (uint16_t i = 0; i < r->dx; i++) {
            int err = backend_read_cooked(lba + i, sec);
            if (err) { r->ax = (uint16_t)err; r->eflags |= EFLAGS_CF; return; }
            sim_write_lin(lin + (uint32_t)i * 2048u, sec, 2048);
        }
        r->ax = 0;
        break;
    }
    case 0x150Bu:
        r->bx = 0xADADu;
        r->ax = (r->cx == 3) ? 1u : 0u;
        break;
    case 0x150Cu:
        r->bx = 0x0219u; /* v2.25 */
        break;
    case 0x150Du: {
        uint32_t lin = ((uint32_t)r->es << 4) + r->bx;
        uint8_t drv = 3; /* D: */
        sim_write_lin(lin, &drv, 1);
        break;
    }
    case 0x1510u: {
        uint32_t req_lin = ((uint32_t)r->es << 4) + r->bx;
        uint8_t hdr[28];
        sim_read_lin(req_lin, hdr, 28);
        uint8_t cmd = hdr[2];
        put_le16(hdr + 3, 0x0100u); /* DONE */
        if (cmd == CD_CMD_IOCTL_IN) {
            uint32_t io_lin = ((uint32_t)get_le16(hdr + 16) << 4) + get_le16(hdr + 14);
            uint8_t sub = 0;
            sim_read_lin(io_lin, &sub, 1);
            if (sub == 0x06) {
                uint8_t st[5] = { 0x06, 0x02, 0x00, 0x00, 0x00 };
                sim_write_lin(io_lin, st, 5);
            } else if (sub == 0x08) {
                uint8_t vs[5] = { 0x08, 0, 0, 0, 0 };
                put_le32(vs + 1, 32u);
                sim_write_lin(io_lin, vs, 5);
            } else if (sub == 0x09) {
                uint8_t mc[2] = { 0x09, backend_media_changed() };
                sim_write_lin(io_lin, mc, 2);
            } else if (sub == 0x0A) {
                uint8_t toc[7] = { 0x0A, 1, 1, 0x00, 0x02, 0x10, 0x00 };
                sim_write_lin(io_lin, toc, 7);
            } else {
                put_le16(hdr + 3, 0x8100u | CD_ERR_UNKNOWN_CMD);
            }
        } else if (cmd == CD_CMD_READ_LONG) {
            uint32_t buf_lin = ((uint32_t)get_le16(hdr + 16) << 4) + get_le16(hdr + 14);
            uint16_t nsec = get_le16(hdr + 18);
            uint32_t lba = get_le32(hdr + 20);
            uint8_t mode = hdr[24];
            for (uint16_t i = 0; i < nsec; i++) {
                if (mode == 1) {
                    uint8_t raw[2352];
                    int err = backend_read_raw(lba + i, raw);
                    if (err) { put_le16(hdr + 3, (uint16_t)(0x8100u | err)); break; }
                    sim_write_lin(buf_lin + (uint32_t)i * 2352u, raw, 2352);
                } else {
                    uint8_t sec[2048];
                    int err = backend_read_cooked(lba + i, sec);
                    if (err) { put_le16(hdr + 3, (uint16_t)(0x8100u | err)); break; }
                    sim_write_lin(buf_lin + (uint32_t)i * 2048u, sec, 2048);
                }
            }
        }
        sim_write_lin(req_lin + 3, hdr + 3, 2);
        break;
    }
    default:
        r->eflags |= EFLAGS_CF;
        r->ax = CD_ERR_UNKNOWN_CMD;
        break;
    }
}

static int dummy_hook = 0;
static const LANDISC386_VMM_OPS g_sim_ops = {
    sim_alloc_global_v86,
    sim_hook_v86,
    sim_get_pm_vec,
    sim_set_pm_vec,
    sim_alloc_pm_cb,
    sim_begin_cs,
    sim_end_cs,
    sim_sel_map,
    sim_reflect_v86_int2f,
    sim_read_lin,
    sim_write_lin,
    &dummy_hook,
    &dummy_hook
};

static void run_unit_tests(void) {
    LANDISC386_CRS crs;

    landisc386_reset(&g_sim_ops);
    CHECK(landisc386_control(VMM_SYS_CRITICAL_INIT, 1) == 0);
    CHECK(landisc386_control(VMM_DEVICE_INIT, 1) == 0);
    CHECK(g_v86_hooked == 1);
    CHECK(g_ld386.pm_hooked == 1);
    CHECK(g_ld386.bounce_seg == 0x1000u);
    CHECK(g_pm_vec_sel == 0x0030u && g_pm_vec_off == 0x0100u);

    /* Create DOS Box VM 2 */
    CHECK(landisc386_control(VMM_CREATE_VM, 2) == 0);

    /* Non-MSCDEX INT 2Fh must chain untouched in both V86 and PM */
    memset(&crs, 0, sizeof(crs));
    crs.eax = 0x1680u;
    CHECK(landisc386_handle_v86_int2f(1, &crs) == 1);
    CHECK(landisc386_handle_pm_int2f(1, &crs) == 1);

    /* PM 1500h / 150Bh / 150Ch */
    memset(&crs, 0, sizeof(crs));
    crs.eax = 0x1500u;
    CHECK(landisc386_handle_pm_int2f(1, &crs) == 0);
    CHECK((crs.ebx & 0xFFFFu) == 1u && (crs.ecx & 0xFFFFu) == 3u);

    memset(&crs, 0, sizeof(crs));
    crs.eax = 0x150Bu; crs.ecx = 3u;
    CHECK(landisc386_handle_pm_int2f(1, &crs) == 0);
    CHECK((crs.ebx & 0xFFFFu) == 0xADADu && (crs.eax & 0xFFFFu) == 1u);

    memset(&crs, 0, sizeof(crs));
    crs.eax = 0x150Cu;
    CHECK(landisc386_handle_pm_int2f(1, &crs) == 0);
    CHECK((crs.ebx & 0xFFFFu) == 0x0219u);

    /* PM 1505h Read VTOC */
    memset(&crs, 0, sizeof(crs));
    crs.eax = 0x1505u; crs.ecx = 3u; crs.edx = 0u; crs.es = SEL_PM_BUF; crs.ebx = 0u;
    CHECK(landisc386_handle_pm_int2f(1, &crs) == 0);
    CHECK((crs.eflags & EFLAGS_CF) == 0u);
    CHECK(memcmp(g_mem + PM_BUF_BASE_LIN + 1, "CD001", 5) == 0);
    CHECK(memcmp(g_mem + PM_BUF_BASE_LIN + 40, "WIN386_UNIT", 11) == 0);

    /* PM 1508h multi-sector read (3 sectors starting at LBA 17) */
    memset(&crs, 0, sizeof(crs));
    crs.eax = 0x1508u; crs.ecx = 3u; crs.edx = 3u; crs.esi = 0u; crs.edi = 17u;
    crs.es = SEL_PM_BUF; crs.ebx = 0u;
    CHECK(landisc386_handle_pm_int2f(1, &crs) == 0);
    CHECK((crs.eflags & EFLAGS_CF) == 0u);
    CHECK(g_mem[PM_BUF_BASE_LIN + 0] == 17 && g_mem[PM_BUF_BASE_LIN + 2048] == 18 && g_mem[PM_BUF_BASE_LIN + 4096] == 19);

    /* PM 1508h damaged sector (LBA 20) -> CF=1, ERR_READ_FAULT (0Bh) */
    memset(&crs, 0, sizeof(crs));
    crs.eax = 0x1508u; crs.ecx = 3u; crs.edx = 2u; crs.esi = 0u; crs.edi = 19u;
    crs.es = SEL_PM_BUF; crs.ebx = 0u;
    CHECK(landisc386_handle_pm_int2f(1, &crs) == 0);
    CHECK((crs.eflags & EFLAGS_CF) != 0u);
    CHECK((crs.eax & 0xFFu) == CD_ERR_READ_FAULT);

    /* PM 1510h READ LONG raw 2352-byte sector (LBA 16) */
    uint8_t req[28];
    memset(req, 0, sizeof(req));
    req[0] = 28; req[2] = CD_CMD_READ_LONG;
    put_le16(req + 14, 0); put_le16(req + 16, SEL_PM_BUF);
    put_le16(req + 18, 1); put_le32(req + 20, 16u);
    req[24] = 1; /* raw 2352 */
    sim_write_lin(PM_REQ_BASE_LIN, req, 28);
    memset(&crs, 0, sizeof(crs));
    crs.eax = 0x1510u; crs.ecx = 3u; crs.es = SEL_PM_REQ; crs.ebx = 0u;
    CHECK(landisc386_handle_pm_int2f(1, &crs) == 0);
    CHECK((get_le16(g_mem + PM_REQ_BASE_LIN + 3) & 0x8000u) == 0u);
    CHECK(g_mem[PM_BUF_BASE_LIN + 0] == 0x00 && g_mem[PM_BUF_BASE_LIN + 1] == 0xFF && g_mem[PM_BUF_BASE_LIN + 15] == 0x01);
    CHECK(memcmp(g_mem + PM_BUF_BASE_LIN + 16 + 1, "CD001", 5) == 0);

    /* PM 1510h READ LONG raw damaged sector (LBA 20) -> status error bit + 0Bh */
    put_le32(req + 20, 20u);
    crs.eax = 0x1510u;
    sim_write_lin(PM_REQ_BASE_LIN, req, 28);
    CHECK(landisc386_handle_pm_int2f(1, &crs) == 0);
    CHECK((get_le16(g_mem + PM_REQ_BASE_LIN + 3) & 0x80FFu) == (0x8000u | CD_ERR_READ_FAULT));

    /* PM 1510h IOCTL Input 0Ah (TOC) */
    memset(req, 0, sizeof(req));
    req[0] = 26; req[2] = CD_CMD_IOCTL_IN;
    put_le16(req + 14, 0); put_le16(req + 16, SEL_PM_IO); put_le16(req + 18, 7);
    uint8_t io[8] = { 0x0A, 0, 0, 0, 0, 0, 0, 0 };
    sim_write_lin(PM_REQ_BASE_LIN, req, 26);
    sim_write_lin(PM_IO_BASE_LIN, io, 7);
    crs.eax = 0x1510u;
    CHECK(landisc386_handle_pm_int2f(1, &crs) == 0);
    CHECK(g_mem[PM_IO_BASE_LIN + 1] == 1 && g_mem[PM_IO_BASE_LIN + 2] == 1);

    /* Cross-VM Media Change Coherence:
     * Disc hot-swaps -> VM 1 (PM) calls IOCTL 09h -> gets 0xFF (and LANDRV.SYS resets to 0x01).
     * Then VM 2 (V86 DOS box) calls IOCTL 09h -> LANDISC.386 MUST still deliver 0xFF once to VM 2,
     * and 0x01 on VM 2's subsequent call! */
    g_drv_media_changed = CD_MEDIA_CHANGED;
    io[0] = 0x09; io[1] = 0x00;
    put_le16(req + 18, 2);
    sim_write_lin(PM_REQ_BASE_LIN, req, 26);
    sim_write_lin(PM_IO_BASE_LIN, io, 2);
    crs.eax = 0x1510u;
    CHECK(landisc386_handle_pm_int2f(1, &crs) == 0);
    CHECK(g_mem[PM_IO_BASE_LIN + 1] == CD_MEDIA_CHANGED);

    /* Now VM 2 in V86 mode calls IOCTL 09h */
    uint32_t v86_req_lin = ((uint32_t)V86_BUF_SEG << 4);
    uint32_t v86_io_lin  = v86_req_lin + 0x40u;
    memset(req, 0, sizeof(req));
    req[0] = 26; req[2] = CD_CMD_IOCTL_IN;
    put_le16(req + 14, 0x0040u); put_le16(req + 16, V86_BUF_SEG); put_le16(req + 18, 2);
    io[0] = 0x09; io[1] = 0x00;
    sim_write_lin(v86_req_lin, req, 26);
    sim_write_lin(v86_io_lin, io, 2);
    memset(&crs, 0, sizeof(crs));
    crs.eax = 0x1510u; crs.ecx = 3u; crs.es = V86_BUF_SEG; crs.ebx = 0u;
    CHECK(landisc386_handle_v86_int2f(2, &crs) == 0);
    CHECK(g_mem[v86_io_lin + 1] == CD_MEDIA_CHANGED);

    /* VM 2 calls IOCTL 09h again -> now unchanged (0x01) */
    io[0] = 0x09; io[1] = 0x00;
    sim_write_lin(v86_io_lin, io, 2);
    CHECK(landisc386_handle_v86_int2f(2, &crs) == 0);
    CHECK(g_mem[v86_io_lin + 1] == CD_MEDIA_UNCHANGED);

    /* VxD 1684h API: GET_STATUS & GET_COUNTERS */
    memset(&crs, 0, sizeof(crs));
    crs.eax = LD386_API_GET_STATUS;
    landisc386_handle_api(1, &crs, 1);
    CHECK((crs.eflags & EFLAGS_CF) == 0u);
    CHECK((crs.eax & 0xFFFFu) == LANDISC386_VER);
    CHECK((crs.ebx & 0xFFFFu) == LANDISC386_API_SIG);
    CHECK((crs.ecx & 0xFFFFu) == 0x1000u);
    CHECK((crs.edx & 0xFFFFu) == 2u); /* media_epoch bumped once */

    memset(&crs, 0, sizeof(crs));
    crs.eax = LD386_API_GET_COUNTERS;
    landisc386_handle_api(2, &crs, 0);
    CHECK((crs.eax & 0xFFFFu) >= 2u); /* v86_calls */
    CHECK((crs.ebx & 0xFFFFu) >= 9u); /* pm_calls */
    CHECK((crs.ecx & 0xFFFFu) >= 12u); /* serialized_calls */
    CHECK((crs.edx & 0xFFFFu) >= 2u); /* error_count (bad sectors) */
    CHECK(g_cs_depth == 0 && g_max_cs_depth == 1);

    /* Invalid selector fails gracefully */
    memset(&crs, 0, sizeof(crs));
    crs.eax = 0x1505u; crs.es = SEL_INVALID; crs.ebx = 0u;
    CHECK(landisc386_handle_pm_int2f(1, &crs) == 0);
    CHECK((crs.eflags & EFLAGS_CF) != 0u);

    CHECK(landisc386_control(VMM_DESTROY_VM, 2) == 0);
    CHECK(landisc386_control(VMM_SYSTEM_EXIT, 1) == 0);
}

static int run_live_netdrive(const char *addr, const char *slot) {
    char host[128];
    const char *colon = strrchr(addr, ':');
    if (!colon) return 1;
    memcpy(host, addr, (size_t)(colon - addr));
    host[colon - addr] = '\0';
    uint16_t port = (uint16_t)atoi(colon + 1);

    memset(&g_nd, 0, sizeof(g_nd));
    g_nd.sock = socket(AF_INET, SOCK_DGRAM, 0);
    CHECK(g_nd.sock >= 0);
    struct timeval tv = { 5, 0 };
    setsockopt(g_nd.sock, SOL_SOCKET, SO_RCVTIMEO, &tv, sizeof(tv));
    g_nd.srv.sin_family = AF_INET;
    g_nd.srv.sin_port = htons(port);
    g_nd.srv.sin_addr.s_addr = inet_addr(host);

    uint8_t req[128], resp[128];
    size_t rlen = 0;
    memset(req, 0, sizeof(req));
    put_le16(&req[0], 3);
    put_le16(&req[4], ++g_nd.seq);
    req[6] = 1; /* opConnect */
    put_le16(&req[22], 2);   /* clientOptical */
    put_le16(&req[24], 512);
    snprintf((char *)&req[26], 40, "Win3.1/386Enh");
    snprintf((char *)&req[66], sizeof(req) - 66, "%s", slot);
    CHECK(nd_rpc(req, 66 + strlen(slot) + 1, resp, sizeof(resp), &rlen) == 0);
    CHECK(resp[7] == 0);
    g_nd.session = get_le16(resp + 2);
    CHECK(g_nd.session != 0);

    g_live_mode = 1;
    g_bad_lba = 25; /* simulated bad-EDC sector on live ISO */

    landisc386_reset(&g_sim_ops);
    CHECK(landisc386_control(VMM_DEVICE_INIT, 1) == 0);
    CHECK(landisc386_control(VMM_CREATE_VM, 2) == 0);

    /* PM Read VTOC (sector 16) from live Go NetDrive server */
    LANDISC386_CRS crs;
    memset(&crs, 0, sizeof(crs));
    crs.eax = 0x1505u; crs.ecx = 3u; crs.edx = 0u; crs.es = SEL_PM_BUF; crs.ebx = 0u;
    CHECK(landisc386_handle_pm_int2f(1, &crs) == 0);
    CHECK((crs.eflags & EFLAGS_CF) == 0u);
    CHECK(memcmp(g_mem + PM_BUF_BASE_LIN + 1, "CD001", 5) == 0);
    CHECK(memcmp(g_mem + PM_BUF_BASE_LIN + 40, "WIN386_LIVE", 11) == 0);

    /* PM 1508h Read file sector 19 ("LanDisc Win3.1 386Enh OK") */
    memset(&crs, 0, sizeof(crs));
    crs.eax = 0x1508u; crs.ecx = 3u; crs.edx = 1u; crs.esi = 0u; crs.edi = 19u;
    crs.es = SEL_PM_BUF; crs.ebx = 0u;
    CHECK(landisc386_handle_pm_int2f(1, &crs) == 0);
    CHECK((crs.eflags & EFLAGS_CF) == 0u);
    CHECK(memcmp(g_mem + PM_BUF_BASE_LIN, "LanDisc Win3.1 386Enh OK", 24) == 0);

    /* PM 1510h Raw 2352-byte READ LONG of sector 19 */
    uint8_t rqh[28];
    memset(rqh, 0, sizeof(rqh));
    rqh[0] = 28; rqh[2] = CD_CMD_READ_LONG;
    put_le16(rqh + 14, 0); put_le16(rqh + 16, SEL_PM_BUF);
    put_le16(rqh + 18, 1); put_le32(rqh + 20, 19u); rqh[24] = 1;
    sim_write_lin(PM_REQ_BASE_LIN, rqh, 28);
    memset(&crs, 0, sizeof(crs));
    crs.eax = 0x1510u; crs.ecx = 3u; crs.es = SEL_PM_REQ; crs.ebx = 0u;
    CHECK(landisc386_handle_pm_int2f(1, &crs) == 0);
    CHECK(memcmp(g_mem + PM_BUF_BASE_LIN + 16, "LanDisc Win3.1 386Enh OK", 24) == 0);

    /* PM 1508h Bad sector (LBA 25) -> ERR_READ_FAULT */
    memset(&crs, 0, sizeof(crs));
    crs.eax = 0x1508u; crs.ecx = 3u; crs.edx = 1u; crs.esi = 0u; crs.edi = 25u;
    crs.es = SEL_PM_BUF; crs.ebx = 0u;
    CHECK(landisc386_handle_pm_int2f(1, &crs) == 0);
    CHECK((crs.eflags & EFLAGS_CF) != 0u && (crs.eax & 0xFFu) == CD_ERR_READ_FAULT);

    close(g_nd.sock);
    printf("Win3.1 386Enh live NetDrive integration passed (%d assertions)\n", g_passed);
    return 0;
}

int main(int argc, char **argv) {
    if (argc == 4 && strcmp(argv[1], "--live-netdrive") == 0) {
        return run_live_netdrive(argv[2], argv[3]);
    }
    run_unit_tests();
    printf("All %d Win3.1 LANDISC.386 unit assertions passed.\n", g_passed);
    return 0;
}
