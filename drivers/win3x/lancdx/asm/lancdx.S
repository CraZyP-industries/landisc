/*
 * lancdx.S - Clean-room MIT MSCDEX 2.25 Replacement & DOS/Win 3.x CD-ROM TSR
 *
 * Builds on LANDRV.SYS (0xC800 character CD-ROM driver) to provide DOS and
 * Windows 3.1/3.11 (including 386 Enhanced Mode with LANDISC.386) with:
 *   1. Full DOS Network Redirector (INT 2Fh AX=11xxh) + CDS drive registration
 *      + ISO 9660 filesystem reader + live media-change detection (hot-swap)
 *   2. MSCDEX 2.25 API (INT 2Fh AX=1500h..1510h)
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

sda_off:        .word   0
sda_seg:        .word   0
cds_off:        .word   0
cds_seg:        .word   0

drive_num:      .byte   3               /* 0=A, 1=B, 2=C, 3=D (default D:) */
vd_pref:        .byte   1               /* 1 = Primary Volume Descriptor */
test_mode:      .byte   0               /* 1 = built-in stub device (/T) */
stub_changed:   .byte   0x01            /* 01=unchanged, FF=changed */

target_name:    .ascii  "LANDISC1"      /* 8-byte space-padded device name */

/* Cached ISO 9660 Primary Volume Descriptor metadata */
pvd_valid:      .byte   0
root_lba:       .long   0
root_size:      .long   0
vol_blocks:     .long   0
vol_label:      .ascii  "CDROM      "   /* 11-byte uppercase space-padded */

/* Sector cache (1 cooked 2048-byte sector) */
cached_lba:     .long   0xFFFFFFFF

/* Scratch state for path resolution / directory scanning */
cur_dir_lba:    .long   0
cur_dir_size:   .long   0
cur_dir_off:    .long   0
found_lba:      .long   0
found_size:     .long   0
found_time:     .word   0
found_date:     .word   0
found_attr:     .byte   0
found_is_root:  .byte   0
found_fcb:      .space  11, 0x20
want_fcb:       .space  11, 0x20
tmp_fcb:        .space  11, 0x20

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

/* Internal IOCTL Input request header (26 bytes) + 2-byte media-change buf */
ioctl_hdr:
    .byte   26                          /* +00 length */
    .byte   0                           /* +01 subunit */
    .byte   3                           /* +02 CMD 3 = IOCTL Input */
    .word   0                           /* +03 status */
    .space  8, 0                        /* +05 reserved */
    .byte   0                           /* +0D media descriptor */
    .word   0                           /* +0E transfer buffer off */
    .word   0                           /* +10 transfer buffer seg */
    .word   2                           /* +12 byte count */
    .word   0                           /* +14 start sector */
    .long   0                           /* +16 vol id */
ioctl_mchg_buf:
    .byte   0x09                        /* IOCTL 09h = Media Changed */
    .byte   0x00                        /* returned byte: 01=same, FF=changed */

/* 2048-byte cooked sector buffer */
sec_buf:
    .space  2048, 0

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
    mov     byte ptr es:[di+4], 0x00
    mov     byte ptr es:[di+5], 0x00
    mov     byte ptr es:[di+6], 0x00
    mov     byte ptr es:[di+7], 0x00
    mov     byte ptr es:[di+8], 0x00
    mov     byte ptr es:[di+9], 0x02
    mov     byte ptr es:[di+10], 0x00
    jmp     stub_done

stub_read_long:
    mov     ax, es:[bx+20]              /* LBA low */
    mov     dx, es:[bx+22]              /* LBA high */
    cmp     dx, 0
    jne     stub_err_read
    cmp     ax, 850                     /* Simulated damaged sector at LBA 850 */
    je      stub_err_read
    mov     cl, es:[bx+24]              /* read mode: 0=cooked, 1=raw */
    les     di, dword ptr es:[bx+14]    /* transfer buffer */
    cmp     cl, 1
    je      stub_fill_raw

    /* Cooked 2048-byte fill */
    mov     cx, 1024
    push    di
    xor     ax, ax
    rep     stosw
    pop     di
    /* If LBA == 16, synthesize a minimal ISO 9660 PVD */
    les     bx, dword ptr [stub_req_off]
    cmp     word ptr es:[bx+20], 16
    jne     stub_done
    les     di, dword ptr es:[bx+14]
    mov     byte ptr es:[di], 1
    mov     byte ptr es:[di+1], 'C'
    mov     byte ptr es:[di+2], 'D'
    mov     byte ptr es:[di+3], '0'
    mov     byte ptr es:[di+4], '0'
    mov     byte ptr es:[di+5], '1'
    mov     byte ptr es:[di+6], 1
    mov     word ptr es:[di+80], 1024   /* volume space size */
    mov     word ptr es:[di+156+2], 18  /* root dir LBA */
    mov     word ptr es:[di+156+10], 2048
    jmp     stub_done

stub_fill_raw:
    /* Raw 2352-byte MODE1 sync + header + zeroed user data */
    mov     byte ptr es:[di+0], 0x00
    mov     cx, 10
    mov     al, 0xFF
    push    di
    inc     di
    rep     stosb
    mov     byte ptr es:[di], 0x00
    pop     di
    mov     byte ptr es:[di+15], 0x01   /* MODE 1 */
    mov     cx, (2352 - 16) / 2
    add     di, 16
    xor     ax, ax
    rep     stosw
    jmp     stub_done

stub_err_read:
    les     bx, dword ptr [stub_req_off]
    mov     word ptr es:[bx+3], 0x810B  /* ERROR | DONE | ERR_READ_FAULT */
    jmp     stub_done

stub_err_unk:
    les     bx, dword ptr [stub_req_off]
    mov     word ptr es:[bx+3], 0x8103  /* ERROR | DONE | ERR_UNKNOWN_CMD */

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
 * ISO 9660 & Media-Change Helpers (DS = CS on entry)
 * ========================================================================= */

/* read_sector_cached: DX:AX = 32-bit LBA -> loads into cs:sec_buf.
 * Returns CF=0 on success, CF=1 (AX = DOS error) on failure. */
read_sector_cached:
    cmp     ax, [cached_lba]
    jne     1f
    cmp     dx, [cached_lba+2]
    jne     1f
    clc
    ret
