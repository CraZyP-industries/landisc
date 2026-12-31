/*
 * lancdx.S - Clean-room MIT MSCDEX 2.25 Replacement & Win 3.x CD-ROM TSR
 *
 * Builds on LANDRV.SYS (0xC800 character CD-ROM driver) to provide DOS and
 * Windows 3.1/3.11 with INT 2Fh AX=1500h..1510h without stock MSCDEX.EXE.
 *
 * Assemble with free GNU binutils:
 *   as --32 asm/lancdx.S -o lancdx.o
 *   ld -m elf_i386 --oformat binary -Ttext 0x100 lancdx.o -o LANCDX.COM
 *
 * Usage:
 *   LANCDX [/D:LANDISC1] [/L:D] [/T]
 *
 * License: MIT (CraZyP LanDisc)
 */

    .code16
    .intel_syntax noprefix
    .text
    .globl _start

_start:
    jmp     init_main

/* =========================================================================
 * Resident Data Area
 * ========================================================================= */
old_int2f_off:  .word   0
old_int2f_seg:  .word   0

drv_hdr_off:    .word   0
drv_hdr_seg:    .word   0
drv_strat_off:  .word   0
drv_strat_seg:  .word   0
drv_intr_off:   .word   0
drv_intr_seg:   .word   0

drive_num:      .byte   3               /* 0=A, 1=B, 2=C, 3=D (default D:) */
vd_pref:        .byte   1               /* 1 = Primary Volume Descriptor */
test_mode:      .byte   0               /* 1 = built-in stub device (/T) */
stub_changed:   .byte   0x01            /* 01=unchanged, FF=changed */

target_name:    .ascii  "LANDISC1"      /* 8-byte space-padded device name */

/* Internal MSCDEX READ LONG request header (28 bytes) */
req_hdr:
    .byte   28                          /* +00 length */
    .byte   0                           /* +01 subunit */
    .byte   128                         /* +02 CMD 128 = READ LONG */
    .word   0                           /* +03 status */
    .space  8, 0                        /* +05 reserved */
    .byte   0                           /* +0D addressing mode (0=HSG) */
    .word   0                           /* +0E transfer buffer off */
    .word   0                           /* +10 transfer buffer seg */
    .word   0                           /* +12 number of sectors */
    .long   0                           /* +14 starting sector (LBA) */
    .byte   0                           /* +18 data read mode (0=cooked, 1=raw) */
    .byte   0                           /* +19 interleave size */
    .byte   0                           /* +1A interleave skip */
    .byte   0                           /* +1B pad */

/* =========================================================================
 * Built-in Clean-Room Stub CD-ROM Device (used only with /T self-test mode)
 * Supports IOCTL Input 06h/07h/08h/09h/0Ah/0Bh/0Ch and READ LONG (cooked +
 * raw 2352, with simulated damaged sector at LBA 850 -> ERR_READ_FAULT 0Bh).
 * ========================================================================= */
stub_dev_hdr:
    .long   0xFFFFFFFF                  /* +00 next */
    .word   0xC800                      /* +04 char, IOCTL, open/close */
    .word   stub_strategy               /* +06 strategy */
    .word   stub_interrupt              /* +08 interrupt */
    .ascii  "LANDISC1"                  /* +0A name */
    .word   0                           /* +12 reserved */
    .byte   0                           /* +14 drive letter */
    .byte   1                           /* +15 subunits */

stub_req_off:   .word   0
stub_req_seg:   .word   0

stub_strategy:
    mov     cs:[stub_req_off], bx
    mov     cs:[stub_req_seg], es
    retf

stub_interrupt:
    pushf
    push    ax
    push    bx
    push    cx
    push    dx
    push    si
    push    di
    push    ds
    push    es

    push    cs
    pop     ds
    cld
    les     bx, dword ptr [stub_req_off]
    mov     word ptr es:[bx+3], 0x0100  /* DONE */

    mov     al, es:[bx+2]
    cmp     al, 3                       /* IOCTL Input */
    je      stub_ioctl_in
    cmp     al, 128                     /* READ LONG */
    je      stub_read_long
    jmp     stub_done

