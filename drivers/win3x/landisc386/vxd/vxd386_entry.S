/*
 * vxd386_entry.S - Clean-room Windows 3.1 / WfW 3.11 VxD DDB & VMM Thunks
 *
 * Placed at offset 0 of LE Object 1 so Entry Table ordinal 1 points directly
 * to the 56-byte Windows 3.1 Device Descriptor Block (DDB_SDK_Version 0x030A).
 *
 * Built with free i686-w64-mingw32-gcc / ld + le386_pack.py. Zero Microsoft DDK files.
 * License: MIT (CraZyP LanDisc)
 */

    .section .vxd_ddb, "awx"
    .globl _LANDISC_DDB
_LANDISC_DDB:
    .long 0x00000000                /* +0x00 DDB_Next */
    .word 0x030A                    /* +0x04 DDB_SDK_Version (Windows 3.1) */
    .word 0x7C44                    /* +0x06 DDB_Req_Device_Number (OEM ID 0x7C44) */
    .byte 0x01                      /* +0x08 DDB_Dev_Major_Version */
    .byte 0x00                      /* +0x09 DDB_Dev_Minor_Version */
    .word 0x0000                    /* +0x0A DDB_Flags */
    .ascii "LANDISC "               /* +0x0C DDB_Name (8 bytes, space-padded) */
    .long 0x80000000                /* +0x14 DDB_Init_Order (Undefined_Init_Order) */
    .long _ld386_control_proc       /* +0x18 DDB_Control_Proc */
    .long _ld386_v86_api_proc       /* +0x1C DDB_V86_API_Proc */
    .long _ld386_pm_api_proc        /* +0x20 DDB_PM_API_Proc */
    .long 0x00000000                /* +0x24 DDB_V86_API_CSIP */
    .long 0x00000000                /* +0x28 DDB_PM_API_CSIP */
    .long 0x00000000                /* +0x2C DDB_Reference_Data */
    .long 0x00000000                /* +0x30 DDB_Service_Table_Ptr */
    .long 0x00000000                /* +0x34 DDB_Service_Table_Size */
    /* Total Windows 3.1 DDB size: 0x38 (56) bytes */

    .text

    .extern _landisc386_reset
    .extern _landisc386_control
    .extern _landisc386_handle_v86_int2f
    .extern _landisc386_handle_pm_int2f
    .extern _landisc386_handle_api
    .extern _g_in_reflect
    .extern _g_old_pm_int2f_sel
    .extern _g_old_pm_int2f_off

/* =========================================================================
 * VMM Service Wrappers (Windows 3.1 VMM Device ID 0x0001)
 * ========================================================================= */

_vmm_alloc_global_v86:
    /* uint32_t (uint32_t size, uint32_t flags) */
    pushl 8(%esp)                   /* flags */
    pushl 8(%esp)                   /* size */
    int $0x20
    .long 0x000100A8                /* _Allocate_Global_V86_Data_Area */
    addl $8, %esp
    ret

_vmm_hook_v86_int_chain:
    /* int (uint32_t int_num, void *hook_fn) */
    pushl %esi
    movl 8(%esp), %eax
    movl 12(%esp), %esi
    int $0x20
    .long 0x00010041                /* Hook_V86_Int_Chain */
    jc 1f
    xorl %eax, %eax
    popl %esi
    ret
1:
    movl $1, %eax
    popl %esi
    ret

_vmm_get_pm_int_vector:
    /* void (uint32_t int_num, uint16_t *sel, uint32_t *off) */
    pushl %ecx
    pushl %edx
    movl 12(%esp), %eax
    int $0x20
    .long 0x00010044                /* Get_PM_Int_Vector -> CX:EDX */
    movl 16(%esp), %eax
    movw %cx, (%eax)
    movl 20(%esp), %eax
    movl %edx, (%eax)
    popl %edx
    popl %ecx
    ret

_vmm_set_pm_int_vector:
    /* void (uint32_t int_num, uint16_t sel, uint32_t off) */
    pushl %ecx
    pushl %edx
    movl 12(%esp), %eax
    movzwl 16(%esp), %ecx
    movl 20(%esp), %edx
    int $0x20
    .long 0x00010045                /* Set_PM_Int_Vector */
    popl %edx
    popl %ecx
    ret