1:
    push    bx
    push    es
    mov     byte ptr [req_hdr], 28
    mov     byte ptr [req_hdr+1], 0
    mov     byte ptr [req_hdr+2], 128   /* READ LONG */
    mov     word ptr [req_hdr+3], 0
    mov     byte ptr [req_hdr+13], 0    /* HSG */
    mov     word ptr [req_hdr+14], offset sec_buf
    mov     [req_hdr+16], cs
    mov     word ptr [req_hdr+18], 1    /* 1 sector */
    mov     [req_hdr+20], ax
    mov     [req_hdr+22], dx
    mov     byte ptr [req_hdr+24], 0    /* cooked 2048 */
    push    cs
    pop     es
    mov     bx, offset req_hdr
    call    call_cd_driver
    pop     es
    pop     bx
    test    word ptr [req_hdr+3], 0x8000
    jnz     2f
    mov     [cached_lba], ax
    mov     [cached_lba+2], dx
    clc
    ret
2:
    mov     word ptr [cached_lba], 0xFFFF
    mov     word ptr [cached_lba+2], 0xFFFF
    mov     ax, 0x0015                  /* drive not ready / read fault */
    stc
    ret

/* ensure_pvd: polls IOCTL 09h (Media Changed); if changed or uncached,
 * reloads PVD at LBA 16 and updates root_lba, root_size, vol_blocks, vol_label.
 * Returns CF=0 on success, CF=1 (AX=DOS error) on failure. */
ensure_pvd:
    push    bx
    push    cx
    push    dx
    push    si
    push    di
    push    es

    /* Poll IOCTL 09h Media Changed */
    mov     byte ptr [ioctl_mchg_buf], 0x09
    mov     byte ptr [ioctl_mchg_buf+1], 0x00
    mov     word ptr [ioctl_hdr+3], 0
    mov     word ptr [ioctl_hdr+14], offset ioctl_mchg_buf
    mov     [ioctl_hdr+16], cs
    mov     word ptr [ioctl_hdr+18], 2
    push    cs
    pop     es
    mov     bx, offset ioctl_hdr
    call    call_cd_driver
    test    word ptr [ioctl_hdr+3], 0x8000
    jnz     pvd_invalidate
    cmp     byte ptr [ioctl_mchg_buf+1], 0x01
    je      pvd_check_valid

pvd_invalidate:
    mov     byte ptr [pvd_valid], 0
    mov     word ptr [cached_lba], 0xFFFF
    mov     word ptr [cached_lba+2], 0xFFFF

pvd_check_valid:
    cmp     byte ptr [pvd_valid], 1
    je      pvd_ok

    /* Read PVD at LBA 16 */
    mov     ax, 16
    xor     dx, dx
    call    read_sector_cached
    jc      pvd_fail

    /* Verify PVD type 0x01 and "CD001" */
    cmp     byte ptr [sec_buf], 0x01
    jne     pvd_bad
    cmp     byte ptr [sec_buf+1], 'C'
    jne     pvd_bad
    cmp     byte ptr [sec_buf+2], 'D'
    jne     pvd_bad
    cmp     byte ptr [sec_buf+3], '0'
    jne     pvd_bad
    cmp     byte ptr [sec_buf+4], '0'
    jne     pvd_bad
    cmp     byte ptr [sec_buf+5], '1'
    jne     pvd_bad

    /* Volume Space Size (little-endian dword at PVD+80) */
    mov     ax, [sec_buf+80]
    mov     [vol_blocks], ax
    mov     ax, [sec_buf+82]
    mov     [vol_blocks+2], ax

    /* Root directory record at PVD+156: LBA at +2, Size at +10 */
    mov     ax, [sec_buf+156+2]
    mov     [root_lba], ax
    mov     ax, [sec_buf+156+4]
    mov     [root_lba+2], ax
    mov     ax, [sec_buf+156+10]
    mov     [root_size], ax
    mov     ax, [sec_buf+156+12]
    mov     [root_size+2], ax

    /* Copy 11-byte Volume Identifier from PVD+40 */
    mov     si, offset sec_buf + 40
    mov     di, offset vol_label
    push    cs
    pop     es
    mov     cx, 11
    rep     movsb

    mov     byte ptr [pvd_valid], 1

pvd_ok:
    pop     es
    pop     di
    pop     si
    pop     dx
    pop     cx
    pop     bx
    clc
    ret

pvd_bad:
    mov     ax, 0x0015                  /* not ready / bad media */
pvd_fail:
    pop     es
    pop     di
    pop     si
    pop     dx
    pop     cx
    pop     bx
    stc
    ret

/* iso_name_to_fcb: DS:SI = ISO 9660 file identifier, CL = length,
 * ES:DI = 11-byte FCB output buffer. Handles '.', '..', ';1', uppercase. */
iso_name_to_fcb:
    push    ax
    push    bx
    push    cx
    push    si
    push    di

    /* Fill 11 spaces */
    push    di
    mov     ax, 0x2020
    mov     bx, 5
1:
    stosw
    dec     bx
    jnz     1b
    stosb
    pop     di

    xor     ch, ch
    jcxz    inf_done

    /* Special ISO '.' (0x00) and '..' (0x01) */
    cmp     cx, 1
    jne     inf_normal
    mov     al, [si]
    cmp     al, 0x00
    jne     2f
    mov     byte ptr es:[di], '.'
    jmp     inf_done
2:
    cmp     al, 0x01
    jne     inf_normal
    mov     word ptr es:[di], 0x2E2E    /* ".." */
    jmp     inf_done

inf_normal:
    /* Copy up to 8 base name chars until '.', ';', or end */
    mov     bx, 0
inf_base:
    jcxz    inf_done
    lodsb
    dec     cx
    cmp     al, ';'
    je      inf_done
    cmp     al, '.'
    je      inf_ext_start
    cmp     bx, 8
    jae     inf_base
    cmp     al, 'a'
    jb      3f
    cmp     al, 'z'
    ja      3f
    and     al, 0xDF
3:
    mov     es:[di+bx], al
    inc     bx
    jmp     inf_base

inf_ext_start:
    mov     bx, 8
inf_ext:
    jcxz    inf_done
    lodsb
    dec     cx
    cmp     al, ';'
    je      inf_done
    cmp     bx, 11
    jae     inf_ext
    cmp     al, 'a'
    jb      4f
    cmp     al, 'z'
    ja      4f
    and     al, 0xDF
4:
    mov     es:[di+bx], al
    inc     bx
    jmp     inf_ext

inf_done:
    pop     di
    pop     si
    pop     cx
    pop     bx
    pop     ax
    ret

/* component_to_fcb: ES:SI = path component (terminated by 0 or 0x5C),
 * writes 11-byte uppercase space-padded FCB (expanding '*' to '?') to CS:DI.
 * Updates SI to point to the terminator (0 or 0x5C). */
component_to_fcb:
    push    ax
    push    bx
    push    cx
    push    di

    /* Pre-fill 11 spaces */
    push    di
    mov     cx, 11
1:
    mov     byte ptr cs:[di], ' '
    inc     di
    loop    1b
    pop     di

    mov     bx, 0                       /* 0..7 = base */