stub_ioctl_in:
    les     di, dword ptr es:[bx+14]
    mov     al, es:[di]
    cmp     al, 0x06                    /* Device Status */
    je      stub_io_status
    cmp     al, 0x07                    /* Sector Size */
    je      stub_io_secsize
    cmp     al, 0x08                    /* Volume Size */
    je      stub_io_volsize
    cmp     al, 0x09                    /* Media Changed */
    je      stub_io_mediachg
    cmp     al, 0x0A                    /* Audio Disc Info (TOC header) */
    je      stub_io_toc
    cmp     al, 0x0B                    /* Audio Track Info */
    je      stub_io_track
    cmp     al, 0x0C                    /* Audio Q-Channel (Subchannel) */
    je      stub_io_subq
    jmp     stub_err_unk

stub_io_status:
    mov     word ptr es:[di+1], 0x0002  /* door closed, unlocked, disc present */
    mov     word ptr es:[di+3], 0x0000
    jmp     stub_done

stub_io_secsize:
    cmp     byte ptr es:[di+1], 0       /* cooked */
    je      stub_ss_2048
    cmp     byte ptr es:[di+1], 1       /* raw */
    je      stub_ss_2352
    jmp     stub_err_unk
stub_ss_2048:
    mov     word ptr es:[di+2], 2048
    jmp     stub_done
stub_ss_2352:
    mov     word ptr es:[di+2], 2352
    jmp     stub_done

stub_io_volsize:
    mov     word ptr es:[di+1], 1024    /* 1024 sectors */
    mov     word ptr es:[di+3], 0
    jmp     stub_done

stub_io_mediachg:
    mov     al, [stub_changed]
    mov     es:[di+1], al
    mov     byte ptr [stub_changed], 0x01
    jmp     stub_done

stub_io_toc:
    mov     byte ptr es:[di+1], 1       /* lowest track = 1 */
    mov     byte ptr es:[di+2], 1       /* highest track = 1 */
    mov     word ptr es:[di+3], 0x0200  /* lead-out MSF */
    mov     word ptr es:[di+5], 0x0010
    jmp     stub_done

stub_io_track:
    mov     word ptr es:[di+2], 0x0200  /* track 1 start MSF 00:02:00 */
    mov     word ptr es:[di+4], 0x0000
    mov     byte ptr es:[di+6], 0x41    /* data track control/ADR */
    jmp     stub_done

stub_io_subq:
    mov     byte ptr es:[di+1], 0x41    /* control/ADR */
    mov     byte ptr es:[di+2], 0x01    /* track 1 */
    mov     byte ptr es:[di+3], 0x01    /* index 1 */
    mov     byte ptr es:[di+4], 0x00    /* min */
    mov     byte ptr es:[di+5], 0x02    /* sec */
    mov     byte ptr es:[di+6], 0x00    /* frame */
    mov     byte ptr es:[di+7], 0x00
    mov     byte ptr es:[di+8], 0x00    /* amin */
    mov     byte ptr es:[di+9], 0x02    /* asec */
    mov     byte ptr es:[di+10], 0x00   /* aframe */
    jmp     stub_done

stub_read_long:
    /* Simulate damaged bad-EDC sector at LBA 850 -> ERR_READ_FAULT (0Bh) */
    cmp     word ptr es:[bx+20], 850
    jne     stub_rl_ok
    cmp     word ptr es:[bx+22], 0
    jne     stub_rl_ok
    mov     word ptr es:[bx+3], 0x810B  /* ERROR | DONE | ERR_READ_FAULT */
    jmp     stub_done

stub_rl_ok:
    mov     al, es:[bx+24]              /* read mode: 0=cooked 2048, 1=raw 2352 */
    mov     cx, 2048
    cmp     al, 1
    jne     stub_rl_fill
    mov     cx, 2352
