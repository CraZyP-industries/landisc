/*
 * vxd_entry.S - Clean-room Windows 95/98/ME VxD DDB and VMM/IOS Entry Stubs
 *
 * Placed at offset 0 of LE Object 1 so Entry Table ordinal 1 points directly
 * to the Device Descriptor Block (DDB).
 *
 * License: MIT (CraZyP LanDisc)
 */

    .section .vxd_ddb, "awx"
    .globl _LANDISC_DDB
_LANDISC_DDB:
    .long 0x00000000                /* +0x00 DDB_Next (filled in by VMM) */
    .word 0x0400                    /* +0x04 DDB_SDK_Version (Windows 95 = 4.00) */
    .word 0x0000                    /* +0x06 DDB_Req_Device_Number (no reserved ID) */
    .byte 0x01                      /* +0x08 DDB_Dev_Major_Version */
    .byte 0x00                      /* +0x09 DDB_Dev_Minor_Version */
    .word 0x0000                    /* +0x0A DDB_Flags (owned by VMM) */
    .ascii "LANDISC "               /* +0x0C DDB_Name (8 bytes, space-padded) */
    .long 0x80000000                /* +0x14 DDB_Init_Order (no ordering requirement) */
    .long _landisc9x_control_proc   /* +0x18 DDB_Control_Proc */
    .long 0x00000000                /* +0x1C DDB_V86_API_Proc */
    .long 0x00000000                /* +0x20 DDB_PM_API_Proc */
    .long 0x00000000                /* +0x24 DDB_V86_API_CSIP */
    .long 0x00000000                /* +0x28 DDB_PM_API_CSIP */
    .long 0x00000000                /* +0x2C DDB_Reference_Data (an IOS driver puts its DRP here) */
    .long 0x00000000                /* +0x30 DDB_Service_Table_Ptr */
    .long 0x00000000                /* +0x34 DDB_Service_Table_Size */
    .long 0x00000000                /* +0x38 DDB_Win32_Service_Table */
    .long 0x50726576                /* +0x3C DDB_Prev (placeholder tag 'Prev') */
    .long 0x00000050                /* +0x40 DDB_Size (80 bytes) */
    .long 0x52737631                /* +0x44 DDB_Reserved1 (tag 'Rsv1') */
    .long 0x52737632                /* +0x48 DDB_Reserved2 (tag 'Rsv2') */
    .long 0x52737633                /* +0x4C DDB_Reserved3 (tag 'Rsv3') */
    .if (. - _LANDISC_DDB) != 0x50
    .error "LANDISC_DDB must be exactly 0x50 bytes"
    .endif

    .text
    .globl _landisc9x_control_proc
    .extern _landisc9x_vmm_dispatch
_landisc9x_control_proc:
    pushl %ebx
    pushl %esi
    pushl %edi
    pushl %ebp

    /* Call C dispatcher: uint32_t landisc9x_vmm_dispatch(msg, vm, dioc_ptr) */
    pushl %esi
    pushl %ebx
    pushl %eax
    call _landisc9x_vmm_dispatch
    addl $12, %esp

    /* VMM convention: CF=0 on success, CF=1 on failure (W32_DEVICEIOCONTROL uses EAX) */
    cmpl $0, %eax
    je 1f
    stc
    jmp 2f
1:
    clc
2:
    popl %ebp
    popl %edi
    popl %esi
    popl %ebx
    ret

    .globl _landisc9x_aep_thunk
    .extern _landisc9x_handle_aep
_landisc9x_aep_thunk:
    /* IOS calls AEP handler with pointer to AEP on stack [esp+4] (cdecl) */
    jmp _landisc9x_handle_aep

    .globl _landisc9x_ior_thunk
    .extern _landisc9x_handle_ior
_landisc9x_ior_thunk:
    /* IOS calls RequestHandler with pointer to IOP on stack [esp+4] (cdecl) */
    jmp _landisc9x_handle_ior
