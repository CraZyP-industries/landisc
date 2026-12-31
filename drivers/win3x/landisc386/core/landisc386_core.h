/*
 * landisc386_core.h - Clean-room Windows 3.1 / WfW 3.11 386 Enhanced Mode VxD Core
 *
 * Virtualizes and serializes real-mode LANDRV.SYS + MSCDEX/SHSUCDX/LANCDX
 * INT 2Fh AX=1500h..1510h access across Windows (System VM) and DOS boxes:
 *   - Cross-VM serialization via VMM critical sections
 *   - Protected-Mode to V86 INT 2Fh 15xxh bounce-buffer translation
 *   - Cooked (2048 B) and Raw (2352 B) READ LONG + IOCTL 06h..0Eh/E0h..E3h
 *   - Damaged-sector error propagation (ERR_READ_FAULT / ERR_CRC)
 *   - Per-VM media-change epoch coherence on disc hot-swap
 *   - VxD V86/PM API via INT 2Fh AX=1684h, BX=0x7C44
 *
 * License: MIT (CraZyP LanDisc)
 */

#ifndef LANDISC386_CORE_H
#define LANDISC386_CORE_H

#include <stdint.h>

#define LANDISC386_DEV_ID       0x7C44u
#define LANDISC386_SDK_VER      0x030Au
#define LANDISC386_VER          0x0100u
#define LANDISC386_API_SIG      0x4C44u /* "LD" */

/* VMM Control Messages (Windows 3.1) */
#define VMM_SYS_CRITICAL_INIT   0x0000u
#define VMM_DEVICE_INIT         0x0001u
#define VMM_INIT_COMPLETE       0x0002u
#define VMM_SYS_VM_INIT         0x0003u
#define VMM_SYS_VM_TERMINATE    0x0004u
#define VMM_SYSTEM_EXIT         0x0005u
#define VMM_CREATE_VM           0x0007u
#define VMM_DESTROY_VM          0x000Cu

/* _Allocate_Global_V86_Data_Area flags */
#define GVDA_PARA_ALIGN         0x00000004u
#define GVDA_ZERO_INIT          0x00000200u

/* Global V86 bounce buffer layout (4096 bytes, paragraph-aligned) */
#define BOUNCE_TOTAL_SIZE       4096u
#define BOUNCE_REQ_OFF          0x0000u /* 64 B: MSCDEX request header */
#define BOUNCE_IOCTL_OFF        0x0040u /* 192 B: IOCTL control block / drive list */
#define BOUNCE_DATA_OFF         0x0100u /* 3840 B: sector data (2048 cooked / 2352 raw) */
#define BOUNCE_IOCTL_MAX        192u

/* MSCDEX / CD-ROM driver constants */
#define CD_CMD_IOCTL_IN         3u
#define CD_CMD_IOCTL_OUT        12u
#define CD_CMD_READ_LONG        128u

#define CD_IOCTL_MEDIA_CHANGED  0x09u
#define CD_MEDIA_UNCHANGED      0x01u
#define CD_MEDIA_CHANGED        0xFFu

#define CD_ERR_WRITE_PROTECT    0x00u
#define CD_ERR_NOT_READY        0x02u
#define CD_ERR_UNKNOWN_CMD      0x03u
#define CD_ERR_CRC              0x04u
#define CD_ERR_READ_FAULT       0x0Bu
#define CD_ERR_DISK_CHANGE      0x0Fu

#define CD_SECTOR_COOKED        2048u
#define CD_SECTOR_RAW           2352u

#define EFLAGS_CF               0x00000001u

/* Maximum simultaneously tracked VMs */
#define LANDISC386_MAX_VMS      32u

/* VxD 1684h API functions (AX) */
#define LD386_API_GET_STATUS    0x0000u
#define LD386_API_GET_COUNTERS  0x0001u
#define LD386_API_NOTIFY_CHANGE 0x0002u