stub_rl_fill:
    les     di, dword ptr es:[bx+14]
    cmp     al, 1
    je      stub_rl_raw
    /* Cooked: if LBA 16, write minimal ISO 9660 PVD header "01 CD001 01" */
    push    ax
    xor     al, al
    rep     stosb
    pop     ax
    les     bx, dword ptr [stub_req_off]
    cmp     word ptr es:[bx+20], 16
    jne     stub_done
    les     di, dword ptr es:[bx+14]
    mov     byte ptr es:[di], 0x01
    mov     byte ptr es:[di+1], 'C'
    mov     byte ptr es:[di+2], 'D'
    mov     byte ptr es:[di+3], '0'
    mov     byte ptr es:[di+4], '0'
    mov     byte ptr es:[di+5], '1'
    mov     byte ptr es:[di+6], 0x01
    jmp     stub_done

stub_rl_raw:
    /* Raw 2352-byte sector: 12-byte sync (00 FF*10 00) + 0x5A body */
    mov     byte ptr es:[di], 0x00
    inc     di
    push    cx
    mov     cx, 10
    mov     al, 0xFF
    rep     stosb
    mov     byte ptr es:[di], 0x00
    inc     di
    pop     cx
    sub     cx, 12
    mov     al, 0x5A
    rep     stosb
    jmp     stub_done

stub_err_unk:
    les     bx, dword ptr [stub_req_off]
    mov     word ptr es:[bx+3], 0x8103  /* ERROR | DONE | UNKNOWN CMD */

stub_done:
    pop     es
    pop     ds
    pop     di
    pop     si
    pop     dx
    pop     cx
    pop     bx
    pop     ax
    popf
    retf

/* =========================================================================
 * Helper: Call bound CD-ROM device driver with ES:BX = request header
 * ========================================================================= */
call_cd_driver:
    call    dword ptr cs:[drv_strat_off]
    call    dword ptr cs:[drv_intr_off]
    ret

/* =========================================================================
 * INT 2Fh Multiplex Handler (MSCDEX 2.25 AX=1500h..1510h)
 * ========================================================================= */
int2f_handler:
    cmp     ah, 0x15
    je      mscdex_dispatch
chain_int2f:
    jmp     dword ptr cs:[old_int2f_off]

mscdex_dispatch:
    cmp     al, 0x00
    je      fn_1500_install
    cmp     al, 0x01
    je      fn_1501_devlist
    cmp     al, 0x05
    je      fn_1505_vtoc
    cmp     al, 0x08
    je      fn_1508_absread
    cmp     al, 0x09
    je      fn_1509_abswrite
    cmp     al, 0x0B
    je      fn_150b_drivechk
    cmp     al, 0x0C
    je      fn_150c_version
    cmp     al, 0x0D
    je      fn_150d_letters
    cmp     al, 0x0E
    je      fn_150e_vdpref
    cmp     al, 0x10
    je      fn_1510_drvreq
    jmp     chain_int2f

/* 1500h: Installation check -> BX = drive count (1), CX = first drive */
fn_1500_install:
    mov     bx, 1
    xor     ch, ch
    mov     cl, cs:[drive_num]
    iret

/* 1501h: Get drive device list -> ES:BX receives 5-byte entry (subunit, off, seg) */
fn_1501_devlist:
    push    ax
    mov     byte ptr es:[bx], 0
    mov     ax, cs:[drv_hdr_off]
    mov     es:[bx+1], ax
    mov     ax, cs:[drv_hdr_seg]
    mov     es:[bx+3], ax
    pop     ax
    iret

/* 1505h: Read VTOC -> CX=drive, DX=sector index (0=>LBA 16), ES:BX=2048B buf */
fn_1505_vtoc:
    cmp     cl, cs:[drive_num]
    jne     fn_err_invdrv
    push    ds
    push    si
    push    di
    push    cs
    pop     ds
    mov     [req_hdr+14], bx
    mov     [req_hdr+16], es
    mov     word ptr [req_hdr+18], 1    /* 1 sector */
    mov     ax, dx
    add     ax, 16
    mov     [req_hdr+20], ax
    mov     word ptr [req_hdr+22], 0
    mov     byte ptr [req_hdr+24], 0    /* cooked 2048 */
    push    es
    push    bx
    push    cs
    pop     es
    mov     bx, offset req_hdr
    call    call_cd_driver
    mov     ax, [req_hdr+3]
    pop     bx
    pop     es
    pop     di
    pop     si
    pop     ds
    test    ax, 0x8000
    jnz     fn_err_io
    mov     al, es:[bx]                 /* PVD type: 01h=standard, FFh=terminator */
    xor     ah, ah
    jmp     ret_ok