_vmm_alloc_pm_callback:
    /* uint32_t (void *cb_fn, uint32_t ref_data) -> EAX = (sel<<16)|off or 0 */
    pushl %esi
    pushl %edx
    movl 12(%esp), %esi
    movl 16(%esp), %edx
    int $0x20
    .long 0x0001000C                /* Allocate_PM_Call_Back */
    jc 1f
    popl %edx
    popl %esi
    ret
1:
    xorl %eax, %eax
    popl %edx
    popl %esi
    ret

_vmm_begin_cs:
    /* void (uint32_t flags) */
    pushl %ecx
    movl 8(%esp), %ecx
    int $0x20
    .long 0x0001001F                /* Begin_Critical_Section */
    popl %ecx
    ret

_vmm_end_cs:
    /* void (void) */
    int $0x20
    .long 0x00010020                /* End_Critical_Section */
    ret

_vmm_selector_map_flat:
    /* uint32_t (uint32_t vm, uint16_t sel) */
    pushl $0                        /* flags */
    movzwl 12(%esp), %eax
    pushl %eax                      /* selector */
    pushl 12(%esp)                  /* vm */
    int $0x20
    .long 0x0001006E                /* _SelectorMapFlat */
    addl $12, %esp
    ret

_vmm_reflect_v86_int2f:
    /* void (uint32_t vm, LANDISC386_CRS *live_crs, LANDISC386_REGS *regs) */
    pushl %ebx
    pushl %ebp
    pushl %esi
    pushl %edi

    movl 20(%esp), %ebx             /* vm */
    movl 24(%esp), %ebp             /* live_crs */
    movl 28(%esp), %esi             /* regs */

    int $0x20
    .long 0x00010082                /* Begin_Nest_V86_Exec */

    /* Load regs -> live_crs */
    movzwl 0(%esi), %eax
    movw %ax, 0x1C(%ebp)            /* AX */
    movzwl 2(%esi), %eax
    movw %ax, 0x10(%ebp)            /* BX */
    movzwl 4(%esi), %eax
    movw %ax, 0x18(%ebp)            /* CX */
    movzwl 6(%esi), %eax
    movw %ax, 0x14(%ebp)            /* DX */
    movzwl 8(%esi), %eax
    movw %ax, 0x04(%ebp)            /* SI */
    movzwl 10(%esi), %eax
    movw %ax, 0x00(%ebp)            /* DI */
    movzwl 12(%esi), %eax
    movw %ax, 0x38(%ebp)            /* ES */
    movzwl 14(%esi), %eax
    movw %ax, 0x3C(%ebp)            /* DS */
    /* Preserve V86 VM/IF/IOPL flags set by Begin_Nest_V86_Exec; only clear CF */
    andl $0xFFFFFFFE, 0x2C(%ebp)

    movl $0x2F, %eax
    int $0x20
    .long 0x00010084                /* Exec_Int 2Fh */

    /* Save live_crs -> regs */
    movw 0x1C(%ebp), %ax
    movw %ax, 0(%esi)
    movw 0x10(%ebp), %ax
    movw %ax, 2(%esi)
    movw 0x18(%ebp), %ax
    movw %ax, 4(%esi)
    movw 0x14(%ebp), %ax
    movw %ax, 6(%esi)
    movw 0x04(%ebp), %ax
    movw %ax, 8(%esi)
    movw 0x00(%ebp), %ax
    movw %ax, 10(%esi)
    movw 0x38(%ebp), %ax
    movw %ax, 12(%esi)
    movw 0x3C(%ebp), %ax
    movw %ax, 14(%esi)
    movl 0x2C(%ebp), %eax
    movl %eax, 16(%esi)

    int $0x20
    .long 0x00010086                /* End_Nest_Exec */

    popl %edi
    popl %esi
    popl %ebp
    popl %ebx
    ret

_vmm_read_linear:
    /* void (uint32_t linear, void *dst, uint32_t len) */
    pushl %esi
    pushl %edi
    movl 12(%esp), %esi
    movl 16(%esp), %edi
    movl 20(%esp), %ecx
    cld
    rep movsb
    popl %edi
    popl %esi
    ret

_vmm_write_linear:
    /* void (uint32_t linear, const void *src, uint32_t len) */
    pushl %esi
    pushl %edi
    movl 16(%esp), %esi
    movl 12(%esp), %edi
    movl 20(%esp), %ecx
    cld
    rep movsb
    popl %edi
    popl %esi
    ret

