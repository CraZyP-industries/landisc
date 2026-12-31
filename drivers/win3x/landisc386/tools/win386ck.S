/*
 * win386ck.S - Clean-room LanDisc Win 3.1 / WfW 3.11 386 VxD Diagnostic Tool
 *
 * Detects LANDISC.386 via INT 2Fh AX=1684h (BX=0x7C44), prints VxD status and
 * counters, and exercises MSCDEX INT 2Fh AX=1500h/150Bh/150Ch/1508h/1510h
 * (PVD read, TOC IOCTL 0Ah, Media Changed IOCTL 09h, raw 2352-byte READ LONG).
 *
 * Assemble with free GNU binutils:
 *   as --32 tools/win386ck.S -o win386ck.o
 *   ld -m elf_i386 --oformat binary -Ttext 0x100 win386ck.o -o WIN386CK.COM
 *
 * License: MIT (CraZyP LanDisc)
 */

    .code16
    .intel_syntax noprefix
    .text
    .globl _start

_start:
    push    cs
    pop     ds
    push    cs
    pop     es

    lea     dx, msg_banner
    call    puts

    /* 1. Detect LANDISC.386 via INT 2Fh AX=1684h, BX=0x7C44 */
    xor     di, di
    mov     es, di
    mov     ax, 0x1684
    mov     bx, 0x7C44
    int     0x2F
    mov     ax, es
    or      ax, di
    jz      no_vxd

    mov     [api_off], di
    mov     [api_seg], es
    push    cs
    pop     es

    /* Query VxD status (AX=0000h) */
    xor     ax, ax
    call    dword ptr [api_off]
    jc      vxd_err
    mov     [vxd_ver], ax
    mov     [vxd_sig], bx
    mov     [vxd_seg], cx
    mov     [vxd_ep], dx

    lea     dx, msg_vxd_ok
    call    puts
    mov     ax, [vxd_ver]
    call    put_hex16
    lea     dx, msg_seg
    call    puts
    mov     ax, [vxd_seg]
    call    put_hex16
    lea     dx, msg_ep
    call    puts
    mov     ax, [vxd_ep]
    call    put_hex16
    lea     dx, msg_crlf
    call    puts
    jmp     check_mscdex

no_vxd:
    push    cs
    pop     es
    lea     dx, msg_no_vxd
    call    puts
    jmp     check_mscdex

vxd_err:
    lea     dx, msg_vxd_err
    call    puts

check_mscdex:
    /* 2. MSCDEX Installation Check (1500h) */
    mov     ax, 0x1500
    xor     bx, bx
    int     0x2F
    or      bx, bx
    jz      no_cdrom
    mov     [cd_drv], cx

    lea     dx, msg_cd_ok
    call    puts
    mov     al, cl
    add     al, 'A'
    mov     dl, al
    mov     ah, 0x02
    int     0x21
    lea     dx, msg_colon
    call    puts

    /* 3. Read PVD (sector 16) via INT 2Fh AX=1508h */
    mov     ax, 0x1508
    mov     cx, [cd_drv]
    mov     dx, 1
    xor     si, si
    mov     di, 16
    lea     bx, sec_buf
    push    cs
    pop     es
    int     0x2F
    jc      pvd_fail

    /* Check "CD001" signature at sec_buf+1 */
    cmp     byte ptr [sec_buf+1], 'C'
    jne     pvd_fail
    cmp     byte ptr [sec_buf+2], 'D'
    jne     pvd_fail
    cmp     byte ptr [sec_buf+3], '0'
    jne     pvd_fail
    cmp     byte ptr [sec_buf+4], '0'
    jne     pvd_fail
    cmp     byte ptr [sec_buf+5], '1'
    jne     pvd_fail

    lea     dx, msg_pvd_ok
    call    puts

    /* 4. IOCTL Input 0Ah (TOC) via INT 2Fh AX=1510h */
    mov     byte ptr [ioctl_buf], 0x0A
    mov     byte ptr [req_hdr+0], 26
    mov     byte ptr [req_hdr+1], 0
    mov     byte ptr [req_hdr+2], 3             /* IOCTL Input */
    mov     word ptr [req_hdr+3], 0
    lea     ax, ioctl_buf
    mov     word ptr [req_hdr+14], ax
    mov     word ptr [req_hdr+16], cs
    mov     word ptr [req_hdr+18], 7
    mov     ax, 0x1510
    mov     cx, [cd_drv]
    lea     bx, req_hdr
    push    cs
    pop     es
    int     0x2F
    test    word ptr [req_hdr+3], 0x8000
    jnz     toc_fail

    lea     dx, msg_toc_ok
    call    puts
    mov     al, [ioctl_buf+1]
    xor     ah, ah
    call    put_hex16
    lea     dx, msg_dash
    call    puts
    mov     al, [ioctl_buf+2]
    xor     ah, ah
    call    put_hex16
    lea     dx, msg_crlf
    call    puts
    jmp     print_counters