ctf_base:
    mov     al, es:[si]
    cmp     al, 0
    je      ctf_done
    cmp     al, 0x5C
    je      ctf_done
    inc     si
    cmp     al, '.'
    je      ctf_dot
    cmp     al, '*'
    je      ctf_star_base
    cmp     bx, 8
    jae     ctf_base
    cmp     al, 'a'
    jb      2f
    cmp     al, 'z'
    ja      2f
    and     al, 0xDF
2:
    mov     cs:[di+bx], al
    inc     bx
    jmp     ctf_base

ctf_star_base:
    cmp     bx, 8
    jae     ctf_base
    mov     byte ptr cs:[di+bx], '?'
    inc     bx
    jmp     ctf_star_base

ctf_dot:
    /* Handle "." and ".." */
    cmp     bx, 0
    jne     ctf_ext_init
    mov     byte ptr cs:[di], '.'
    mov     al, es:[si]
    cmp     al, '.'
    jne     ctf_done
    mov     byte ptr cs:[di+1], '.'
    inc     si
    jmp     ctf_done

ctf_ext_init:
    mov     bx, 8
ctf_ext:
    mov     al, es:[si]
    cmp     al, 0
    je      ctf_done
    cmp     al, 0x5C
    je      ctf_done
    inc     si
    cmp     al, '*'
    je      ctf_star_ext
    cmp     bx, 11
    jae     ctf_ext
    cmp     al, 'a'
    jb      3f
    cmp     al, 'z'
    ja      3f
    and     al, 0xDF
3:
    mov     cs:[di+bx], al
    inc     bx
    jmp     ctf_ext

ctf_star_ext:
    cmp     bx, 11
    jae     ctf_ext
    mov     byte ptr cs:[di+bx], '?'
    inc     bx
    jmp     ctf_star_ext

ctf_done:
    pop     di
    pop     cx
    pop     bx
    pop     ax
    ret

/* fcb_match: compares CS:SI (pattern, '?' matches any) against CS:DI (candidate)
 * Returns ZF=1 if match, ZF=0 if mismatch. */
fcb_match:
    push    ax
    push    cx
    push    si
    push    di
    mov     cx, 11
1:
    mov     al, cs:[si]
    cmp     al, '?'
    je      2f
    cmp     al, cs:[di]
    jne     3f
2:
    inc     si
    inc     di
    loop    1b
    xor     ax, ax                      /* ZF=1 */
    jmp     4f
3:
    or      al, 1                       /* ZF=0 */
4:
    pop     di
    pop     si
    pop     cx
    pop     ax
    ret

/* decode_iso_rec: CS:BX points to an ISO 9660 directory record inside sec_buf.
 * Fills found_lba, found_size, found_time, found_date, found_attr, found_fcb. */
decode_iso_rec:
    push    ax
    push    cx
    push    dx
    push    si
    push    di
    push    es

    mov     ax, [bx+2]
    mov     [found_lba], ax
    mov     ax, [bx+4]
    mov     [found_lba+2], ax

    mov     ax, [bx+10]
    mov     [found_size], ax
    mov     ax, [bx+12]
    mov     [found_size+2], ax

    /* DOS attributes from ISO flags at [bx+25] */
    mov     al, 0x01                    /* Read-Only */
    test    byte ptr [bx+25], 0x02      /* Directory? */
    jz      1f
    mov     al, 0x10                    /* Directory */
1:
    test    byte ptr [bx+25], 0x01      /* Hidden? */
    jz      2f
    or      al, 0x02
2:
    mov     [found_attr], al

    /* DOS date: ((year-80)<<9) | (month<<5) | day */
    xor     ax, ax
    mov     al, [bx+18]
    cmp     al, 80
    jae     3f
    mov     al, 80
3:
    sub     al, 80
    mov     cl, 9
    shl     ax, cl
    xor     dx, dx
    mov     dl, [bx+19]                 /* month */
    mov     cl, 5
    shl     dx, cl
    or      ax, dx
    xor     dx, dx
    mov     dl, [bx+20]                 /* day */
    or      ax, dx
    mov     [found_date], ax

    /* DOS time: (hour<<11) | (min<<5) | (sec>>1) */
    xor     ax, ax
    mov     al, [bx+21]                 /* hour */
    mov     cl, 11
    shl     ax, cl
    xor     dx, dx
    mov     dl, [bx+22]                 /* min */
    mov     cl, 5
    shl     dx, cl
    or      ax, dx
    xor     dx, dx
    mov     dl, [bx+23]                 /* sec */
    shr     dl, 1
    or      ax, dx
    mov     [found_time], ax

    /* Convert filename at [bx+33], len [bx+32] to found_fcb */
    mov     cl, [bx+32]
    lea     si, [bx+33]
    push    cs
    pop     es
    mov     di, offset found_fcb
    call    iso_name_to_fcb

    pop     es
    pop     di
    pop     si
    pop     dx
    pop     cx
    pop     ax
    ret

/* next_dir_entry: reads next ISO 9660 dir entry from (cur_dir_lba, cur_dir_size, cur_dir_off).
 * Advances cur_dir_off past the record. Decodes into found_*.
 * Returns CF=0 if entry found, CF=1 (AX=0x12 no more files or I/O error) at end. */
next_dir_entry:
    push    bx
    push    cx
    push    dx

nde_loop:
    /* Compare cur_dir_off >= cur_dir_size */
    mov     ax, [cur_dir_off+2]
    cmp     ax, [cur_dir_size+2]
    ja      nde_eof
    jb      nde_read
    mov     ax, [cur_dir_off]
    cmp     ax, [cur_dir_size]
    jae     nde_eof

nde_read:
    /* Compute sector index = cur_dir_off >> 11, sector offset = cur_dir_off & 0x7FF */
    mov     ax, [cur_dir_off]
    mov     dx, [cur_dir_off+2]
    mov     cx, 11
1:
    shr     dx, 1
    rcr     ax, 1
    loop    1b
    add     ax, [cur_dir_lba]
    adc     dx, [cur_dir_lba+2]
    call    read_sector_cached
    jc      nde_err

    mov     bx, [cur_dir_off]
    and     bx, 0x07FF
    add     bx, offset sec_buf

    /* rec_len == 0 means padding to end of current 2048-byte sector */
    xor     ax, ax
    mov     al, [bx]
    test    al, al
    jnz     nde_have_rec

    /* Advance cur_dir_off to next 2048-byte boundary */
    mov     ax, [cur_dir_off]
    and     ax, 0xF800
    add     ax, 2048
    mov     [cur_dir_off], ax
    adc     word ptr [cur_dir_off+2], 0
    jmp     nde_loop