/* 1508h: Absolute Disk Read -> CX=drive, DX=count, SI:DI=start LBA, ES:BX=buf */
fn_1508_absread:
    cmp     cl, cs:[drive_num]
    jne     fn_err_invdrv
    push    ds
    push    cs
    pop     ds
    mov     [req_hdr+14], bx
    mov     [req_hdr+16], es
    mov     [req_hdr+18], dx
    mov     [req_hdr+20], di
    mov     [req_hdr+22], si
    mov     byte ptr [req_hdr+24], 0    /* cooked 2048 */
    push    es
    push    bx
    push    cs
    pop     es
    mov     bx, offset req_hdr
    call    call_cd_driver
    mov     ax, [req_hdr+3]
    pop     bx
    pop     es
    pop     ds
    test    ax, 0x8000
    jnz     fn_err_io
    jmp     ret_ok

/* 1509h: Absolute Disk Write -> read-only CD-ROM returns error */
fn_1509_abswrite:
    mov     ax, 0x0013                  /* write-protected */
    jmp     ret_err

/* 150Bh: CD-ROM Drive Check -> CX=drive -> BX=0xADAD, AX=1 if CD-ROM else 0 */
fn_150b_drivechk:
    mov     bx, 0xADAD
    xor     ax, ax
    cmp     cl, cs:[drive_num]
    jne     1f
    inc     ax
1:
    iret

/* 150Ch: MSCDEX Version -> BH=2, BL=25 (v2.25) */
fn_150c_version:
    mov     bx, 0x0219
    iret

/* 150Dh: Get CD-ROM Drive Letters -> ES:[BX] = drive_num */
fn_150d_letters:
    push    ax
    mov     al, cs:[drive_num]
    mov     es:[bx], al
    pop     ax
    iret

/* 150Eh: Get/Set Volume Descriptor Preference */
fn_150e_vdpref:
    cmp     cl, cs:[drive_num]
    jne     fn_err_invdrv
    cmp     bx, 0
    jne     1f
    mov     dh, cs:[vd_pref]
    xor     dl, dl
    jmp     ret_ok
1:
    mov     cs:[vd_pref], dh
    jmp     ret_ok

/* 1510h: Send Device Driver Request -> CX=drive, ES:BX=request header */
fn_1510_drvreq:
    cmp     cl, cs:[drive_num]
    jne     fn_err_invdrv
    call    call_cd_driver
    jmp     ret_ok

fn_err_invdrv:
    mov     ax, 0x000F                  /* invalid drive */
    jmp     ret_err

fn_err_io:
    and     ax, 0x00FF
    jmp     ret_err

/* Set/clear CF in caller's stacked FLAGS before IRET */
ret_ok:
    push    bp
    mov     bp, sp
    and     word ptr [bp+6], 0xFFFE     /* clear CF */
    pop     bp
    iret

ret_err:
    push    bp
    mov     bp, sp
    or      word ptr [bp+6], 0x0001     /* set CF */
    pop     bp
    iret

resident_end:

/* =========================================================================
 * Transient Initialization Code (discarded after TSR install)
 * ========================================================================= */
msg_banner:     .ascii  "CraZyP LanDisc LANCDX 1.0 (MSCDEX 2.25 / Win 3.x CD-ROM layer)\r\n$"
msg_loaded:     .ascii  "Installed on drive "
msg_drv_char:   .ascii  "D: (INT 2Fh AX=15xxh active).\r\n$"
msg_notfound:   .ascii  "Error: CD-ROM driver not found (load LANDRV.SYS first, or use /T).\r\n$"
msg_already:    .ascii  "LANCDX or MSCDEX is already installed.\r\n$"

init_main:
    push    cs
    pop     ds
    push    cs
    pop     es
    cld

    mov     dx, offset msg_banner
    mov     ah, 0x09
    int     0x21

    /* Parse command tail at PSP 0081h */
    mov     si, 0x0081
    xor     cx, cx
    mov     cl, ds:[0x0080]
    jcxz    parse_done
