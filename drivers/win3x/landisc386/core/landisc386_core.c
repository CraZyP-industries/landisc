/*
 * landisc386_core.c - Clean-room Windows 3.1 / WfW 3.11 386 Enhanced Mode VxD Core
 *
 * Freestanding 32-bit C99 implementation compiled into both LANDISC.386 (Ring-0)
 * and the host unit/loopback test suite (test_win386).
 *
 * License: MIT (CraZyP LanDisc)
 */

#include "landisc386_core.h"

LANDISC386_STATE g_ld386;
volatile uint32_t g_in_reflect = 0;
uint16_t g_old_pm_int2f_sel = 0;
uint32_t g_old_pm_int2f_off = 0;

static void ld_memset(void *dst, uint8_t val, uint32_t len) {
    uint8_t *p = (uint8_t *)dst;
    while (len--) {
        *p++ = val;
    }
}

static uint16_t rd_u16(const uint8_t *p) {
    return (uint16_t)((uint16_t)p[0] | ((uint16_t)p[1] << 8));
}

static uint32_t rd_u32(const uint8_t *p) {
    return (uint32_t)p[0] | ((uint32_t)p[1] << 8) |
           ((uint32_t)p[2] << 16) | ((uint32_t)p[3] << 24);
}

static void wr_u16(uint8_t *p, uint16_t v) {
    p[0] = (uint8_t)(v & 0xFFu);
    p[1] = (uint8_t)((v >> 8) & 0xFFu);
}

static void wr_u32(uint8_t *p, uint32_t v) {
    p[0] = (uint8_t)(v & 0xFFu);
    p[1] = (uint8_t)((v >> 8) & 0xFFu);
    p[2] = (uint8_t)((v >> 16) & 0xFFu);
    p[3] = (uint8_t)((v >> 24) & 0xFFu);
}

static LANDISC386_VM_SLOT *find_or_add_vm(uint32_t vm) {
    LANDISC386_VM_SLOT *free_slot = 0;
    for (uint32_t i = 0; i < LANDISC386_MAX_VMS; i++) {
        if (g_ld386.vms[i].in_use && g_ld386.vms[i].vm_handle == vm) {
            return &g_ld386.vms[i];
        }
        if (!g_ld386.vms[i].in_use && !free_slot) {
            free_slot = &g_ld386.vms[i];
        }
    }
    if (free_slot) {
        free_slot->in_use = 1;
        free_slot->vm_handle = vm;
        free_slot->seen_media_epoch = g_ld386.media_epoch;
    }
    return free_slot;
}

static void remove_vm(uint32_t vm) {
    for (uint32_t i = 0; i < LANDISC386_MAX_VMS; i++) {
        if (g_ld386.vms[i].in_use && g_ld386.vms[i].vm_handle == vm) {
            g_ld386.vms[i].in_use = 0;
            g_ld386.vms[i].vm_handle = 0;
            g_ld386.vms[i].seen_media_epoch = 0;
            return;
        }
    }
}

static void note_media_change(uint32_t reporting_vm) {
    g_ld386.media_epoch++;
    LANDISC386_VM_SLOT *slot = find_or_add_vm(reporting_vm);
    if (slot) {
        slot->seen_media_epoch = g_ld386.media_epoch;
    }
}

/*
 * Reconcile IOCTL Input 09h (Media Changed) across VMs:
 *  - If underlying driver reported 0xFF (changed), bump global epoch so every
 *    other VM will also see 0xFF on its next IOCTL 09h.
 *  - If underlying driver reported 0x01 (unchanged), but this VM has not yet
 *    seen the current global epoch, synthesize 0xFF once for this VM.
 */
static uint8_t reconcile_ioctl_media_changed(uint32_t vm, uint8_t driver_byte) {
    LANDISC386_VM_SLOT *slot = find_or_add_vm(vm);
    if (driver_byte == CD_MEDIA_CHANGED) {
        note_media_change(vm);
        return CD_MEDIA_CHANGED;
    }
    if (slot && slot->seen_media_epoch != g_ld386.media_epoch) {
        slot->seen_media_epoch = g_ld386.media_epoch;
        return CD_MEDIA_CHANGED;
    }
    return driver_byte;
}