nde_have_rec:
    add     [cur_dir_off], ax
    adc     word ptr [cur_dir_off+2], 0
    call    decode_iso_rec
    clc
    pop     dx
    pop     cx
    pop     bx
    ret

nde_eof:
    mov     ax, 0x0012                  /* no more files */
nde_err:
    stc
    pop     dx
    pop     cx
    pop     bx
    ret

/* find_in_cur_dir: searches cur_dir_lba/cur_dir_size from offset 0 for exact FCB in want_fcb.
 * Returns CF=0 if found (decoded in found_*), CF=1 (AX=2) if not found. */
find_in_cur_dir:
    push    si
    push    di
    mov     word ptr [cur_dir_off], 0
    mov     word ptr [cur_dir_off+2], 0
ficd_loop:
    call    next_dir_entry
    jc      ficd_notfound
    mov     si, offset want_fcb
    mov     di, offset found_fcb
    call    fcb_match
    jne     ficd_loop
    pop     di
    pop     si
    clc
    ret
ficd_notfound:
    mov     ax, 0x0002                  /* file not found */
    pop     di
    pop     si
    stc
    ret

/* resolve_path: resolves canonical path in SDA+0x9E (e.g. "E:\SUBDIR\MULTI.TXT").
 * Sets found_is_root=1 if path is "E:\", otherwise decodes final entry into found_*.
 * Returns CF=0 on success, CF=1 (AX=2 or 3) on failure. */
resolve_path:
    push    bx
    push    si
    push    di
    push    es

    call    ensure_pvd
    jc      rp_fail

    /* Start at root directory */
    mov     ax, [root_lba]
    mov     [cur_dir_lba], ax
    mov     ax, [root_lba+2]
    mov     [cur_dir_lba+2], ax
    mov     ax, [root_size]
    mov     [cur_dir_size], ax
    mov     ax, [root_size+2]
    mov     [cur_dir_size+2], ax
    mov     byte ptr [found_is_root], 1

    les     si, dword ptr [sda_off]
    add     si, 0x009E                  /* SDA fn1 = "E:\..." */
    add     si, 2                       /* skip "E:" */
    cmp     byte ptr es:[si], 0x5C
    jne     1f
    inc     si
1:
    cmp     byte ptr es:[si], 0
    je      rp_root_ok

rp_next_comp:
    mov     byte ptr [found_is_root], 0
    mov     di, offset want_fcb
    call    component_to_fcb            /* advances SI to 0 or 0x5C */
    call    find_in_cur_dir
    jc      rp_not_found

    cmp     byte ptr es:[si], 0x5C
    jne     rp_ok

    /* More path components follow: current match MUST be a directory */
    test    byte ptr [found_attr], 0x10
    jz      rp_path_err
    mov     ax, [found_lba]
    mov     [cur_dir_lba], ax
    mov     ax, [found_lba+2]
    mov     [cur_dir_lba+2], ax
    mov     ax, [found_size]
    mov     [cur_dir_size], ax
    mov     ax, [found_size+2]
    mov     [cur_dir_size+2], ax
    inc     si                          /* skip 0x5C */
    cmp     byte ptr es:[si], 0
    je      rp_ok
    jmp     rp_next_comp

rp_root_ok:
    mov     ax, [root_lba]
    mov     [found_lba], ax
    mov     ax, [root_lba+2]
    mov     [found_lba+2], ax
    mov     ax, [root_size]
    mov     [found_size], ax
    mov     ax, [root_size+2]
    mov     [found_size+2], ax
    mov     byte ptr [found_attr], 0x10
    mov     word ptr [found_time], 0
    mov     word ptr [found_date], 0x0021
rp_ok:
    pop     es
    pop     di
    pop     si
    pop     bx
    clc
    ret

rp_not_found:
    cmp     byte ptr es:[si], 0x5C
    jne     rp_fail                     /* AX=2 file not found */
rp_path_err:
    mov     ax, 0x0003                  /* path not found */
rp_fail:
    pop     es
    pop     di
    pop     si
    pop     bx
    stc
    ret

/* resolve_parent_and_pattern: splits SDA+0x9E into parent directory
 * (loaded into cur_dir_lba/cur_dir_size) and final FCB search mask in want_fcb.
 * Sets found_is_root=1 if parent is root directory. */
resolve_parent_and_pattern:
    push    bx
    push    si
    push    di
    push    es

    call    ensure_pvd
    jc      rpp_fail

    mov     ax, [root_lba]
    mov     [cur_dir_lba], ax
    mov     ax, [root_lba+2]
    mov     [cur_dir_lba+2], ax
    mov     ax, [root_size]
    mov     [cur_dir_size], ax
    mov     ax, [root_size+2]
    mov     [cur_dir_size+2], ax
    mov     byte ptr [found_is_root], 1

    les     si, dword ptr [sda_off]
    add     si, 0x009E
    add     si, 2                       /* skip "E:" */
    cmp     byte ptr es:[si], 0x5C
    jne     1f
    inc     si
1:
rpp_loop:
    mov     di, offset want_fcb
    call    component_to_fcb            /* advances SI to 0 or 0x5C */
    cmp     byte ptr es:[si], 0x5C
    jne     rpp_ok                      /* last component -> want_fcb is pattern! */

    /* Intermediate directory component */
    mov     byte ptr [found_is_root], 0
    call    find_in_cur_dir
    jc      rpp_path_err
    test    byte ptr [found_attr], 0x10
    jz      rpp_path_err
    mov     ax, [found_lba]
    mov     [cur_dir_lba], ax
    mov     ax, [found_lba+2]
    mov     [cur_dir_lba+2], ax
    mov     ax, [found_size]
    mov     [cur_dir_size], ax
    mov     ax, [found_size+2]
    mov     [cur_dir_size+2], ax
    inc     si
    jmp     rpp_loop

rpp_ok:
    pop     es
    pop     di
    pop     si
    pop     bx
    clc
    ret

rpp_path_err:
    mov     ax, 0x0003                  /* path not found */
rpp_fail:
    pop     es
    pop     di
    pop     si
    pop     bx
    stc
    ret

/* =========================================================================
 * INT 2Fh Multiplex Handler
 *   - AH=11h: DOS 4.0-6.22 Network Redirector (drive letter / ISO 9660)
 *   - AH=15h: MSCDEX 2.25 API
 * ========================================================================= */
int2f_handler:
    cmp     ah, 0x11
    je      redir_dispatch
    cmp     ah, 0x15
    je      mscdex_dispatch
chain_int2f:
    jmp     dword ptr cs:[old_int2f_off]

/* =========================================================================
 * DOS Network Redirector (INT 2Fh AX=11xxh)
 * ========================================================================= */
