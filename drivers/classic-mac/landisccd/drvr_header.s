/*
 * drvr_header.s - Clean-room 68k Classic Mac OS DRVR resource header
 * MIT License - CraZyP Productions
 *
 * Follows Inside Macintosh: Devices, Chapter 1 (Device Manager):
 *   +0x00  drvrFlags   0x6D00 = dNeedLock | dNeedTime | dStatEnable | dCtlEnable | dReadEnable
 *   +0x02  drvrDelay   120 ticks (~2 seconds between accRun media-change polls)
 *   +0x04  drvrEMask   0x0000
 *   +0x06  drvrMenu    0x0000
 *   +0x08  drvrOpen    offset to open glue
 *   +0x0A  drvrPrime   offset to prime glue
 *   +0x0C  drvrCtl     offset to control glue
 *   +0x0E  drvrStatus  offset to status glue
 *   +0x10  drvrClose   offset to close glue
 *   +0x12  drvrName    Pascal string "p.LanDiscCD"
 */

    .text
    .even
    .globl _drvr_start
_drvr_start:
    .short  0x6D00                      /* drvrFlags */
    .short  120                         /* drvrDelay (~2s) */
    .short  0                           /* drvrEMask */
    .short  0                           /* drvrMenu */
    .short  _glue_open   - _drvr_start
    .short  _glue_prime  - _drvr_start
    .short  _glue_ctl    - _drvr_start
    .short  _glue_status - _drvr_start
    .short  _glue_close  - _drvr_start
    .byte   10                          /* strlen(".LanDiscCD") */
    .ascii  ".LanDiscCD"
    .even

    .equ    JIODONE, 0x08FC             /* Low-memory vector jIODone */

_glue_open:
    movem.l %d1-%d7/%a0-%a6, -(%sp)
    move.l  %a1, -(%sp)                 /* dce */
    move.l  %a0, -(%sp)                 /* pb */
    bsr.l   ldcd_drvr_open
    addq.l  #8, %sp
    movem.l (%sp)+, %d1-%d7/%a0-%a6
    rts

_glue_close:
    movem.l %d1-%d7/%a0-%a6, -(%sp)
    move.l  %a1, -(%sp)
    move.l  %a0, -(%sp)
    bsr.l   ldcd_drvr_close
    addq.l  #8, %sp
    movem.l (%sp)+, %d1-%d7/%a0-%a6
    rts

_glue_prime:
    movem.l %d1-%d7/%a0-%a6, -(%sp)
    move.l  %a1, -(%sp)
    move.l  %a0, -(%sp)
    bsr.l   ldcd_drvr_prime
    addq.l  #8, %sp
    movem.l (%sp)+, %d1-%d7/%a0-%a6
    bra.s   _io_done

_glue_ctl:
    movem.l %d1-%d7/%a0-%a6, -(%sp)
    move.l  %a1, -(%sp)
    move.l  %a0, -(%sp)
    bsr.l   ldcd_drvr_control
    addq.l  #8, %sp
    movem.l (%sp)+, %d1-%d7/%a0-%a6
    bra.s   _io_done

_glue_status:
    movem.l %d1-%d7/%a0-%a6, -(%sp)
    move.l  %a1, -(%sp)
    move.l  %a0, -(%sp)
    bsr.l   ldcd_drvr_status
    addq.l  #8, %sp
    movem.l (%sp)+, %d1-%d7/%a0-%a6

_io_done:
    /* Immediate calls (ioTrap bit 9 set) return directly via RTS; queued calls jump to jIODone */
    btst    #9, 6(%a0)                  /* ioTrap is at offset 6 in ParamBlockRec */
    bne.s   _io_immediate
    move.l  JIODONE, -(%sp)
    rts
_io_immediate:
    rts