void landisc386_reset(const LANDISC386_VMM_OPS *ops) {
    ld_memset(&g_ld386, 0, (uint32_t)sizeof(g_ld386));
    g_ld386.ops = ops;
    g_ld386.media_epoch = 1u;
    g_in_reflect = 0;
    g_old_pm_int2f_sel = 0;
    g_old_pm_int2f_off = 0;
}

uint32_t landisc386_control(uint32_t msg, uint32_t vm) {
    const LANDISC386_VMM_OPS *ops = g_ld386.ops;
    if (!ops) {
        return 1u;
    }

    switch (msg) {
    case VMM_SYS_CRITICAL_INIT:
        return 0u;

    case VMM_DEVICE_INIT: {
        uint32_t lin = ops->alloc_global_v86(BOUNCE_TOTAL_SIZE, GVDA_PARA_ALIGN | GVDA_ZERO_INIT);
        if (lin == 0u || lin >= 0x100000u) {
            return 1u;
        }
        g_ld386.bounce_linear = lin;
        g_ld386.bounce_seg = (uint16_t)(lin >> 4);

        if (ops->hook_v86_int_chain(0x2Fu, ops->v86_int2f_hook) != 0) {
            return 1u;
        }

        if (ops->get_pm_int_vector && ops->set_pm_int_vector && ops->alloc_pm_callback && ops->pm_int2f_cb) {
            uint16_t old_sel = 0;
            uint32_t old_off = 0;
            ops->get_pm_int_vector(0x2Fu, &old_sel, &old_off);
            uint32_t cb = ops->alloc_pm_callback(ops->pm_int2f_cb, 0u);
            if (cb != 0u) {
                g_ld386.old_pm_int2f_sel = old_sel;
                g_ld386.old_pm_int2f_off = old_off;
                g_old_pm_int2f_sel = old_sel;
                g_old_pm_int2f_off = old_off;
                ops->set_pm_int_vector(0x2Fu, (uint16_t)(cb >> 16), (uint32_t)(cb & 0xFFFFu));
                g_ld386.pm_hooked = 1u;
            }
        }

        find_or_add_vm(vm);
        g_ld386.initialized = 1u;
        return 0u;
    }

    case VMM_SYS_VM_INIT:
    case VMM_CREATE_VM:
        find_or_add_vm(vm);
        return 0u;

    case VMM_DESTROY_VM:
        remove_vm(vm);
        return 0u;

    case VMM_SYSTEM_EXIT:
        g_ld386.initialized = 0u;
        return 0u;

    default:
        return 0u;
    }
}

static void reflect_serialized(uint32_t vm, LANDISC386_CRS *live_crs, LANDISC386_REGS *regs) {
    const LANDISC386_VMM_OPS *ops = g_ld386.ops;
    ops->begin_critical_section(0u);
    g_in_reflect = 1u;
    g_ld386.serialized_calls++;
    ops->reflect_v86_int2f(vm, live_crs, regs);
    g_in_reflect = 0u;
    ops->end_critical_section();
}

static void set_crs_ax_cf(LANDISC386_CRS *crs, uint16_t ax, int cf) {
    crs->eax = (crs->eax & 0xFFFF0000u) | (uint32_t)ax;
    if (cf) {
        crs->eflags |= EFLAGS_CF;
    } else {
        crs->eflags &= ~EFLAGS_CF;
    }
}

/*
 * V86 INT 2Fh AX=1500h..1510h handler:
 * Serializes cross-VM access to LANDRV.SYS + packet driver via VMM critical
 * section and keeps per-VM media-change state coherent on IOCTL 09h / 0Fh.
 * Returns 0 if handled (CF=0 to VMM), 1 to chain (CF=1 to VMM).
 */