redir_dispatch:
    cmp     al, 0x00                    /* Installation check */
    je      rd_1100_install
    cmp     al, 0x06                    /* Close remote file */
    je      rd_sft_check
    cmp     al, 0x07                    /* Commit remote file */
    je      rd_sft_check
    cmp     al, 0x08                    /* Read remote file */
    je      rd_sft_check
    cmp     al, 0x09                    /* Write remote file */
    je      rd_sft_check
    cmp     al, 0x21                    /* Seek from end of file */
    je      rd_sft_check
    cmp     al, 0x0C                    /* Get disk information */
    je      rd_110c_check
    cmp     al, 0x1C                    /* FindNext */
    je      rd_111c_check
    cmp     al, 0x01                    /* Rmdir */
    je      rd_path_check
    cmp     al, 0x03                    /* Mkdir */
    je      rd_path_check
    cmp     al, 0x05                    /* Chdir */
    je      rd_path_check
    cmp     al, 0x0E                    /* Set file attributes */
    je      rd_path_check
    cmp     al, 0x0F                    /* Get file attributes */
    je      rd_path_check
    cmp     al, 0x11                    /* Rename */
    je      rd_path_check
    cmp     al, 0x13                    /* Delete */
    je      rd_path_check
    cmp     al, 0x16                    /* Open existing file */
    je      rd_path_check
    cmp     al, 0x17                    /* Create/truncate file */
    je      rd_path_check
    cmp     al, 0x18                    /* Create file without CDS */
    je      rd_path_check
    cmp     al, 0x1B                    /* FindFirst */
    je      rd_path_check
    cmp     al, 0x2E                    /* Extended Open/Create */
    je      rd_path_check
    jmp     chain_int2f

rd_1100_install:
    mov     al, 0xFF
    iret

/* Check if ES:DI SFT belongs to our drive: (dev_info & 0x803F) == (0x8000 | drive_num) */
rd_sft_check:
    push    bx
    mov     bx, es:[di+5]
    and     bx, 0x803F
    sub     bl, cs:[drive_num]
    cmp     bx, 0x8000
    pop     bx
    jne     chain_int2f

    cmp     al, 0x06
    je      rd_1106_close
    cmp     al, 0x07
    je      rd_1107_commit
    cmp     al, 0x08
    je      rd_1108_read
    cmp     al, 0x09
    je      rd_err_access
    jmp     rd_1121_seek_end

/* Check if ES:DI CDS belongs to our drive */
rd_110c_check:
    push    ax
    mov     ax, es
    cmp     ax, cs:[cds_seg]
    jne     1f
    cmp     di, cs:[cds_off]
    jne     1f
    pop     ax
    jmp     rd_110c_diskinfo
1:
    pop     ax
    jmp     chain_int2f

/* Check if SDB at SDA+0x19E belongs to our drive: byte 0 == (drive_num | 0x80) */
rd_111c_check:
    push    ds
    push    si
    push    ax
    lds     si, dword ptr cs:[sda_off]
    mov     al, [si+0x019E]
    and     al, 0xBF
    sub     al, 0x80
    cmp     al, cs:[drive_num]
    pop     ax
    pop     si
    pop     ds
    jne     chain_int2f
    jmp     rd_111c_findnext

/* Check if SDA+0x9E (fn1) starts with "<our_drive>:" */
rd_path_check:
    push    ds
    push    si
    push    bx
    lds     si, dword ptr cs:[sda_off]
    mov     bl, [si+0x009E]
    and     bl, 0xDF                    /* uppercase */
    sub     bl, 'A'
    cmp     bl, cs:[drive_num]
    jne     1f
    cmp     byte ptr [si+0x009F], ':'
    jne     1f
    pop     bx
    pop     si
    pop     ds

    cmp     al, 0x05
    je      rd_1105_chdir
    cmp     al, 0x0F
    je      rd_110f_getattr
    cmp     al, 0x16
    je      rd_1116_open
    cmp     al, 0x1B
    je      rd_111b_findfirst
    cmp     al, 0x2E
    je      rd_112e_extopen
    jmp     rd_err_access               /* 01, 03, 0E, 11, 13, 17, 18 -> read-only */
1:
    pop     bx
    pop     si
    pop     ds
    jmp     chain_int2f

rd_err_access:
    mov     ax, 0x0005                  /* Access denied (read-only CD-ROM) */
    jmp     ret_err

/* 1105h: Chdir */
rd_1105_chdir:
    push    ds
    push    es
    push    si
    push    di
    push    cx
    push    cs
    pop     ds
    cld
    call    resolve_path
    jc      rd_1105_err
    test    byte ptr [found_attr], 0x10
    jz      rd_1105_notdir

    /* Copy canonical path from SDA+0x9E to our CDS[0..66] */
    lds     si, dword ptr [sda_off]
    add     si, 0x009E
    les     di, dword ptr cs:[cds_off]
    mov     cx, 66
1:
    lodsb
    stosb
    test    al, al
    jz      2f
    loop    1b
    mov     byte ptr es:[di], 0
2:
    pop     cx
    pop     di
    pop     si
    pop     es
    pop     ds
    jmp     ret_ok

rd_1105_notdir:
    mov     ax, 0x0003                  /* Path not found */
rd_1105_err:
    pop     cx
    pop     di
    pop     si
    pop     es
    pop     ds
    jmp     ret_err

/* 1106h: Close remote file (ES:DI = SFT) */
rd_1106_close:
    cmp     word ptr es:[di], 0xFFFF
    je      1f
    cmp     word ptr es:[di], 0
    je      1f
    dec     word ptr es:[di]
1:
    jmp     ret_ok

/* 1107h: Commit remote file */
rd_1107_commit:
    jmp     ret_ok

/* 1108h: Read remote file (ES:DI = SFT, CX = count, SDA+0Ch = DTA) -> CX = read */
rd_1108_read:
    push    ds
    push    es
    push    si
    push    di
    push    bx
    push    dx
    push    bp
    push    cs
    pop     ds
    cld

    /* Keep SFT pointer in BP = DI, save SFT seg on stack */
    mov     bp, di
    push    es                          /* [sp+0] = sft_seg */

    /* Check file_pos >= file_size */
    mov     ax, es:[bp+0x11]            /* size lo */
    mov     dx, es:[bp+0x13]            /* size hi */
    sub     ax, es:[bp+0x15]            /* pos lo */
    sbb     dx, es:[bp+0x17]            /* pos hi */
    jc      r8_eof
    /* If remaining_in_file < CX, clamp CX = remaining_in_file */
    test    dx, dx
    jnz     r8_cnt_ok
    cmp     ax, cx
    jae     r8_cnt_ok
    mov     cx, ax
r8_cnt_ok:
    test    cx, cx
    jnz     1f
    jmp     r8_eof
