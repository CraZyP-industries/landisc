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
    .long 0x00000000                /* +0x00 DDB_Next */
    .word 0x0000                    /* +0x04 DDB_SDK_Version (0 on Win95 CD VxDs) */
    .word 0x0400                    /* +0x06 DDK version 4.00, matching Win95 CD VxDs */
    .word 0x0000                    /* +0x08 DDB_Req_Device_Number (UNDEFINED_DEVICE_ID) */
    .byte 0x01                      /* +0x0A DDB_Dev_Major_Version */
    .byte 0x00                      /* +0x0B DDB_Dev_Minor_Version */
    .word 0x0000                    /* +0x0C DDB_Flags */
    .ascii "LANDISC "               /* +0x0E DDB_Name (8 bytes, space-padded) */
    .long 0x80000000                /* +0x16 DDB_Init_Order (UNDEFINED_INIT_ORDER) */
    .long _landisc9x_control_proc   /* +0x1A DDB_Control_Proc */
    .long 0x00000000                /* +0x1E DDB_V86_API_Proc */
    .long 0x00000000                /* +0x22 DDB_PM_API_Proc */
    .long 0x00000000                /* +0x26 DDB_V86_API_CSIP */
    .long 0x00000000                /* +0x2A DDB_PM_API_CSIP */
    .long 0x00000000                /* +0x2E DDB_Reference_Data */
    .long 0x00000000                /* +0x32 DDB_Service_Table_Ptr */
    .long 0x00000000                /* +0x36 DDB_Service_Table_Size */
    .long 0x00000000                /* +0x3A DDB_Win32_Service_Table */
    .long 0x00000000                /* +0x3E DDB_Prev */
    .long 0x00000050                /* +0x42 DDB_Size (80 bytes, Win95 DDB) */
    .long 0x00000000                /* +0x46 DDB_Reserved1 */
    .long 0x00000000                /* +0x4A DDB_Reserved2 */
    .word 0x0000                    /* +0x4E DDB_Reserved3 */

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