int landisc386_handle_v86_int2f(uint32_t vm, LANDISC386_CRS *crs) {
    uint16_t ax = (uint16_t)(crs->eax & 0xFFFFu);
    if (!g_ld386.initialized || ax < 0x1500u || ax > 0x1510u || g_in_reflect) {
        return 1;
    }

    const LANDISC386_VMM_OPS *ops = g_ld386.ops;
    g_ld386.v86_calls++;
    find_or_add_vm(vm);

    LANDISC386_REGS r;
    r.ax = ax;
    r.bx = (uint16_t)(crs->ebx & 0xFFFFu);
    r.cx = (uint16_t)(crs->ecx & 0xFFFFu);
    r.dx = (uint16_t)(crs->edx & 0xFFFFu);
    r.si = (uint16_t)(crs->esi & 0xFFFFu);
    r.di = (uint16_t)(crs->edi & 0xFFFFu);
    r.es = crs->es;
    r.ds = crs->ds;
    r.eflags = crs->eflags & ~EFLAGS_CF;

    reflect_serialized(vm, crs, &r);

    /* Inspect results for media-change coherence and error accounting */
    if (r.eflags & EFLAGS_CF) {
        g_ld386.error_count++;
        if ((r.ax & 0xFFu) == CD_ERR_DISK_CHANGE) {
            note_media_change(vm);
        }
    } else if (ax == 0x1510u) {
        /* Check if this was IOCTL Input 09h (Media Changed) or returned ERR_DISK_CHANGE */
        uint32_t req_lin = ((uint32_t)r.es << 4) + (uint32_t)r.bx;
        uint8_t hdr[28];
        ops->read_linear(req_lin, hdr, 28u);
        uint16_t status = rd_u16(hdr + 3);
        if (status & 0x8000u) {
            g_ld386.error_count++;
            if ((status & 0xFFu) == CD_ERR_DISK_CHANGE) {
                note_media_change(vm);
            }
        } else if (hdr[2] == CD_CMD_IOCTL_IN) {
            uint16_t io_off = rd_u16(hdr + 14);
            uint16_t io_seg = rd_u16(hdr + 16);
            uint32_t io_lin = ((uint32_t)io_seg << 4) + (uint32_t)io_off;
            uint8_t io_buf[2];
            ops->read_linear(io_lin, io_buf, 2u);
            if (io_buf[0] == CD_IOCTL_MEDIA_CHANGED) {
                uint8_t reconciled = reconcile_ioctl_media_changed(vm, io_buf[1]);
                if (reconciled != io_buf[1]) {
                    io_buf[1] = reconciled;
                    ops->write_linear(io_lin + 1u, &io_buf[1], 1u);
                }
            }
        }
    }

    crs->eax = (crs->eax & 0xFFFF0000u) | r.ax;
    crs->ebx = (crs->ebx & 0xFFFF0000u) | r.bx;
    crs->ecx = (crs->ecx & 0xFFFF0000u) | r.cx;
    crs->edx = (crs->edx & 0xFFFF0000u) | r.dx;
    crs->esi = (crs->esi & 0xFFFF0000u) | r.si;
    crs->edi = (crs->edi & 0xFFFF0000u) | r.di;
    if (r.eflags & EFLAGS_CF) {
        crs->eflags |= EFLAGS_CF;
    } else {
        crs->eflags &= ~EFLAGS_CF;
    }
    return 0;
}

static int pm_map_ptr(uint32_t vm, uint16_t sel, uint16_t off, uint32_t *out_lin) {
    uint32_t base = g_ld386.ops->selector_map_flat(vm, sel);
    if (base == 0xFFFFFFFFu) {
        return -1;
    }
    *out_lin = base + (uint32_t)off;
    return 0;
}

/*
 * Protected-Mode INT 2Fh AX=1500h..1510h handler:
 * Translates PM ES:BX buffers (and nested 1510h pointers) through the 4 KB
 * global V86 bounce buffer, serializes across VMs, and propagates all errors.
 * Returns 0 if handled (caller calls Simulate_Iret), 1 to chain to old PM INT 2Fh.
 */