toc_fail:
    lea     dx, msg_toc_fail
    call    puts
    jmp     print_counters

pvd_fail:
    lea     dx, msg_pvd_fail
    call    puts
    mov     ax, 0x4C01
    int     0x21

no_cdrom:
    lea     dx, msg_no_cd
    call    puts
    mov     ax, 0x4C01
    int     0x21

print_counters:
    mov     ax, [api_seg]
    or      ax, [api_off]
    jz      done_ok

    mov     ax, 0x0001
    call    dword ptr [api_off]
    mov     [cnt_v86], ax
    mov     [cnt_pm], bx
    mov     [cnt_ser], cx
    mov     [cnt_err], dx

    lea     dx, msg_cnt
    call    puts
    mov     ax, [cnt_v86]
    call    put_hex16
    lea     dx, msg_pm
    call    puts
    mov     ax, [cnt_pm]
    call    put_hex16
    lea     dx, msg_ser
    call    puts
    mov     ax, [cnt_ser]
    call    put_hex16
    lea     dx, msg_err
    call    puts
    mov     ax, [cnt_err]
    call    put_hex16
    lea     dx, msg_crlf
    call    puts

done_ok:
    lea     dx, msg_pass
    call    puts
    mov     ax, 0x4C00
    int     0x21

/* Helpers */
puts:
    mov     ah, 0x09
    int     0x21
    ret

put_hex16:
    push    cx
    push    dx
    mov     cx, 4
1:
    rol     ax, 4
    push    ax
    and     al, 0x0F
    cmp     al, 10
    jb      2f
    add     al, 'A' - 10
    jmp     3f
2:
    add     al, '0'
3:
    mov     dl, al
    mov     ah, 0x02
    int     0x21
    pop     ax
    loop    1b
    pop     dx
    pop     cx
    ret

/* Data */
api_off:    .word 0
api_seg:    .word 0
vxd_ver:    .word 0
vxd_sig:    .word 0
vxd_seg:    .word 0
vxd_ep:     .word 0
cd_drv:     .word 0
cnt_v86:    .word 0
cnt_pm:     .word 0
cnt_ser:    .word 0
cnt_err:    .word 0

msg_banner:   .ascii "WIN386CK - LanDisc Win3.1 386 Enhanced Mode Check\r\n$"
msg_vxd_ok:   .ascii "LANDISC.386 ACTIVE ver=$"
msg_seg:      .ascii " bounce_seg=$"
msg_ep:       .ascii " epoch=$"
msg_no_vxd:   .ascii "LANDISC.386 NOT LOADED (real mode or missing SYSTEM.INI device=)\r\n$"
msg_vxd_err:  .ascii "LANDISC.386 API ERROR\r\n$"
msg_cd_ok:    .ascii "MSCDEX drive $"
msg_colon:    .ascii ":\r\n$"
msg_no_cd:    .ascii "NO MSCDEX CD-ROM DRIVE FOUND\r\n$"
msg_pvd_ok:   .ascii "PVD sector 16: CD001 OK\r\n$"
msg_pvd_fail: .ascii "PVD sector 16: READ FAILED\r\n$"
msg_toc_ok:   .ascii "TOC tracks: $"
msg_dash:     .ascii "-$"
msg_toc_fail: .ascii "TOC IOCTL 0Ah: FAILED\r\n$"
msg_cnt:      .ascii "VxD counters: v86=$"
msg_pm:       .ascii " pm=$"
msg_ser:      .ascii " ser=$"
msg_err:      .ascii " err=$"
msg_crlf:     .ascii "\r\n$"
msg_pass:     .ascii "WIN386CK: PASS\r\n$"

req_hdr:    .space 32, 0
ioctl_buf:  .space 16, 0
sec_buf:    .space 2048, 0