1:

    /* Load DTA from SDA+0x0C into DX(seg):BX(off) */
    push    es
    les     si, dword ptr [sda_off]
    mov     bx, es:[si+0x000C]          /* dta_off */
    mov     dx, es:[si+0x000E]          /* dta_seg */
    pop     es

    xor     si, si                      /* total_read = 0 */
    push    si                          /* [sp+0]=total_read, [sp+2]=sft_seg */

r8_loop:
    test    cx, cx
    jnz     1f
    jmp     r8_done
1:

    /* Normalize DTA DX:BX so BX < 16 (prevents 64KB wrap within 2048B chunk) */
    mov     ax, bx
    shr     ax, 1
    shr     ax, 1
    shr     ax, 1
    shr     ax, 1
    add     dx, ax
    and     bx, 0x000F

    /* Compute LBA = start_lba + (file_pos >> 11) and sec_off = file_pos & 0x7FF */
    pop     si                          /* total_read */
    pop     es                          /* sft_seg */
    push    es
    push    si
    push    dx                          /* save dta_seg */
    push    bx                          /* save dta_off */
    push    cx                          /* save remaining */

    mov     ax, es:[bp+0x15]            /* file_pos lo */
    mov     dx, es:[bp+0x17]            /* file_pos hi */
    mov     bx, ax
    and     bx, 0x07FF                  /* bx = sec_off */
    mov     cx, 11
1:
    shr     dx, 1
    rcr     ax, 1
    loop    1b
    add     ax, es:[bp+0x0B]            /* start_lba lo */
    adc     dx, es:[bp+0x19]            /* start_lba hi */
    call    read_sector_cached
    jc      r8_io_err

    /* chunk = min(remaining, 2048 - sec_off) */
    pop     cx                          /* remaining */
    mov     ax, 2048
    sub     ax, bx                      /* ax = avail in sector */
    cmp     ax, cx
    jbe     2f
    mov     ax, cx
2:
    /* Copy AX bytes from CS:sec_buf[BX] to DTA (popped off/seg) */
    mov     si, offset sec_buf
    add     si, bx                      /* src = CS:sec_buf + sec_off */
    pop     di                          /* dta_off */
    pop     es                          /* dta_seg */
    push    cx                          /* save remaining */
    mov     cx, ax
    rep     movsb
    mov     bx, di                      /* updated dta_off */
    mov     dx, es                      /* updated dta_seg */
    pop     cx                          /* remaining */

    /* Update remaining, total_read, and SFT file_pos */
    sub     cx, ax
    pop     si                          /* total_read */
    add     si, ax
    pop     es                          /* sft_seg */
    add     es:[bp+0x15], ax
    adc     word ptr es:[bp+0x17], 0
    push    es
    push    si
    jmp     r8_loop

r8_io_err:
    add     sp, 6                       /* discard saved cx, bx, dx */
    pop     si                          /* total_read */
    pop     es                          /* sft_seg */
    pop     bp
    pop     dx
    pop     bx
    pop     di
    pop     si
    pop     es
    pop     ds
    mov     ax, 0x0015
    jmp     ret_err

r8_eof:
    xor     cx, cx
    pop     es                          /* sft_seg */
    pop     bp
    pop     dx
    pop     bx
    pop     di
    pop     si
    pop     es
    pop     ds
    jmp     ret_ok

r8_done:
    pop     cx                          /* cx = total_read */
    pop     es                          /* sft_seg */
    pop     bp
    pop     dx
    pop     bx
    pop     di
    pop     si
    pop     es
    pop     ds
    jmp     ret_ok

/* 110Ch: Get Disk Information -> AX=sec/clust, BX=total clust, CX=bytes/sec, DX=free */
rd_110c_diskinfo:
    push    ds
    push    cs
    pop     ds
    call    ensure_pvd
    jc      1f
    mov     ax, 1                       /* 1 sector per cluster */
    mov     cx, 2048                    /* 2048 bytes per sector */
    mov     bx, [vol_blocks]
    cmp     word ptr [vol_blocks+2], 0
    je      2f
    mov     bx, 0xFFFF
2:
    xor     dx, dx                      /* 0 free clusters (read-only CD) */
    pop     ds
    jmp     ret_ok
1:
    pop     ds
    jmp     ret_err

/* 110Fh: Get File Attributes -> AX=attr, BX:DI=size, CX=time, DX=date */
rd_110f_getattr:
    push    ds
    push    cs
    pop     ds
    cld
    call    resolve_path
    jc      1f
    xor     ax, ax
    mov     al, [found_attr]
    mov     di, [found_size]
    mov     bx, [found_size+2]
    mov     cx, [found_time]
    mov     dx, [found_date]
    pop     ds
    jmp     ret_ok
1:
    pop     ds
    jmp     ret_err

/* 1116h: Open Existing File (ES:DI = SFT, stack word = mode) */
rd_1116_open:
    push    bp
    mov     bp, sp
    pop     bp
    /* The open mode is at SDA+24Eh (file open/access mode); bits 0-2 = access. */
    push    ds
    push    si
    lds     si, dword ptr cs:[sda_off]
    mov     al, [si+0x024E]
    pop     si
    pop     ds
    and     al, 0x07
    cmp     al, 0x04                    /* 4 = read-only, no update of access time */
    je      rd_open_common
    test    al, 0x03                    /* 0=read-only; 1=WO, 2=RW denied */
    jnz     rd_err_access

rd_open_common:
    push    ds
    push    si
    push    cx
    push    cs
    pop     ds
    cld
    call    resolve_path
    jc      rd_open_err
    test    byte ptr [found_attr], 0x10 /* cannot open directory as file */
    jnz     rd_open_isdir

    /* Populate SFT at ES:DI */
    mov     word ptr es:[di+0x02], 0x0000 /* open_mode = RO */
    mov     al, [found_attr]
    mov     es:[di+0x04], al
    xor     ax, ax
    mov     al, [drive_num]
    or      ax, 0x8040                  /* remote + clean */
    mov     es:[di+0x05], ax
    mov     word ptr es:[di+0x07], 0
    mov     word ptr es:[di+0x09], 0
    mov     ax, [found_lba]
    mov     es:[di+0x0B], ax            /* start_lba lo */
    mov     ax, [found_time]
    mov     es:[di+0x0D], ax
    mov     ax, [found_date]
    mov     es:[di+0x0F], ax
    mov     ax, [found_size]
    mov     es:[di+0x11], ax
    mov     ax, [found_size+2]
    mov     es:[di+0x13], ax
    mov     word ptr es:[di+0x15], 0    /* file_pos = 0 */
    mov     word ptr es:[di+0x17], 0
    mov     ax, [found_lba+2]
    mov     es:[di+0x19], ax            /* start_lba hi */

    /* Copy 11-byte FCB name to SFT+0x20 */
    push    di
    add     di, 0x20
    mov     si, offset found_fcb
    mov     cx, 11
    rep     movsb
    pop     di

    pop     cx
    pop     si
    pop     ds
    jmp     ret_ok