int landisc386_handle_pm_int2f(uint32_t vm, LANDISC386_CRS *crs) {
    uint16_t ax = (uint16_t)(crs->eax & 0xFFFFu);
    if (!g_ld386.initialized || ax < 0x1500u || ax > 0x1510u) {
        return 1;
    }

    const LANDISC386_VMM_OPS *ops = g_ld386.ops;
    g_ld386.pm_calls++;
    find_or_add_vm(vm);

    LANDISC386_REGS r;
    r.ax = ax;
    r.bx = (uint16_t)(crs->ebx & 0xFFFFu);
    r.cx = (uint16_t)(crs->ecx & 0xFFFFu);
    r.dx = (uint16_t)(crs->edx & 0xFFFFu);
    r.si = (uint16_t)(crs->esi & 0xFFFFu);
    r.di = (uint16_t)(crs->edi & 0xFFFFu);
    r.es = g_ld386.bounce_seg;
    r.ds = g_ld386.bounce_seg;
    r.eflags = crs->eflags & ~EFLAGS_CF;

    switch (ax) {
    /* Register-only MSCDEX functions */
    case 0x1500u: /* Installation Check */
    case 0x150Bu: /* Drive Check */
    case 0x150Cu: /* MSCDEX Version */
    case 0x150Eu: /* Get/Set Volume Descriptor Preference */
        reflect_serialized(vm, crs, &r);
        crs->eax = (crs->eax & 0xFFFF0000u) | r.ax;
        crs->ebx = (crs->ebx & 0xFFFF0000u) | r.bx;
        crs->ecx = (crs->ecx & 0xFFFF0000u) | r.cx;
        crs->edx = (crs->edx & 0xFFFF0000u) | r.dx;
        if (r.eflags & EFLAGS_CF) {
            crs->eflags |= EFLAGS_CF;
            g_ld386.error_count++;
        } else {
            crs->eflags &= ~EFLAGS_CF;
        }
        return 0;

    case 0x1509u: /* Absolute Disk Write (unsupported on read-only CD-ROM) */
        g_ld386.error_count++;
        set_crs_ax_cf(crs, CD_ERR_UNKNOWN_CMD, 1);
        return 0;

    case 0x1501u: /* Get Drive Device List (5 bytes per drive, max 26 drives = 130 B) */
    case 0x150Du: /* Get Drive Letters (1 byte per drive, max 26 bytes) */ {
        uint32_t dst_lin = 0;
        if (pm_map_ptr(vm, crs->es, (uint16_t)(crs->ebx & 0xFFFFu), &dst_lin) != 0) {
            g_ld386.error_count++;
            set_crs_ax_cf(crs, CD_ERR_READ_FAULT, 1);
            return 0;
        }
        /* Query drive count first via 1500h */
        LANDISC386_REGS q = r;
        q.ax = 0x1500u;
        q.bx = 0u;
        reflect_serialized(vm, crs, &q);
        uint16_t n_drives = q.bx;
        if (n_drives > 26u) {
            n_drives = 26u;
        }
        uint32_t copy_len = (ax == 0x1501u) ? (uint32_t)n_drives * 5u : (uint32_t)n_drives;
        if (copy_len > BOUNCE_IOCTL_MAX) {
            copy_len = BOUNCE_IOCTL_MAX;
        }
        r.es = g_ld386.bounce_seg;
        r.bx = BOUNCE_IOCTL_OFF;
        reflect_serialized(vm, crs, &r);
        if ((r.eflags & EFLAGS_CF) == 0u && copy_len > 0u) {
            uint8_t tmp[BOUNCE_IOCTL_MAX];
            ops->read_linear(g_ld386.bounce_linear + BOUNCE_IOCTL_OFF, tmp, copy_len);
            ops->write_linear(dst_lin, tmp, copy_len);
        } else if (r.eflags & EFLAGS_CF) {
            g_ld386.error_count++;
        }
        set_crs_ax_cf(crs, r.ax, (r.eflags & EFLAGS_CF) != 0u);
        return 0;
    }

    case 0x1505u: /* Read VTOC (2048-byte sector into ES:BX) */ {
        uint32_t dst_lin = 0;
        if (pm_map_ptr(vm, crs->es, (uint16_t)(crs->ebx & 0xFFFFu), &dst_lin) != 0) {
            g_ld386.error_count++;
            set_crs_ax_cf(crs, CD_ERR_READ_FAULT, 1);
            return 0;
        }
        r.es = g_ld386.bounce_seg;
        r.bx = BOUNCE_DATA_OFF;
        reflect_serialized(vm, crs, &r);
        if (r.eflags & EFLAGS_CF) {
            g_ld386.error_count++;
            if ((r.ax & 0xFFu) == CD_ERR_DISK_CHANGE) {
                note_media_change(vm);
            }
        } else {
            uint8_t sec[CD_SECTOR_COOKED];
            ops->read_linear(g_ld386.bounce_linear + BOUNCE_DATA_OFF, sec, CD_SECTOR_COOKED);
            ops->write_linear(dst_lin, sec, CD_SECTOR_COOKED);
        }
        set_crs_ax_cf(crs, r.ax, (r.eflags & EFLAGS_CF) != 0u);
        return 0;
    }

    case 0x1508u: /* Absolute Disk Read (CX=drive, ES:BX=buf, SI:DI=LBA, DX=count) */ {
        uint16_t count = (uint16_t)(crs->edx & 0xFFFFu);
        if (count == 0u) {
            set_crs_ax_cf(crs, 0u, 0);
            return 0;
        }
        uint32_t dst_lin = 0;
        if (pm_map_ptr(vm, crs->es, (uint16_t)(crs->ebx & 0xFFFFu), &dst_lin) != 0) {
            g_ld386.error_count++;
            set_crs_ax_cf(crs, CD_ERR_READ_FAULT, 1);
            return 0;
        }
        uint32_t lba = (((uint32_t)(crs->esi & 0xFFFFu)) << 16) | (uint32_t)(crs->edi & 0xFFFFu);
        uint8_t sec[CD_SECTOR_COOKED];
        for (uint16_t i = 0; i < count; i++) {
            r.ax = 0x1508u;
            r.cx = (uint16_t)(crs->ecx & 0xFFFFu);
            r.dx = 1u;
            r.si = (uint16_t)(lba >> 16);
            r.di = (uint16_t)(lba & 0xFFFFu);
            r.es = g_ld386.bounce_seg;
            r.bx = BOUNCE_DATA_OFF;
            r.eflags = crs->eflags & ~EFLAGS_CF;

            reflect_serialized(vm, crs, &r);
            if (r.eflags & EFLAGS_CF) {
                g_ld386.error_count++;
                if ((r.ax & 0xFFu) == CD_ERR_DISK_CHANGE) {
                    note_media_change(vm);
                }
                set_crs_ax_cf(crs, r.ax, 1);
                return 0;
            }
            ops->read_linear(g_ld386.bounce_linear + BOUNCE_DATA_OFF, sec, CD_SECTOR_COOKED);
            ops->write_linear(dst_lin + (uint32_t)i * CD_SECTOR_COOKED, sec, CD_SECTOR_COOKED);
            lba++;
        }
        set_crs_ax_cf(crs, 0u, 0);
        return 0;
    }

    case 0x1510u: /* Send Device Driver Request (CX=drive, ES:BX=request header) */ {
        uint32_t pm_req_lin = 0;
        if (pm_map_ptr(vm, crs->es, (uint16_t)(crs->ebx & 0xFFFFu), &pm_req_lin) != 0) {
            g_ld386.error_count++;
            set_crs_ax_cf(crs, CD_ERR_READ_FAULT, 1);
            return 0;
        }
        uint8_t hdr[32];
        ld_memset(hdr, 0, sizeof(hdr));
        ops->read_linear(pm_req_lin, hdr, 28u);
        uint8_t req_len = hdr[0];
        if (req_len < 13u) {
            req_len = 13u;
        }
        if (req_len > 32u) {
            req_len = 32u;
        }
        if (req_len > 28u) {
            ops->read_linear(pm_req_lin + 28u, hdr + 28u, (uint32_t)(req_len - 28u));
        }

        uint8_t cmd = hdr[2];

        if (cmd == CD_CMD_IOCTL_IN || cmd == CD_CMD_IOCTL_OUT) {
            uint16_t pm_io_off = rd_u16(hdr + 14);
            uint16_t pm_io_sel = rd_u16(hdr + 16);
            uint16_t xfer_len = rd_u16(hdr + 18);
            if (xfer_len > BOUNCE_IOCTL_MAX) {
                xfer_len = BOUNCE_IOCTL_MAX;
            }
            uint32_t pm_io_lin = 0;
            if (pm_map_ptr(vm, pm_io_sel, pm_io_off, &pm_io_lin) != 0) {
                wr_u16(hdr + 3, 0x8100u | CD_ERR_READ_FAULT);
                ops->write_linear(pm_req_lin + 3u, hdr + 3, 2u);
                g_ld386.error_count++;
                set_crs_ax_cf(crs, CD_ERR_READ_FAULT, 1);
                return 0;
            }

            uint8_t io_buf[BOUNCE_IOCTL_MAX];
            if (xfer_len > 0u) {
                ops->read_linear(pm_io_lin, io_buf, xfer_len);
                ops->write_linear(g_ld386.bounce_linear + BOUNCE_IOCTL_OFF, io_buf, xfer_len);
            }

            /* Patch bounce request header transfer pointer to bounce_seg:BOUNCE_IOCTL_OFF */
            uint8_t b_hdr[32];
            for (uint32_t i = 0; i < 32u; i++) b_hdr[i] = hdr[i];
            wr_u16(b_hdr + 14, BOUNCE_IOCTL_OFF);
            wr_u16(b_hdr + 16, g_ld386.bounce_seg);
            wr_u16(b_hdr + 18, xfer_len);
            ops->write_linear(g_ld386.bounce_linear + BOUNCE_REQ_OFF, b_hdr, req_len);

            r.es = g_ld386.bounce_seg;
            r.bx = BOUNCE_REQ_OFF;
            reflect_serialized(vm, crs, &r);

            ops->read_linear(g_ld386.bounce_linear + BOUNCE_REQ_OFF, b_hdr, req_len);
            uint16_t status = rd_u16(b_hdr + 3);

            if (xfer_len > 0u) {
                ops->read_linear(g_ld386.bounce_linear + BOUNCE_IOCTL_OFF, io_buf, xfer_len);
                if (cmd == CD_CMD_IOCTL_IN && (status & 0x8000u) == 0u &&
                    xfer_len >= 2u && io_buf[0] == CD_IOCTL_MEDIA_CHANGED) {
                    io_buf[1] = reconcile_ioctl_media_changed(vm, io_buf[1]);
                }
                ops->write_linear(pm_io_lin, io_buf, xfer_len);
            }

            /* Copy status back to PM request header (preserve PM transfer pointer!) */
            ops->write_linear(pm_req_lin + 3u, b_hdr + 3, 2u);
            if (status & 0x8000u) {
                g_ld386.error_count++;
                if ((status & 0xFFu) == CD_ERR_DISK_CHANGE) {
                    note_media_change(vm);
                }
            }
            set_crs_ax_cf(crs, r.ax, (r.eflags & EFLAGS_CF) != 0u);
            return 0;
        }

        if (cmd == CD_CMD_READ_LONG) {
            uint16_t pm_buf_off = rd_u16(hdr + 14);
            uint16_t pm_buf_sel = rd_u16(hdr + 16);
            uint16_t num_secs   = rd_u16(hdr + 18);
            uint32_t start_lba  = rd_u32(hdr + 20);
            uint8_t  read_mode  = hdr[24]; /* 0 = cooked 2048, 1 = raw 2352 */
            uint32_t sec_size   = (read_mode == 1u) ? CD_SECTOR_RAW : CD_SECTOR_COOKED;

            if (num_secs == 0u) {
                uint8_t ok[2] = { 0x00u, 0x01u };
                ops->write_linear(pm_req_lin + 3u, ok, 2u);
                set_crs_ax_cf(crs, 0u, 0);
                return 0;
            }

            uint32_t pm_buf_lin = 0;
            if (pm_map_ptr(vm, pm_buf_sel, pm_buf_off, &pm_buf_lin) != 0) {
                wr_u16(hdr + 3, 0x8100u | CD_ERR_READ_FAULT);
                ops->write_linear(pm_req_lin + 3u, hdr + 3, 2u);
                g_ld386.error_count++;
                set_crs_ax_cf(crs, CD_ERR_READ_FAULT, 1);
                return 0;
            }

            uint8_t sec[CD_SECTOR_RAW];
            uint8_t b_hdr[32];
            uint16_t last_status = 0x0100u;

            for (uint16_t i = 0; i < num_secs; i++) {
                for (uint32_t j = 0; j < 32u; j++) b_hdr[j] = hdr[j];
                wr_u16(b_hdr + 3, 0u);
                wr_u16(b_hdr + 14, BOUNCE_DATA_OFF);
                wr_u16(b_hdr + 16, g_ld386.bounce_seg);
                wr_u16(b_hdr + 18, 1u);
                wr_u32(b_hdr + 20, start_lba + (uint32_t)i);
                ops->write_linear(g_ld386.bounce_linear + BOUNCE_REQ_OFF, b_hdr, req_len);

                r.ax = 0x1510u;
                r.cx = (uint16_t)(crs->ecx & 0xFFFFu);
                r.es = g_ld386.bounce_seg;
                r.bx = BOUNCE_REQ_OFF;
                r.eflags = crs->eflags & ~EFLAGS_CF;
                reflect_serialized(vm, crs, &r);

                ops->read_linear(g_ld386.bounce_linear + BOUNCE_REQ_OFF, b_hdr, req_len);
                last_status = rd_u16(b_hdr + 3);
                if (last_status & 0x8000u) {
                    g_ld386.error_count++;
                    if ((last_status & 0xFFu) == CD_ERR_DISK_CHANGE) {
                        note_media_change(vm);
                    }
                    ops->write_linear(pm_req_lin + 3u, b_hdr + 3, 2u);
                    set_crs_ax_cf(crs, r.ax, (r.eflags & EFLAGS_CF) != 0u);
                    return 0;
                }
                ops->read_linear(g_ld386.bounce_linear + BOUNCE_DATA_OFF, sec, sec_size);
                ops->write_linear(pm_buf_lin + (uint32_t)i * sec_size, sec, sec_size);
            }

            uint8_t st[2];
            wr_u16(st, last_status);
            ops->write_linear(pm_req_lin + 3u, st, 2u);
            set_crs_ax_cf(crs, 0u, 0);
            return 0;
        }

        /* Non-buffer commands (Open, Close, Input Flush, Prefetch, Seek) */
        ops->write_linear(g_ld386.bounce_linear + BOUNCE_REQ_OFF, hdr, req_len);
        r.es = g_ld386.bounce_seg;
        r.bx = BOUNCE_REQ_OFF;
        reflect_serialized(vm, crs, &r);
        ops->read_linear(g_ld386.bounce_linear + BOUNCE_REQ_OFF, hdr, req_len);
        ops->write_linear(pm_req_lin + 3u, hdr + 3, 2u);
        if (rd_u16(hdr + 3) & 0x8000u) {
            g_ld386.error_count++;
        }
        set_crs_ax_cf(crs, r.ax, (r.eflags & EFLAGS_CF) != 0u);
        return 0;
    }

    default:
        /* Any other 15xxh function: reflect serialized without buffer translation */
        reflect_serialized(vm, crs, &r);
        crs->eax = (crs->eax & 0xFFFF0000u) | r.ax;
        crs->ebx = (crs->ebx & 0xFFFF0000u) | r.bx;
        crs->ecx = (crs->ecx & 0xFFFF0000u) | r.cx;
        crs->edx = (crs->edx & 0xFFFF0000u) | r.dx;
        if (r.eflags & EFLAGS_CF) {
            crs->eflags |= EFLAGS_CF;
            g_ld386.error_count++;
        } else {
            crs->eflags &= ~EFLAGS_CF;
        }
        return 0;
    }
}