/* =========================================================================
 * Static Ring-0 VMM Operations Table
 * ========================================================================= */
    .data
_ring0_vmm_ops:
    .long _vmm_alloc_global_v86
    .long _vmm_hook_v86_int_chain
    .long _vmm_get_pm_int_vector
    .long _vmm_set_pm_int_vector
    .long _vmm_alloc_pm_callback
    .long _vmm_begin_cs
    .long _vmm_end_cs
    .long _vmm_selector_map_flat
    .long _vmm_reflect_v86_int2f
    .long _vmm_read_linear
    .long _vmm_write_linear
    .long _ld386_v86_int2f_hook
    .long _ld386_pm_int2f_cb

_ring0_inited:
    .long 0

    .text

/* =========================================================================
 * DDB_Control_Proc (EAX = msg, EBX = VM handle)
 * ========================================================================= */
    .globl _ld386_control_proc
_ld386_control_proc:
    pushl %ebx
    pushl %ecx
    pushl %edx
    pushl %esi
    pushl %edi
    pushl %ebp

    cmpl $0, _ring0_inited
    jne 1f
    movl $1, _ring0_inited
    pushl %eax
    pushl %ebx
    pushl $_ring0_vmm_ops
    call _landisc386_reset
    addl $4, %esp
    popl %ebx
    popl %eax
1:
    pushl %ebx
    pushl %eax
    call _landisc386_control
    addl $8, %esp

    cmpl $0, %eax
    je 2f
    stc
    jmp 3f
2:
    clc
3:
    popl %ebp
    popl %edi
    popl %esi
    popl %edx
    popl %ecx
    popl %ebx
    ret

/* =========================================================================
 * V86 INT 2Fh Chain Hook (EAX = 0x2F, EBX = VM, EBP = CRS)
 * Fast-path chains non-1500h..1510h or reflected calls in 5 instructions.
 * ========================================================================= */
    .globl _ld386_v86_int2f_hook
_ld386_v86_int2f_hook:
    cmpw $0x1500, 0x1C(%ebp)
    jb 1f
    cmpw $0x1510, 0x1C(%ebp)
    ja 1f
    cmpl $0, _g_in_reflect
    jne 1f

    pushal
    pushl %ebp
    pushl %ebx
    call _landisc386_handle_v86_int2f
    addl $8, %esp
    cmpl $0, %eax
    popal
    jne 1f
    clc                             /* CF=0: handled */
    ret
1:
    stc                             /* CF=1: chain to next V86 INT 2Fh handler */
    ret

/* =========================================================================
 * Protected-Mode INT 2Fh Callback (EBX = VM, EBP = CRS, EDX = RefData)
 * ========================================================================= */
    .globl _ld386_pm_int2f_cb
_ld386_pm_int2f_cb:
    cmpw $0x1500, 0x1C(%ebp)
    jb 1f
    cmpw $0x1510, 0x1C(%ebp)
    ja 1f

    pushal
    pushl %ebp
    pushl %ebx
    call _landisc386_handle_pm_int2f
    addl $8, %esp
    cmpl $0, %eax
    popal
    jne 1f

    /* Handled: save updated CF, pop PM interrupt frame, then apply CF */
    movl 0x2C(%ebp), %eax
    andl $1, %eax
    pushl %eax
    int $0x20
    .long 0x00010047                /* Simulate_Iret */
    popl %eax
    andl $0xFFFFFFFE, 0x2C(%ebp)
    orl %eax, 0x2C(%ebp)
    ret
1:
    /* Chain to previous PM INT 2Fh handler by redirecting Client CS:EIP */
    movw _g_old_pm_int2f_sel, %ax
    movw %ax, 0x28(%ebp)
    movl _g_old_pm_int2f_off, %eax
    movl %eax, 0x24(%ebp)
    ret

/* =========================================================================
 * DDB_V86_API_Proc & DDB_PM_API_Proc (EBX = VM, EBP = CRS)
 * ========================================================================= */
    .globl _ld386_v86_api_proc
_ld386_v86_api_proc:
    pushal
    pushl $0
    pushl %ebp
    pushl %ebx
    call _landisc386_handle_api
    addl $12, %esp
    popal
    ret

    .globl _ld386_pm_api_proc
_ld386_pm_api_proc:
    pushal
    pushl $1
    pushl %ebp
    pushl %ebx
    call _landisc386_handle_api
    addl $12, %esp
    popal
    ret