parse_loop:
    lodsb
    cmp     al, '/'
    jne     parse_next
    dec     cx
    jz      parse_done
    lodsb
    and     al, 0xDF                    /* uppercase */
    cmp     al, 'T'
    je      opt_test
    cmp     al, 'L'
    je      opt_letter
    cmp     al, 'D'
    je      opt_devname
    jmp     parse_next

opt_test:
    mov     byte ptr [test_mode], 1
    jmp     parse_next

opt_letter:
    cmp     cx, 2
    jb      parse_done
    lodsb                               /* ':' */
    dec     cx
    lodsb                               /* drive letter */
    and     al, 0xDF
    sub     al, 'A'
    cmp     al, 25
    ja      parse_next
    mov     [drive_num], al
    jmp     parse_next

opt_devname:
    cmp     cx, 2
    jb      parse_done
    lodsb                               /* ':' */
    dec     cx
    push    di
    mov     di, offset target_name
    push    cx
    mov     cx, 8
    mov     al, ' '
    rep     stosb
    pop     cx
    mov     di, offset target_name
    mov     bx, 8
dev_cp:
    jcxz    dev_cp_done
    lodsb
    cmp     al, ' '
    jbe     dev_cp_back
    cmp     al, '/'
    je      dev_cp_back
    /* Uppercase letters only. Masking with 0xDF would turn '1' into 0x11. */
    cmp     al, 'a'
    jb      dev_store
    cmp     al, 'z'
    ja      dev_store
    and     al, 0xDF
dev_store:
    stosb
    dec     cx
    dec     bx
    jnz     dev_cp
    jmp     dev_cp_done
dev_cp_back:
    dec     si
dev_cp_done:
    pop     di
    jmp     parse_next

parse_next:
    jcxz    parse_done
    dec     cx
    jnz     parse_loop
parse_done:

    /* Bind to built-in stub device (/T) or search DOS driver chain */
    cmp     byte ptr [test_mode], 1
    je      bind_stub

    /* Walk DOS List of Lists (INT 21h AH=52h -> ES:BX+22h = NUL device header) */
    mov     ah, 0x52
    int     0x21
    add     bx, 0x22
walk_drv:
    cmp     bx, 0xFFFF
    je      drv_not_found
    /* Compare 8-byte device name at ES:[BX+10] with DS:[target_name] */
    push    si
    push    di
    push    cx
    mov     si, offset target_name
    mov     di, bx
    add     di, 10
    mov     cx, 8
    repe    cmpsb
    pop     cx
    pop     di
    pop     si
    je      drv_found
    les     bx, dword ptr es:[bx]
    jmp     walk_drv

drv_found:
    mov     [drv_hdr_off], bx
    mov     [drv_hdr_seg], es
    mov     ax, es:[bx+6]
    mov     [drv_strat_off], ax
    mov     [drv_strat_seg], es
    mov     ax, es:[bx+8]
    mov     [drv_intr_off], ax
    mov     [drv_intr_seg], es
    jmp     install_tsr

bind_stub:
    mov     word ptr [drv_hdr_off], offset stub_dev_hdr
    mov     [drv_hdr_seg], cs
    mov     word ptr [drv_strat_off], offset stub_strategy
    mov     [drv_strat_seg], cs
    mov     word ptr [drv_intr_off], offset stub_interrupt
    mov     [drv_intr_seg], cs

install_tsr:
    /* Save old INT 2Fh vector */
    mov     ax, 0x352F
    int     0x21
    mov     [old_int2f_off], bx
    mov     [old_int2f_seg], es

    /* Install our INT 2Fh handler */
    mov     dx, offset int2f_handler
    mov     ax, 0x252F
    int     0x21

    /* Print installed drive letter */
    mov     al, [drive_num]
    add     al, 'A'
    mov     [msg_drv_char], al
    mov     dx, offset msg_loaded
    mov     ah, 0x09
    int     0x21

    /* Terminate and Stay Resident */
    mov     dx, offset resident_end
    add     dx, 15
    mov     cl, 4
    shr     dx, cl
    mov     ax, 0x3100
    int     0x21

drv_not_found:
    mov     dx, offset msg_notfound
    mov     ah, 0x09
    int     0x21
    mov     ax, 0x4C01
    int     0x21