/*
 * VxD V86 / PM API (obtained via INT 2Fh AX=1684h, BX=0x7C44)
 */
void landisc386_handle_api(uint32_t vm, LANDISC386_CRS *crs, int is_pm) {
    (void)is_pm;
    uint16_t fn = (uint16_t)(crs->eax & 0xFFFFu);
    find_or_add_vm(vm);

    switch (fn) {
    case LD386_API_GET_STATUS:
        crs->eax = (crs->eax & 0xFFFF0000u) | LANDISC386_VER;
        crs->ebx = (crs->ebx & 0xFFFF0000u) | LANDISC386_API_SIG;
        crs->ecx = (crs->ecx & 0xFFFF0000u) | g_ld386.bounce_seg;
        crs->edx = (crs->edx & 0xFFFF0000u) | (uint16_t)(g_ld386.media_epoch & 0xFFFFu);
        crs->eflags &= ~EFLAGS_CF;
        break;

    case LD386_API_GET_COUNTERS:
        crs->eax = (crs->eax & 0xFFFF0000u) | (uint16_t)(g_ld386.v86_calls & 0xFFFFu);
        crs->ebx = (crs->ebx & 0xFFFF0000u) | (uint16_t)(g_ld386.pm_calls & 0xFFFFu);
        crs->ecx = (crs->ecx & 0xFFFF0000u) | (uint16_t)(g_ld386.serialized_calls & 0xFFFFu);
        crs->edx = (crs->edx & 0xFFFF0000u) | (uint16_t)(g_ld386.error_count & 0xFFFFu);
        crs->eflags &= ~EFLAGS_CF;
        break;

    case LD386_API_NOTIFY_CHANGE:
        note_media_change(vm);
        crs->edx = (crs->edx & 0xFFFF0000u) | (uint16_t)(g_ld386.media_epoch & 0xFFFFu);
        crs->eflags &= ~EFLAGS_CF;
        break;

    default:
        crs->eax = (crs->eax & 0xFFFF0000u) | 0xFFFFu;
        crs->eflags |= EFLAGS_CF;
        break;
    }
}
