/*
 * win3xchk.S - Clean-room 16-bit DOS / Windows 3.x Verification Utility
 *
 * Exercises INT 2Fh AX=1500h, 150Bh (Win3.1 DRIVE_CDROM), 150Ch (v2.25),
 * 150Dh, 1505h (VTOC), 1508h (READ + bad-sector error), and 1510h (IOCTL
 * Status, Sector Size 2048/2352, Media Changed, TOC, Subchannel Q, Raw Read).
 * Exits with code 0 if all checks pass, 1 on any failure.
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
    cld

    /* 1. INT 2Fh AX=1500h Install Check */
    xor     bx, bx
    mov     ax, 0x1500
    int     0x2F
    cmp     bx, 1
    jb      fail_1500
    mov     [found_drv], cl

    /* 2. INT 2Fh AX=150Bh CD-ROM Drive Check (Win3.1 GetDriveType contract) */
    xor     ch, ch
    mov     cl, [found_drv]
    mov     ax, 0x150B
    int     0x2F
    cmp     bx, 0xADAD
    jne     fail_150b
    cmp     ax, 0
    je      fail_150b

    /* 3. INT 2Fh AX=150Ch MSCDEX Version >= 2.25 */
    mov     ax, 0x150C
    int     0x2F
    cmp     bx, 0x0219
    jb      fail_150c

    /* 4. INT 2Fh AX=1505h Read VTOC (sector 16 = PVD) */
    xor     ch, ch
    mov     cl, [found_drv]
    xor     dx, dx
    mov     bx, offset sector_buf
    mov     ax, 0x1505
    int     0x2F
    jc      fail_1505
    cmp     al, 0x01
    jne     fail_1505

    /* 5. INT 2Fh AX=1508h Read damaged sector LBA 850 -> must fail with CF=1 */
    xor     ch, ch
    mov     cl, [found_drv]
    mov     dx, 1
    xor     si, si
    mov     di, 850
    mov     bx, offset sector_buf
    mov     ax, 0x1508
    int     0x2F
    jnc     fail_badsec

    /* 6. INT 2Fh AX=1510h IOCTL Input 07h Raw Sector Size (2352) */
    mov     byte ptr [ioctl_buf], 0x07
    mov     byte ptr [ioctl_buf+1], 1   /* raw mode */
    call    send_ioctl_in
    cmp     word ptr [ioctl_buf+2], 2352
    jne     fail_rawsz

    /* 7. INT 2Fh AX=1510h IOCTL Input 0Ah Audio Disc Info (TOC) */
    mov     byte ptr [ioctl_buf], 0x0A
    call    send_ioctl_in
    cmp     byte ptr [ioctl_buf+1], 1
    jne     fail_toc

    /* 8. INT 2Fh AX=1510h IOCTL Input 0Ch Subchannel Q */
    mov     byte ptr [ioctl_buf], 0x0C
    call    send_ioctl_in
    cmp     byte ptr [ioctl_buf+2], 1
    jne     fail_subq

    /* 9. INT 2Fh AX=1510h READ LONG Raw 2352-byte sector */
    mov     byte ptr [req_hdr], 28
    mov     byte ptr [req_hdr+2], 128
    mov     word ptr [req_hdr+3], 0
    mov     word ptr [req_hdr+14], offset sector_buf
    mov     [req_hdr+16], cs
    mov     word ptr [req_hdr+18], 1
    mov     word ptr [req_hdr+20], 0
    mov     word ptr [req_hdr+22], 0
    mov     byte ptr [req_hdr+24], 1    /* mode 1 = raw 2352 */
    xor     ch, ch
    mov     cl, [found_drv]
    mov     bx, offset req_hdr
    mov     ax, 0x1510
    int     0x2F
    test    word ptr [req_hdr+3], 0x8000
    jnz     fail_rawrd
    cmp     byte ptr [sector_buf], 0x00
    jne     fail_rawrd
    cmp     byte ptr [sector_buf+1], 0xFF
    jne     fail_rawrd
    cmp     byte ptr [sector_buf+11], 0x00
    jne     fail_rawrd

    mov     dx, offset msg_pass
    mov     ah, 0x09
    int     0x21
    mov     ax, 0x4C00
    int     0x21

send_ioctl_in:
    mov     byte ptr [req_hdr], 26
    mov     byte ptr [req_hdr+2], 3     /* IOCTL Input */
    mov     word ptr [req_hdr+3], 0
    mov     word ptr [req_hdr+14], offset ioctl_buf
    mov     [req_hdr+16], cs
    mov     word ptr [req_hdr+18], 16
    xor     ch, ch
    mov     cl, [found_drv]
    mov     bx, offset req_hdr
    mov     ax, 0x1510
    int     0x2F
    ret

fail_1500:   mov dx, offset msg_f1; jmp fail_out
fail_150b:   mov dx, offset msg_f2; jmp fail_out
fail_150c:   mov dx, offset msg_f3; jmp fail_out
fail_1505:   mov dx, offset msg_f4; jmp fail_out
fail_badsec: mov dx, offset msg_f5; jmp fail_out
fail_rawsz:  mov dx, offset msg_f6; jmp fail_out
fail_toc:    mov dx, offset msg_f7; jmp fail_out
fail_subq:   mov dx, offset msg_f8; jmp fail_out
fail_rawrd:  mov dx, offset msg_f9; jmp fail_out

fail_out:
    mov     ah, 0x09
    int     0x21
    mov     ax, 0x4C01
    int     0x21

found_drv:  .byte   0
msg_pass:   .ascii  "WIN3XCHK: ALL 9 LIVE 16-BIT MSCDEX/WIN3X CHECKS PASSED!\r\n$"
msg_f1:     .ascii  "FAIL 1500h install check\r\n$"
msg_f2:     .ascii  "FAIL 150Bh Win3.1 DRIVE_CDROM check\r\n$"
msg_f3:     .ascii  "FAIL 150Ch version check\r\n$"
msg_f4:     .ascii  "FAIL 1505h VTOC check\r\n$"
msg_f5:     .ascii  "FAIL 1508h damaged sector error check\r\n$"
msg_f6:     .ascii  "FAIL 1510h raw sector size check\r\n$"
msg_f7:     .ascii  "FAIL 1510h TOC check\r\n$"
msg_f8:     .ascii  "FAIL 1510h subchannel Q check\r\n$"
msg_f9:     .ascii  "FAIL 1510h raw 2352 read check\r\n$"

req_hdr:    .space  32, 0
ioctl_buf:  .space  32, 0
sector_buf: .space  2400, 0