rd_open_isdir:
    mov     ax, 0x0005                  /* Access denied */
rd_open_err:
    pop     cx
    pop     si
    pop     ds
    jmp     ret_err

/* 112Eh: Extended Open/Create (ES:DI = SFT, SDA+2E1=action, SDA+2E5=mode) */
rd_112e_extopen:
    push    ds
    push    si
    lds     si, dword ptr cs:[sda_off]
    mov     al, [si+0x02E1]             /* extended open file mode (low byte) */
    mov     ah, [si+0x02DD]             /* extended open action code (low byte) */
    pop     si
    pop     ds
    test    al, 0x03                    /* write requested? */
    jnz     rd_err_access
    test    ah, 0x02                    /* replace/truncate requested? */
    jnz     rd_err_access
    test    ah, 0x01                    /* open if exists? */
    jz      rd_err_access

    push    ds
    push    si
    push    cx
    push    cs
    pop     ds
    cld
    call    resolve_path
    jnc     1f
    jmp     rd_open_err
1:
    test    byte ptr [found_attr], 0x10
    jz      2f
    jmp     rd_open_isdir
2:

    /* Populate SFT at ES:DI */
    mov     word ptr es:[di+0x02], 0x0000
    mov     al, [found_attr]
    mov     es:[di+0x04], al
    xor     ax, ax
    mov     al, [drive_num]
    or      ax, 0x8040
    mov     es:[di+0x05], ax
    mov     word ptr es:[di+0x07], 0
    mov     word ptr es:[di+0x09], 0
    mov     ax, [found_lba]
    mov     es:[di+0x0B], ax
    mov     ax, [found_time]
    mov     es:[di+0x0D], ax
    mov     ax, [found_date]
    mov     es:[di+0x0F], ax
    mov     ax, [found_size]
    mov     es:[di+0x11], ax
    mov     ax, [found_size+2]
    mov     es:[di+0x13], ax
    mov     word ptr es:[di+0x15], 0
    mov     word ptr es:[di+0x17], 0
    mov     ax, [found_lba+2]
    mov     es:[di+0x19], ax
    push    di
    add     di, 0x20
    mov     si, offset found_fcb
    mov     cx, 11
    rep     movsb
    pop     di

    pop     cx
    pop     si
    pop     ds
    mov     cx, 1                       /* action taken: 1 = opened existing */
    jmp     ret_ok

/* 1121h: Seek from End of File (ES:DI = SFT, CX:DX = signed offset) -> DX:AX */
rd_1121_seek_end:
    mov     ax, es:[di+0x11]            /* file_size lo */
    add     ax, dx
    mov     dx, es:[di+0x13]            /* file_size hi */
    adc     dx, cx
    mov     es:[di+0x15], ax            /* file_pos lo */
    mov     es:[di+0x17], dx            /* file_pos hi */
    jmp     ret_ok

/* 111Bh: FindFirst (SDA+0x9E = path+mask, SDA+0x24D = attr -> SDB at SDA+0x19E,
 * found dir entry at SDA+0x1B3) */
rd_111b_findfirst:
    push    ds
    push    es
    push    si
    push    di
    push    bx
    push    cx
    push    dx
    push    cs
    pop     ds
    cld

    call    resolve_parent_and_pattern
    jc      ff_err

    /* Initialize 21-byte SDB at SDA+0x19E */
    les     di, dword ptr [sda_off]
    mov     bl, es:[di+0x024D]          /* search_attr */
    add     di, 0x019E                  /* ES:DI = SDB */

    mov     al, [drive_num]
    or      al, 0x80
    mov     es:[di+0], al               /* SDB+00: drive | 0x80 */

    /* SDB+01..0B: 11-byte search pattern */
    push    di
    inc     di
    mov     si, offset want_fcb
    mov     cx, 11
    rep     movsb
    pop     di

    mov     es:[di+12], bl              /* SDB+0C: search_attr */

    /* SDB+0D..0F: 24-bit dir_lba */
    mov     ax, [cur_dir_lba]
    mov     es:[di+13], ax
    mov     al, [cur_dir_lba+2]
    mov     es:[di+15], al

    /* SDB+10..12: 24-bit dir_offset = 0 */
    mov     word ptr es:[di+16], 0
    mov     byte ptr es:[di+18], 0

    /* SDB+13..14: dir_sectors = (cur_dir_size + 2047) >> 11 */
    mov     ax, [cur_dir_size]
    mov     dx, [cur_dir_size+2]
    add     ax, 2047
    adc     dx, 0
    mov     cx, 11
1:
    shr     dx, 1
    rcr     ax, 1
    loop    1b
    mov     es:[di+19], ax

    /* Volume label search (search_attr == 0x08)? */
    cmp     bl, 0x08
    jne     ff_do_next

    /* Return Volume Label from PVD and mark SDB offset = 0xFFFFFF */
    mov     word ptr es:[di+16], 0xFFFF
    mov     byte ptr es:[di+18], 0xFF
    les     di, dword ptr [sda_off]
    add     di, 0x01B3                  /* found dir entry */
    mov     si, offset vol_label
    mov     cx, 11
    rep     movsb
    mov     byte ptr es:[di], 0x08      /* Volume Label attr */
    xor     ax, ax
    mov     cx, 10
    rep     stosw                       /* zero rest of 32-byte dir entry */
    jmp     ff_ok

ff_do_next:
    jmp     fn_scan_sdb

/* 111Ch: FindNext (SDB at SDA+0x19E -> found dir entry at SDA+0x1B3) */
rd_111c_findnext:
    push    ds
    push    es
    push    si
    push    di
    push    bx
    push    cx
    push    dx
    push    cs
    pop     ds
    cld

    call    ensure_pvd
    jc      ff_err

fn_scan_sdb:
    /* Load state from SDB at SDA+0x19E */
    les     di, dword ptr [sda_off]
    add     di, 0x019E

    /* Copy pattern to want_fcb */
    push    si
    push    di
    push    ds
    push    es
    pop     ds
    mov     si, di
    inc     si
    push    cs
    pop     es
    mov     di, offset want_fcb
    mov     cx, 11
    rep     movsb
    pop     ds
    pop     di
    pop     si

    les     di, dword ptr [sda_off]
    add     di, 0x019E
    mov     bl, es:[di+12]              /* bl = search_attr */

    /* Load cur_dir_lba (24-bit), cur_dir_off (24-bit), cur_dir_size (sectors<<11) */
    mov     ax, es:[di+13]
    mov     [cur_dir_lba], ax
    xor     ah, ah
    mov     al, es:[di+15]
    mov     [cur_dir_lba+2], ax

    mov     ax, es:[di+16]
    mov     [cur_dir_off], ax
    xor     ah, ah
    mov     al, es:[di+18]
    mov     [cur_dir_off+2], ax
    cmp     al, 0xFF
    je      fn_no_more

    mov     ax, es:[di+19]              /* dir_sectors */
    xor     dx, dx
    mov     cx, 11