/* Windows 3.1 VMM Client_Reg_Struc (exact byte offsets 0x00..0x47) */
typedef struct __attribute__((packed)) _LANDISC386_CRS {
    uint32_t edi;       /* +0x00 */
    uint32_t esi;       /* +0x04 */
    uint32_t ebp;       /* +0x08 */
    uint32_t res_esp;   /* +0x0C */
    uint32_t ebx;       /* +0x10 */
    uint32_t edx;       /* +0x14 */
    uint32_t ecx;       /* +0x18 */
    uint32_t eax;       /* +0x1C */
    uint32_t error;     /* +0x20 */
    uint32_t eip;       /* +0x24 */
    uint16_t cs;        /* +0x28 */
    uint16_t pad_cs;    /* +0x2A */
    uint32_t eflags;    /* +0x2C */
    uint32_t esp;       /* +0x30 */
    uint16_t ss;        /* +0x34 */
    uint16_t pad_ss;    /* +0x36 */
    uint16_t es;        /* +0x38 */
    uint16_t pad_es;    /* +0x3A */
    uint16_t ds;        /* +0x3C */
    uint16_t pad_ds;    /* +0x3E */
    uint16_t fs;        /* +0x40 */
    uint16_t pad_fs;    /* +0x42 */
    uint16_t gs;        /* +0x44 */
    uint16_t pad_gs;    /* +0x46 */
} LANDISC386_CRS;

/* Compact register packet for nested V86 INT 2Fh reflection */
typedef struct _LANDISC386_REGS {
    uint16_t ax, bx, cx, dx, si, di, es, ds;
    uint32_t eflags;
} LANDISC386_REGS;

/* VMM / host abstraction table */
typedef struct _LANDISC386_VMM_OPS {
    uint32_t (*alloc_global_v86)(uint32_t size, uint32_t flags);
    int      (*hook_v86_int_chain)(uint32_t int_num, void *hook_fn);
    void     (*get_pm_int_vector)(uint32_t int_num, uint16_t *sel, uint32_t *off);
    void     (*set_pm_int_vector)(uint32_t int_num, uint16_t sel, uint32_t off);
    uint32_t (*alloc_pm_callback)(void *cb_fn, uint32_t ref_data);
    void     (*begin_critical_section)(uint32_t flags);
    void     (*end_critical_section)(void);
    uint32_t (*selector_map_flat)(uint32_t vm, uint16_t sel);
    void     (*reflect_v86_int2f)(uint32_t vm, LANDISC386_CRS *live_crs, LANDISC386_REGS *regs);
    void     (*read_linear)(uint32_t linear, void *dst, uint32_t len);
    void     (*write_linear)(uint32_t linear, const void *src, uint32_t len);
    void    *v86_int2f_hook;
    void    *pm_int2f_cb;
} LANDISC386_VMM_OPS;

typedef struct _LANDISC386_VM_SLOT {
    uint32_t vm_handle;
    uint32_t seen_media_epoch;
    uint8_t  in_use;
} LANDISC386_VM_SLOT;

typedef struct _LANDISC386_STATE {
    const LANDISC386_VMM_OPS *ops;
    uint32_t bounce_linear;
    uint16_t bounce_seg;
    uint16_t old_pm_int2f_sel;
    uint32_t old_pm_int2f_off;
    uint32_t media_epoch;
    uint32_t v86_calls;
    uint32_t pm_calls;
    uint32_t serialized_calls;
    uint32_t error_count;
    uint8_t  initialized;
    uint8_t  pm_hooked;
    LANDISC386_VM_SLOT vms[LANDISC386_MAX_VMS];
} LANDISC386_STATE;

/* Global state and reentrancy guard (referenced from vxd386_entry.S) */
extern LANDISC386_STATE g_ld386;
extern volatile uint32_t g_in_reflect;
extern uint16_t g_old_pm_int2f_sel;
extern uint32_t g_old_pm_int2f_off;

/* Core entry points */
void     landisc386_reset(const LANDISC386_VMM_OPS *ops);
uint32_t landisc386_control(uint32_t msg, uint32_t vm);
int      landisc386_handle_v86_int2f(uint32_t vm, LANDISC386_CRS *crs);
int      landisc386_handle_pm_int2f(uint32_t vm, LANDISC386_CRS *crs);
void     landisc386_handle_api(uint32_t vm, LANDISC386_CRS *crs, int is_pm);

#endif /* LANDISC386_CORE_H */