1:
    shl     ax, 1
    rcl     dx, 1
    loop    1b
    mov     [cur_dir_size], ax
    mov     [cur_dir_size+2], dx

fn_loop:
    call    next_dir_entry
    jc      fn_no_more

    /* Skip '.' and '..' in root directory */
    mov     ax, [cur_dir_lba]
    cmp     ax, [root_lba]
    jne     fn_chk_attr
    mov     ax, [cur_dir_lba+2]
    cmp     ax, [root_lba+2]
    jne     fn_chk_attr
    cmp     byte ptr [found_fcb], '.'
    je      fn_loop

fn_chk_attr:
    /* Check attribute filter: hidden(02), system(04), dir(10) must be allowed by BL */
    mov     al, [found_attr]
    and     al, 0x16                    /* dir | sys | hidden */
    mov     ah, bl
    not     ah
    test    al, ah
    jnz     fn_loop

    /* Check FCB wildcard match */
    mov     si, offset want_fcb
    mov     di, offset found_fcb
    call    fcb_match
    jne     fn_loop

    /* Match! Save updated cur_dir_off back to SDB+10..12 */
    les     di, dword ptr [sda_off]
    add     di, 0x019E
    mov     ax, [cur_dir_off]
    mov     es:[di+16], ax
    mov     al, [cur_dir_off+2]
    mov     es:[di+18], al

    /* Write 32-byte DOS dir entry at SDA+0x1B3 */
    les     di, dword ptr [sda_off]
    add     di, 0x01B3
    mov     si, offset found_fcb
    mov     cx, 11
    rep     movsb
    mov     al, [found_attr]
    stosb                               /* +11: attr */
    xor     ax, ax
    mov     cx, 5
    rep     stosw                       /* +12..21: reserved (10 bytes) */
    mov     ax, [found_time]
    stosw                               /* +22: time */
    mov     ax, [found_date]
    stosw                               /* +24: date */
    xor     ax, ax
    stosw                               /* +26: start cluster (0) */
    mov     ax, [found_size]
    stosw                               /* +28: size lo */
    mov     ax, [found_size+2]
    stosw                               /* +30: size hi */

ff_ok:
    pop     dx
    pop     cx
    pop     bx
    pop     di
    pop     si
    pop     es
    pop     ds
    jmp     ret_ok

fn_no_more:
    mov     ax, 0x0012                  /* No more files */
ff_err:
    pop     dx
    pop     cx
    pop     bx
    pop     di
    pop     si
    pop     es
    pop     ds
    jmp     ret_err

/* =========================================================================
 * MSCDEX 2.25 API (INT 2Fh AX=1500h..1510h)
 * ========================================================================= */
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
msg_banner:     .ascii  "CraZyP LanDisc LANCDX 1.1 (MSCDEX 2.25 + ISO 9660 Redirector)\r\n$"
msg_loaded:     .ascii  "Installed on drive "
msg_drv_char:   .ascii  "D: (DOS redirector + INT 2Fh AX=15xxh active).\r\n$"
msg_notfound:   .ascii  "Error: CD-ROM driver not found (load LANDRV.SYS first, or use /T).\r\n$"
msg_lastdrv:    .ascii  "Error: Drive letter exceeds LASTDRIVE (increase LASTDRIVE in CONFIG.SYS).\r\n$"
msg_inuse:      .ascii  "Error: Requested drive letter is already in use.\r\n$"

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
    jmp     setup_dos_redir

bind_stub:
    mov     word ptr [drv_hdr_off], offset stub_dev_hdr
    mov     [drv_hdr_seg], cs
    mov     word ptr [drv_strat_off], offset stub_strategy
    mov     [drv_strat_seg], cs
    mov     word ptr [drv_intr_off], offset stub_interrupt
    mov     [drv_intr_seg], cs

setup_dos_redir:
    /* 1. Get DOS Swappable Data Area (SDA) via INT 21h AX=5D06h -> DS:SI */
    push    ds
    mov     ax, 0x5D06
    int     0x21
    mov     ax, ds
    pop     ds
    mov     [sda_off], si
    mov     [sda_seg], ax

    /* 2. Register drive letter in DOS Current Directory Structure (CDS) */
    mov     ah, 0x52
    int     0x21                        /* ES:BX = List of Lists */
    mov     al, es:[bx+0x21]            /* LASTDRIVE count */
    cmp     [drive_num], al
    jae     err_lastdrive

    les     di, dword ptr es:[bx+0x16]  /* ES:DI = CDS array base */
    xor     ah, ah
    mov     al, [drive_num]
    mov     cx, 88                      /* DOS 4.0-6.22 CDS entry size = 88 bytes */
    mul     cx
    add     di, ax                      /* ES:DI = our CDS entry */

    /* Check if drive letter is already in use (bits 15..14 of flags at +0x43) */
    test    word ptr es:[di+0x43], 0xC000
    jnz     err_drive_inuse

    mov     [cds_off], di
    mov     [cds_seg], es

    /* Populate CDS entry: "<drive>:\\0", flags=0xC080, backslash_off=2 */
    push    di
    mov     cx, 44
    xor     ax, ax
    rep     stosw                       /* zero 88-byte CDS entry */
    pop     di

    mov     al, [drive_num]
    add     al, 'A'
    mov     es:[di+0], al
    mov     byte ptr es:[di+1], ':'
    mov     byte ptr es:[di+2], 1       /* highest track = 1 */
    mov     byte ptr es:[di+3], 0
    mov     word ptr es:[di+0x43], 0xC080 /* network + physical + redirector */
    mov     word ptr es:[di+0x4F], 2      /* offset of 0x5C in path */

    /* Also store drive letter in device header +0x14 (MSCDEX convention) */
    les     bx, dword ptr [drv_hdr_off]
    mov     al, [drive_num]
    mov     es:[bx+0x14], al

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
    jmp     init_err_exit

err_lastdrive:
    mov     dx, offset msg_lastdrv
    jmp     init_err_exit

err_drive_inuse:
    mov     dx, offset msg_inuse

init_err_exit:
    mov     ah, 0x09
    int     0x21
    mov     ax, 0x4C01
    int     0x21
