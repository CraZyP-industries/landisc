; LANDRV.SYS - Clean-room MIT MS-DOS network CD-ROM device driver for LanDisc
; Copyright (c) 2026 CraZyP Industries LLC
; Licensed under the MIT License (see LICENSE in repository root).
;
; Implements a character CD-ROM device driver (attr 0xC800) compatible with
; SHSUCDX and MSCDEX over a Crynwr packet driver using UDP/IPv4 and the
; NetDrive optical protocol (port 2002).
;
; Written strictly for 8086/8088 (wasm -0).

        .8086

_TEXT   segment byte public 'CODE'
        assume  cs:_TEXT, ds:_TEXT, es:nothing, ss:nothing

; Constants
RX_BUF_SIZE     equ     1536
TX_BUF_SIZE     equ     320

; Media states
MEDIA_NONE      equ     0
MEDIA_LOADED    equ     1
MEDIA_EMPTY     equ     2

; Wait modes for packet receiver callback
WAIT_NONE       equ     0
WAIT_ARP        equ     1
WAIT_UDP        equ     2

; Internal NetDrive return codes
ND_OK           equ     0
ND_TIMEOUT      equ     1
ND_CHANGED      equ     2
ND_EJECTED      equ     3
ND_NOSESS       equ     4
ND_FAIL         equ     5
ND_UNSUP        equ     6

; DOS device driver error codes
ERR_NOT_READY   equ     02h
ERR_UNKNOWN_CMD equ     03h
ERR_SEC_NOT_FND equ     08h
ERR_READ_FAULT  equ     0Bh
ERR_DISK_CHANGE equ     0Fh

; ============================================================================
; 1. MSCDEX CD-ROM Device Header (22 bytes at offset 0)
; ============================================================================
dev_header:
        dd      0FFFFFFFFh              ; +00 Next device driver
        dw      0C800h                  ; +04 Char device, IOCTL, OPEN/CLOSE
        dw      offset strategy         ; +06 Strategy entry point
        dw      offset interrupt        ; +08 Interrupt entry point
dev_name:
        db      'LANDISC1'              ; +0A 8-byte device name
        dw      0                       ; +12 Reserved
        db      0                       ; +14 Drive letter (filled by MSCDEX)
        db      1                       ; +15 Number of units

; ============================================================================
; 2. Strategy and Interrupt Entry Points
; ============================================================================
strategy proc far
        mov     cs:[req_off], bx
        mov     cs:[req_seg], es
        ret
strategy endp

interrupt proc far
        pushf
        push    ax
        push    bx
        push    cx
        push    dx
        push    si
        push    di
        push    bp
        push    ds
        push    es

        push    cs
        pop     ds
        cld

        les     bx, dword ptr [req_off]
        mov     word ptr es:[bx+3], 0100h       ; default status = DONE

        ; Reentrancy guard
        cmp     byte ptr [in_driver], 0
        je      short intr_enter
        mov     word ptr es:[bx+3], 8100h or ERR_NOT_READY
        jmp     intr_done

intr_enter:
        mov     byte ptr [in_driver], 1
        mov     al, es:[bx+2]                   ; command code

        cmp     al, 0
        je      short do_init
        cmp     al, 3
        je      short do_ioctl_in
        cmp     al, 7
        je      short do_nop_ok                 ; Input Flush
        cmp     al, 12
        je      short do_ioctl_out
        cmp     al, 13
        je      short do_open
        cmp     al, 14
        je      short do_close
        cmp     al, 128
        je      short do_read_long
        cmp     al, 130
        je      short do_nop_ok                 ; Read Long Prefetch
        cmp     al, 131
        je      short do_nop_ok                 ; Seek

        mov     al, ERR_UNKNOWN_CMD
        call    set_error
        jmp     short intr_leave

do_init:
        call    cmd_init
        jmp     short intr_leave
do_ioctl_in:
        call    cmd_ioctl_in
        jmp     short intr_leave
do_ioctl_out:
        call    cmd_ioctl_out
        jmp     short intr_leave
do_open:
        inc     word ptr [open_count]
        jmp     short intr_leave
do_close:
        cmp     word ptr [open_count], 0
        je      short intr_leave
        dec     word ptr [open_count]
        jmp     short intr_leave
do_read_long:
        call    cmd_read_long
do_nop_ok:

intr_leave:
        mov     byte ptr [in_driver], 0
intr_done:
        pop     es
        pop     ds
        pop     bp
        pop     di
        pop     si
        pop     dx
        pop     cx
        pop     bx
        pop     ax
        popf                                    ; restore caller's IF
        ret
interrupt endp

; Set DOS error code in AL on current request header
set_error proc near
        push    bx
        push    es
        les     bx, dword ptr [req_off]
        mov     ah, 81h                         ; ERROR | DONE
        mov     es:[bx+3], ax
        pop     es
        pop     bx
        ret
set_error endp

; ============================================================================
; 3. IOCTL Input (CMD 3)
; ============================================================================
cmd_ioctl_in proc near
        les     bx, dword ptr [req_off]
        les     di, dword ptr es:[bx+14]        ; ES:DI = control block
        mov     al, es:[di]                     ; subcommand

        cmp     al, 0
        je      short ioi_devhdr
        cmp     al, 1
        je      short ioi_headloc
        cmp     al, 6
        je      short ioi_status
        cmp     al, 7
        je      short ioi_secsize
        cmp     al, 8
        je      short ioi_volsize
        cmp     al, 9
        jne     short ioi_chk_e0
        jmp     ioi_mediachg
ioi_chk_e0:
        cmp     al, 0E0h
        jne     short ioi_unk
        jmp     ioi_priv_status
ioi_unk:

        mov     al, ERR_UNKNOWN_CMD
        jmp     set_error

; Sub 0: Device Header Address (5 bytes)
ioi_devhdr:
        mov     word ptr es:[di+1], 0
        mov     word ptr es:[di+3], cs
        ret

; Sub 1: Location of Head (6 bytes)
ioi_headloc:
        mov     al, es:[di+1]                   ; 0=HSG, 1=Red Book
        mov     ax, [last_lba_lo]
        mov     dx, [last_lba_hi]
        cmp     byte ptr es:[di+1], 0
        je      short ioi_hl_store
        ; Convert LBA to Red Book MSF (frame, sec, min, 0)
        call    lba_to_msf
ioi_hl_store:
        mov     es:[di+2], ax
        mov     es:[di+4], dx
        ret

; Sub 6: Device Status (5 bytes)
ioi_status:
        xor     ax, ax
        xor     dx, dx
        cmp     byte ptr [local_ejected], 0
        je      short ioi_st_closed
        or      ax, 0801h                       ; bit 0 door open, bit 11 no disc
        jmp     short ioi_st_lock
ioi_st_closed:
        cmp     byte ptr [media_state], MEDIA_EMPTY
        jne     short ioi_st_lock
        or      ax, 0800h                       ; bit 11 no disc
ioi_st_lock:
        cmp     byte ptr [door_locked], 0
        jne     short ioi_st_store
        or      ax, 0002h                       ; bit 1 door unlocked
ioi_st_store:
        mov     es:[di+1], ax
        mov     es:[di+3], dx
        ret

; Sub 7: Sector Size (4 bytes)
ioi_secsize:
        cmp     byte ptr es:[di+1], 0           ; cooked only
        je      short ioi_ss_cooked
        mov     al, ERR_UNKNOWN_CMD
        jmp     set_error
ioi_ss_cooked:
        mov     word ptr es:[di+2], 2048
        ret

; Sub 8: Volume Size (5 bytes)
ioi_volsize:
        push    es
        push    di
        call    ensure_connected
        pop     di
        pop     es
        jc      short ioi_vs_fail
        mov     ax, [vol_sec_lo]
        mov     dx, [vol_sec_hi]
        mov     es:[di+1], ax
        mov     es:[di+3], dx
        ret
ioi_vs_fail:
        mov     al, ERR_NOT_READY
        jmp     set_error

; Sub 9: Media Changed (2 bytes)
; Returns 01h=unchanged, 00h=don't know, FFh=changed
ioi_mediachg:
        push    es
        push    di

        cmp     byte ptr [cfg_valid], 0
        jne     short ioi_mc_vok
        jmp     ioi_mc_unknown
ioi_mc_vok:
        cmp     byte ptr [local_ejected], 0
        je      short ioi_mc_not_ej
        jmp     ioi_mc_chk_latch
ioi_mc_not_ej:

        ; If already latched as changed, report FFh
        cmp     byte ptr [changed_latch], 0
        je      short ioi_mc_not_lat
        jmp     ioi_mc_changed
ioi_mc_not_lat:

        ; If never connected, connect now
        cmp     byte ptr [media_state], MEDIA_NONE
        je      short ioi_mc_connect

        ; Throttle probes to once every 9 ticks (~0.5 s)
        call    get_ticks
        sub     ax, [last_probe_tick]
        cmp     ax, 9
        jae     short ioi_mc_do_probe
        jmp     ioi_mc_unchanged
ioi_mc_do_probe:

        ; Probe server media state
        call    probe_media
        cmp     al, ND_OK
        jne     short ioi_mc_not_ok
        jmp     ioi_mc_unchanged
ioi_mc_not_ok:
        cmp     al, ND_CHANGED
        je      short ioi_mc_reconn_chg
        cmp     al, ND_EJECTED
        je      short ioi_mc_ejected
        cmp     al, ND_NOSESS
        je      short ioi_mc_reconn_chg
        ; Network timeout/error -> don't know (00h)
        jmp     short ioi_mc_unknown

ioi_mc_connect:
        call    ensure_connected
        jc      short ioi_mc_unknown
        ; First connection counts as changed so redirector reads VTOC
        mov     byte ptr [changed_latch], 0
        mov     byte ptr [read_pending_chg], 0
        mov     al, 0FFh
        jmp     short ioi_mc_ret

ioi_mc_reconn_chg:
        ; Drop old session cleanly and reconnect to new disc
        call    nd_disconnect
        mov     byte ptr [media_state], MEDIA_NONE
        call    ensure_connected
        ; Whether reconnect loaded a new disc or slot is empty, report changed
        mov     byte ptr [changed_latch], 0
        mov     byte ptr [read_pending_chg], 0
        mov     al, 0FFh
        jmp     short ioi_mc_ret

ioi_mc_ejected:
        ; Keep session open when server supports op 9 so reload is detected cheaply
        cmp     byte ptr [server_has_op9], 0
        jne     short ioi_mc_ej_keep
        mov     word ptr [nd_session], 0
ioi_mc_ej_keep:
        mov     byte ptr [media_state], MEDIA_EMPTY
        mov     word ptr [vol_sec_lo], 0
        mov     word ptr [vol_sec_hi], 0
        mov     byte ptr [changed_latch], 0
        mov     byte ptr [read_pending_chg], 0
        mov     al, 0FFh
        jmp     short ioi_mc_ret

ioi_mc_chk_latch:
        cmp     byte ptr [changed_latch], 0
        je      short ioi_mc_unchanged
ioi_mc_changed:
        mov     byte ptr [changed_latch], 0
        mov     byte ptr [read_pending_chg], 0
        mov     al, 0FFh
        jmp     short ioi_mc_ret

ioi_mc_unchanged:
        mov     al, 01h
        jmp     short ioi_mc_ret

ioi_mc_unknown:
        mov     al, 00h

ioi_mc_ret:
        pop     di
        pop     es
        mov     es:[di+1], al
        ret

; Private Sub E0h: LANDRV Status Block (32 bytes total, 1 subcmd + 31 data)
;   +1..+2  signature 'L','D'
;   +3..+4  version major=0, minor=4
;   +5..+8  server IPv4 (4 bytes)
;   +9..+10 nd_session (uint16)
;   +11..+14 reported_gen (uint32)
;   +15     media_state (0=NONE, 1=LOADED, 2=EMPTY)
;   +16     flags (bit0=pkt_bound, bit1=server_has_op9, bit2=local_ejected, bit3=cfg_valid)
;   +17     pkt_int (packet driver interrupt vector)
;   +18..+31 slot name (null-terminated, 14 bytes)
ioi_priv_status:
        mov     byte ptr es:[di+1], 'L'
        mov     byte ptr es:[di+2], 'D'
        mov     byte ptr es:[di+3], 0
        mov     byte ptr es:[di+4], 4

        mov     ax, word ptr [cfg_server_ip+0]
        mov     es:[di+5], ax
        mov     ax, word ptr [cfg_server_ip+2]
        mov     es:[di+7], ax

        mov     ax, [nd_session]
        mov     es:[di+9], ax

        mov     ax, [reported_gen_lo]
        mov     es:[di+11], ax
        mov     ax, [reported_gen_hi]
        mov     es:[di+13], ax

        mov     al, [media_state]
        mov     es:[di+15], al

        xor     al, al
        cmp     byte ptr [pkt_bound], 0
        je      short ips_f1
        or      al, 01h
ips_f1: cmp     byte ptr [server_has_op9], 0
        je      short ips_f2
        or      al, 02h
ips_f2: cmp     byte ptr [local_ejected], 0
        je      short ips_f3
        or      al, 04h
ips_f3: cmp     byte ptr [cfg_valid], 0
        je      short ips_f4
        or      al, 08h
ips_f4: mov     es:[di+16], al

        mov     al, [cfg_pkt_int]
        mov     es:[di+17], al

        push    si
        push    di
        push    cx
        mov     si, offset cfg_slot_name
        add     di, 18
        mov     cx, 13
ips_cp:
        lodsb
        stosb
        or      al, al
        jz      short ips_pad
        loop    ips_cp
        xor     al, al
        stosb
        jmp     short ips_done
ips_pad:
        dec     cx
        jz      short ips_zero_last
        xor     al, al
        rep     stosb
ips_zero_last:
        xor     al, al
        stosb
ips_done:
        pop     cx
        pop     di
        pop     si
        ret
cmd_ioctl_in endp

; ============================================================================
; 4. IOCTL Output (CMD 12)
; ============================================================================
cmd_ioctl_out proc near
        les     bx, dword ptr [req_off]
        les     di, dword ptr es:[bx+14]
        mov     al, es:[di]

        cmp     al, 0
        je      short ioo_eject
        cmp     al, 1
        je      short ioo_lock
        cmp     al, 2
        je      short ioo_reset
        cmp     al, 5
        je      short ioo_close
        cmp     al, 0E1h
        jne     short ioo_chk_e2
        jmp     ioo_priv_attach
ioo_chk_e2:
        cmp     al, 0E2h
        jne     short ioo_chk_e3
        jmp     ioo_priv_detach
ioo_chk_e3:
        cmp     al, 0E3h
        jne     short ioo_unk
        jmp     ioo_priv_refresh
ioo_unk:

        mov     al, ERR_UNKNOWN_CMD
        jmp     set_error

ioo_eject:
        mov     byte ptr [local_ejected], 1
        mov     byte ptr [media_state], MEDIA_EMPTY
        mov     byte ptr [changed_latch], 1
        call    nd_disconnect
        ret

ioo_lock:
        mov     al, es:[di+1]
        mov     [door_locked], al
        ret

ioo_reset:
        call    nd_disconnect
        mov     byte ptr [media_state], MEDIA_NONE
        mov     byte ptr [local_ejected], 0
        mov     byte ptr [changed_latch], 1
        mov     byte ptr [read_pending_chg], 0
        ret

ioo_close:
        mov     byte ptr [local_ejected], 0
        mov     byte ptr [media_state], MEDIA_NONE
        mov     byte ptr [changed_latch], 1
        ret

; Private Sub E1h: Attach to new slot/image name (1 + 16 bytes)
ioo_priv_attach:
        push    si
        push    di
        push    cx
        ; Copy up to 15 chars from ES:[DI+1] into DS:cfg_slot_name
        mov     si, di
        inc     si
        mov     di, offset cfg_slot_name
        mov     cx, 15
ipa_cp:
        mov     al, es:[si]
        inc     si
        mov     [di], al
        inc     di
        or      al, al
        jz      short ipa_done_cp
        loop    ipa_cp
        mov     byte ptr [di], 0
ipa_done_cp:
        pop     cx
        pop     di
        pop     si

        call    nd_disconnect
        mov     byte ptr [local_ejected], 0
        mov     byte ptr [gen_valid], 0
        mov     word ptr [reported_gen_lo], 0
        mov     word ptr [reported_gen_hi], 0
        mov     word ptr [vol_sec_lo], 0
        mov     word ptr [vol_sec_hi], 0
        mov     byte ptr [media_state], MEDIA_NONE
        call    ensure_connected
        mov     byte ptr [changed_latch], 1
        mov     byte ptr [read_pending_chg], 1
        ret

; Private Sub E2h: Detach (disconnect and mark drive empty)
ioo_priv_detach:
        call    nd_disconnect
        mov     byte ptr [local_ejected], 1
        mov     byte ptr [media_state], MEDIA_EMPTY
        mov     byte ptr [gen_valid], 0
        mov     word ptr [reported_gen_lo], 0
        mov     word ptr [reported_gen_hi], 0
        mov     word ptr [vol_sec_lo], 0
        mov     word ptr [vol_sec_hi], 0
        mov     byte ptr [changed_latch], 1
        mov     byte ptr [read_pending_chg], 1
        ret

; Private Sub E3h: Force immediate media check & mark changed
ioo_priv_refresh:
        call    get_ticks
        sub     ax, 20
        mov     [last_probe_tick], ax

        cmp     byte ptr [local_ejected], 0
        jne     short ipr_done
        cmp     byte ptr [media_state], MEDIA_NONE
        jne     short ipr_probe
        call    ensure_connected
        jmp     short ipr_done

ipr_probe:
        call    probe_media
        cmp     al, ND_CHANGED
        je      short ipr_reconn
        cmp     al, ND_NOSESS
        je      short ipr_reconn
        cmp     al, ND_EJECTED
        je      short ipr_ejected
        jmp     short ipr_done

ipr_reconn:
        call    nd_disconnect
        mov     byte ptr [media_state], MEDIA_NONE
        call    ensure_connected
        jmp     short ipr_done

ipr_ejected:
        cmp     byte ptr [server_has_op9], 0
        jne     short ipr_ej_keep
        mov     word ptr [nd_session], 0
ipr_ej_keep:
        mov     byte ptr [media_state], MEDIA_EMPTY
        mov     word ptr [vol_sec_lo], 0
        mov     word ptr [vol_sec_hi], 0

ipr_done:
        mov     byte ptr [changed_latch], 1
        mov     byte ptr [read_pending_chg], 1
        ret
cmd_ioctl_out endp

; ============================================================================
; 5. Read Long (CMD 128)
; ============================================================================
cmd_read_long proc near
        cmp     byte ptr [cfg_valid], 0
        jne     short rl_v1
        jmp     rl_not_ready
rl_v1:  cmp     byte ptr [local_ejected], 0
        je      short rl_v2
        jmp     rl_not_ready
rl_v2:

        ; If a media change happened and hasn't been signaled yet, return 0Fh once
        cmp     byte ptr [read_pending_chg], 0
        je      short rl_chk_conn
        mov     byte ptr [read_pending_chg], 0
        mov     al, ERR_DISK_CHANGE
        jmp     set_error

rl_chk_conn:
        call    ensure_connected
        jnc     short rl_conn_ok
        jmp     rl_not_ready
rl_conn_ok:

        les     bx, dword ptr [req_off]

        ; Data read mode: 0=cooked (2048), 1=raw (unsupported in v0.4.0)
        cmp     byte ptr es:[bx+24], 0
        je      short rl_cooked
        mov     al, ERR_UNKNOWN_CMD
        jmp     set_error

rl_cooked:
        ; Save transfer address & sector count
        mov     ax, es:[bx+14]
        mov     [rl_dst_off], ax
        mov     ax, es:[bx+16]
        mov     [rl_dst_seg], ax
        mov     ax, es:[bx+18]
        mov     [rl_count], ax
        cmp     ax, 0
        jne     short rl_nonzero
        jmp     rl_done_ok
rl_nonzero:

        ; Parse starting sector (HSG or Red Book MSF)
        mov     ax, es:[bx+20]
        mov     dx, es:[bx+22]
        cmp     byte ptr es:[bx+13], 0
        je      short rl_have_lba
        call    msf_to_lba
        jnc     short rl_have_lba
rl_to_bad:
        jmp     rl_bad_sec

rl_have_lba:
        mov     [rl_lba_lo], ax
        mov     [rl_lba_hi], dx

        ; Bounds check: start + count <= vol_sectors
        add     ax, [rl_count]
        adc     dx, 0
        cmp     dx, [vol_sec_hi]
        ja      short rl_to_bad
        jb      short rl_loop
        cmp     ax, [vol_sec_lo]
        ja      short rl_to_bad

rl_loop:
        ; nd_lba = cd_lba * 4
        mov     ax, [rl_lba_lo]
        mov     dx, [rl_lba_hi]
        shl     ax, 1
        rcl     dx, 1
        shl     ax, 1
        rcl     dx, 1
        mov     [rl_ndlba_lo], ax
        mov     [rl_ndlba_hi], dx

        ; First half of 2048-byte sector: 2 x 512-byte blocks
        mov     cx, 2
        call    nd_read_blocks
        cmp     al, ND_OK
        jne     short rl_nd_err
        call    copy_rx_to_dst

        ; Second half of 2048-byte sector: nd_lba + 2, 2 x 512-byte blocks
        mov     ax, [rl_ndlba_lo]
        mov     dx, [rl_ndlba_hi]
        add     ax, 2
        adc     dx, 0
        mov     cx, 2
        call    nd_read_blocks
        cmp     al, ND_OK
        jne     short rl_nd_err
        call    copy_rx_to_dst

        ; Advance CD LBA
        add     word ptr [rl_lba_lo], 1
        adc     word ptr [rl_lba_hi], 0
        dec     word ptr [rl_count]
        jnz     short rl_loop

        ; Update head location
        mov     ax, [rl_lba_lo]
        mov     dx, [rl_lba_hi]
        mov     [last_lba_lo], ax
        mov     [last_lba_hi], dx
rl_done_ok:
        ret

rl_not_ready:
        mov     al, ERR_NOT_READY
        jmp     set_error

rl_bad_sec:
        mov     al, ERR_SEC_NOT_FND
        jmp     set_error

rl_nd_err:
        cmp     al, ND_CHANGED
        je      short rl_media_chg
        cmp     al, ND_NOSESS
        je      short rl_media_chg
        cmp     al, ND_EJECTED
        je      short rl_ejected
        cmp     al, ND_TIMEOUT
        je      short rl_not_ready
        mov     al, ERR_READ_FAULT
        jmp     set_error

rl_media_chg:
        ; Drop dead session and reconnect immediately so retry works
        mov     word ptr [nd_session], 0
        mov     byte ptr [media_state], MEDIA_NONE
        mov     byte ptr [changed_latch], 1
        call    ensure_connected
        mov     al, ERR_DISK_CHANGE
        jmp     set_error

rl_ejected:
        mov     word ptr [nd_session], 0
        mov     byte ptr [media_state], MEDIA_EMPTY
        mov     byte ptr [changed_latch], 1
        mov     al, ERR_NOT_READY
        jmp     set_error
cmd_read_long endp

; Copy 1024 bytes from rx_udp_payload to normalized [rl_dst_seg:rl_dst_off]
; and advance [rl_dst_seg:rl_dst_off] by 1024 bytes.
copy_rx_to_dst proc near
        push    si
        push    di
        push    cx
        push    es

        ; Normalize destination pointer so DI < 16 (never crosses 64K)
        mov     di, [rl_dst_off]
        mov     ax, di
        mov     cl, 4
        shr     ax, cl
        add     ax, [rl_dst_seg]
        and     di, 000Fh
        mov     es, ax
        mov     [rl_dst_seg], ax
        mov     [rl_dst_off], di

        ; Source = rx_payload_off + 16 (skip 16-byte NetDrive v3 header)
        mov     si, [rx_payload_off]
        add     si, 16
        mov     cx, 512                         ; 512 words = 1024 bytes
        rep     movsw

        ; Advance destination by 1024 bytes (64 paragraphs)
        add     word ptr [rl_dst_seg], 64

        pop     es
        pop     cx
        pop     di
        pop     si
        ret
copy_rx_to_dst endp

; Convert Red Book MSF in DX:AX (AL=F, AH=S, DL=M) to LBA in DX:AX.
; Sets CF=1 if MSF < 00:02:00 (150 frames).
msf_to_lba proc near
        push    bx
        push    cx
        mov     bl, al                          ; F
        mov     bh, ah                          ; S
        ; M * 4500
        mov     al, dl
        xor     ah, ah
        mov     cx, 4500
        mul     cx                              ; DX:AX = M * 4500
        push    dx
        push    ax
        ; S * 75
        mov     al, bh
        xor     ah, ah
        mov     cx, 75
        mul     cx                              ; AX = S * 75 (<= 4425)
        pop     cx                              ; low of M*4500
        pop     dx                              ; high of M*4500
        add     ax, cx
        adc     dx, 0
        ; + F
        xor     bh, bh
        add     ax, bx
        adc     dx, 0
        ; - 150
        sub     ax, 150
        sbb     dx, 0
        pop     cx
        pop     bx
        ret
msf_to_lba endp

; Convert LBA in DX:AX to Red Book MSF in DX:AX (AL=F, AH=S, DL=M, DH=0).
lba_to_msf proc near
        push    bx
        push    cx
        add     ax, 150
        adc     dx, 0
        mov     cx, 75
        div     cx                              ; AX = total_sec, DX = F
        mov     bl, dl                          ; F
        xor     dx, dx
        mov     cx, 60
        div     cx                              ; AX = M, DX = S
        mov     bh, dl                          ; S
        mov     dl, al                          ; M
        xor     dh, dh
        mov     ax, bx                          ; AL=F, AH=S
        pop     cx
        pop     bx
        ret
lba_to_msf endp

; ============================================================================
; 6. NetDrive Session & Protocol Helpers
; ============================================================================

; Ensure packet driver is bound, ARP is resolved, and NetDrive session is open.
; Returns CF=0 on success (MEDIA_LOADED), CF=1 on failure.
ensure_connected proc near
        cmp     byte ptr [cfg_valid], 0
        je      short ec_fail
        cmp     byte ptr [media_state], MEDIA_LOADED
        jne     short ec_need
        cmp     word ptr [nd_session], 0
        jne     short ec_ok

ec_need:
        ; 1. Bind packet driver lazily if not bound yet
        cmp     byte ptr [pkt_bound], 0
        jne     short ec_have_pkt
        call    pkt_bind
        jc      short ec_fail

ec_have_pkt:
        ; 2. Resolve next-hop MAC via ARP
        call    arp_resolve
        jc      short ec_fail

        ; 3. Send NetDrive v3 Connect (optical, 512-byte blocks)
        call    nd_connect
        jc      short ec_fail

ec_ok:
        clc
        ret
ec_fail:
        stc
        ret
ensure_connected endp

; Probe media via op 9 (Media Status) if supported, else fallback to
; 1-block (512-byte) read at LBA 64 (CD sector 16, PVD).
; Returns AL = ND_OK / ND_CHANGED / ND_EJECTED / ND_NOSESS / ND_TIMEOUT / ND_FAIL.
probe_media proc near
        call    get_ticks
        mov     [last_probe_tick], ax

        cmp     byte ptr [media_state], MEDIA_EMPTY
        jne     short pm_loaded

        ; Empty slot: if we still hold a session on an op 9 server, poll op 9
        cmp     word ptr [nd_session], 0
        je      short pm_empty_reconn
        cmp     byte ptr [server_has_op9], 0
        je      short pm_empty_reconn
        call    nd_media_status
        cmp     al, ND_UNSUP
        je      short pm_empty_reconn
        cmp     al, ND_NOSESS
        jne     short pm_ret
        mov     word ptr [nd_session], 0

pm_empty_reconn:
        ; Try reconnecting in case a disc was loaded into an empty slot
        call    ensure_connected
        jc      short pm_still_empty
        mov     al, ND_CHANGED
        ret
pm_still_empty:
        mov     al, ND_OK
pm_ret:
        ret

pm_loaded:
        cmp     byte ptr [server_has_op9], 0
        je      short pm_read
        call    nd_media_status
        cmp     al, ND_UNSUP
        jne     short pm_ret
        ; Server does not support op 9 -> fall back to Phase 1 probe read

pm_read:
        mov     ax, 64                          ; LBA 64 = CD sector 16 (PVD)
        xor     dx, dx
        mov     cx, 1
        jmp     nd_read_blocks
probe_media endp

; Send NetDrive v3 op 9 (Media Status) for the current session.
; Returns AL = ND_OK / ND_CHANGED / ND_EJECTED / ND_NOSESS / ND_TIMEOUT / ND_UNSUP / ND_FAIL.
nd_media_status proc near
        push    si
        push    di
        push    bx
        push    cx
        push    dx

        inc     word ptr [nd_seq]

        mov     di, offset tx_buf + 42
        mov     word ptr [di+0], 3              ; version = 3
        mov     ax, [nd_session]
        mov     [di+2], ax                      ; session
        mov     ax, [nd_seq]
        mov     [di+4], ax                      ; sequence
        mov     byte ptr [di+6], 9              ; op = 9 (Media Status)
        mov     byte ptr [di+7], 0              ; result = 0
        mov     word ptr [di+8], 0
        mov     word ptr [di+10], 0
        mov     word ptr [di+12], 0
        mov     word ptr [di+14], 0

        mov     cx, 16
        mov     bl, 9                           ; expected op = 9
        call    udp_transact
        jnc     short ndm_got_rx
        jmp     ndm_timeout
ndm_got_rx:

        mov     si, [rx_payload_off]
        cmp     byte ptr [si+7], 0
        jne     short ndm_srv_fail

        ; Verify payload length >= 16 header + 10 status = 26 bytes
        cmp     word ptr [rx_payload_len], 26
        jae     short ndm_len_ok
        jmp     ndm_fail
ndm_len_ok:

        mov     ax, [si+16]                     ; generation lo
        mov     dx, [si+18]                     ; generation hi
        mov     bx, [si+20]                     ; flags (bit 0 = loaded)

        test    bx, 0001h
        jnz     short ndm_is_loaded

        ; Server reports slot empty / ejected
        mov     [reported_gen_lo], ax
        mov     [reported_gen_hi], dx
        mov     byte ptr [gen_valid], 1
        cmp     byte ptr [media_state], MEDIA_EMPTY
        je      short ndm_ok
        mov     al, ND_EJECTED
        jmp     short ndm_ret

ndm_is_loaded:
        cmp     byte ptr [media_state], MEDIA_EMPTY
        jne     short ndm_chk_gen
        ; Transitioned from EMPTY -> LOADED
        mov     [reported_gen_lo], ax
        mov     [reported_gen_hi], dx
        mov     byte ptr [gen_valid], 1
        mov     al, ND_CHANGED
        jmp     short ndm_ret

ndm_chk_gen:
        cmp     byte ptr [gen_valid], 0
        je      short ndm_store_ok
        cmp     ax, [reported_gen_lo]
        jne     short ndm_gen_chg
        cmp     dx, [reported_gen_hi]
        jne     short ndm_gen_chg
        jmp     short ndm_ok

ndm_gen_chg:
        mov     [reported_gen_lo], ax
        mov     [reported_gen_hi], dx
        mov     al, ND_CHANGED
        jmp     short ndm_ret

ndm_store_ok:
        mov     [reported_gen_lo], ax
        mov     [reported_gen_hi], dx
        mov     byte ptr [gen_valid], 1
ndm_ok:
        mov     al, ND_OK
        jmp     short ndm_ret

ndm_srv_fail:
        add     si, 16
        mov     di, offset str_unsup
        mov     cx, 8                           ; "unsuppor"
        call    mem_eq
        je      short ndm_unsup

        mov     di, offset str_no_sess
        mov     cx, 7                           ; "no such"
        call    mem_eq
        je      short ndm_nosess

ndm_fail:
        mov     al, ND_FAIL
        jmp     short ndm_ret
ndm_timeout:
        mov     al, ND_TIMEOUT
        jmp     short ndm_ret
ndm_unsup:
        mov     byte ptr [server_has_op9], 0
        mov     al, ND_UNSUP
        jmp     short ndm_ret
ndm_nosess:
        mov     al, ND_NOSESS

ndm_ret:
        pop     dx
        pop     cx
        pop     bx
        pop     di
        pop     si
        ret
nd_media_status endp

; Send NetDrive v3 Connect request. Returns CF=0 on success, CF=1 on failure.
nd_connect proc near
        push    si
        push    di
        push    cx

        inc     word ptr [nd_seq]

        ; Build NetDrive payload at tx_buf + 42 (after Eth14 + IP20 + UDP8)
        mov     di, offset tx_buf + 42
        push    cs
        pop     es

        ; 16-byte v3 header
        mov     word ptr [di+0], 3              ; version = 3
        mov     word ptr [di+2], 0              ; session = 0
        mov     ax, [nd_seq]
        mov     [di+4], ax                      ; sequence
        mov     byte ptr [di+6], 1              ; op = 1 (Connect)
        mov     byte ptr [di+7], 0              ; result = 0
        mov     word ptr [di+8], 0              ; start_lba lo
        mov     word ptr [di+10], 0             ; start_lba hi
        mov     word ptr [di+12], 0             ; count
        mov     word ptr [di+14], 0             ; cmd_ext
        add     di, 16

        ; Client MAC (6 bytes)
        mov     si, offset our_mac
        mov     cx, 6
        rep     movsb

        ; Client type = 2 (optical), block size = 512
        mov     word ptr [di+0], 2
        mov     word ptr [di+2], 512
        add     di, 4

        ; OS string (40 bytes, zero-padded)
        push    di
        xor     al, al
        mov     cx, 40
        rep     stosb
        pop     di
        push    di
        mov     si, offset os_ident
        mov     cx, 12
        rep     movsb
        pop     di
        add     di, 40

        ; Image / slot name (null-terminated)
        mov     si, offset cfg_slot_name
ndc_copy_name:
        lodsb
        stosb
        or      al, al
        jnz     short ndc_copy_name

        ; Payload length = DI - (tx_buf + 42)
        mov     cx, di
        sub     cx, offset tx_buf + 42
        mov     bl, 1                           ; expected op = 1
        call    udp_transact
        jc      short ndc_fail

        ; Check NetDrive result code at [rx_payload_off + 7]
        mov     si, [rx_payload_off]
        cmp     byte ptr [si+7], 0
        jne     short ndc_srv_err

        ; Verify reply has optical payload (>= 16 + 22 = 38 bytes)
        cmp     word ptr [rx_payload_len], 38
        jb      short ndc_fail

        ; Save session ID and 2048-byte sector count (offset 16 + 6 = 22)
        mov     ax, [si+2]
        mov     [nd_session], ax
        mov     ax, [si+22]
        mov     dx, [si+24]
        mov     [vol_sec_lo], ax
        mov     [vol_sec_hi], dx
        mov     byte ptr [media_state], MEDIA_LOADED
        mov     byte ptr [gen_valid], 0
        mov     word ptr [reported_gen_lo], 0
        mov     word ptr [reported_gen_hi], 0
        call    get_ticks
        mov     [last_probe_tick], ax

        ; Query initial generation via op 9 if server supports it
        cmp     byte ptr [server_has_op9], 0
        je      short ndc_done_ok
        call    nd_media_status
ndc_done_ok:
        pop     cx
        pop     di
        pop     si
        clc
        ret

ndc_srv_err:
        ; Check if server said "slot ... is empty" -> mark MEDIA_EMPTY
        mov     byte ptr [media_state], MEDIA_EMPTY
ndc_fail:
        pop     cx
        pop     di
        pop     si
        stc
        ret
nd_connect endp

; Send NetDrive v3 Read (op 3) for DX:AX = start 512-byte LBA, CX = block count (1 or 2).
; Returns AL = ND_OK / ND_TIMEOUT / ND_CHANGED / ND_EJECTED / ND_NOSESS / ND_FAIL.
nd_read_blocks proc near
        push    si
        push    di
        push    bx
        push    cx

        inc     word ptr [nd_seq]

        mov     di, offset tx_buf + 42
        mov     word ptr [di+0], 3              ; version = 3
        mov     bx, [nd_session]
        mov     [di+2], bx                      ; session
        mov     bx, [nd_seq]
        mov     [di+4], bx                      ; sequence
        mov     byte ptr [di+6], 3              ; op = 3 (Read)
        mov     byte ptr [di+7], 0              ; result = 0
        mov     [di+8], ax                      ; start_lba lo
        mov     [di+10], dx                     ; start_lba hi
        mov     [di+12], cx                     ; count
        mov     word ptr [di+14], 0             ; cmd_ext
        ; 6-byte v3 read hint (all zeros -> disable read-ahead)
        mov     word ptr [di+16], 0
        mov     word ptr [di+18], 0
        mov     word ptr [di+20], 0

        push    cx                              ; save block count
        mov     cx, 22                          ; 16 header + 6 hint
        mov     bl, 3                           ; expected op = 3
        call    udp_transact
        pop     cx
        jc      short ndr_timeout

        mov     si, [rx_payload_off]
        cmp     byte ptr [si+7], 0
        jne     short ndr_srv_fail

        ; Verify payload length >= 16 + cx*512
        mov     ax, cx
        mov     cl, 9
        shl     ax, cl                          ; cx * 512 (cx is 1 or 2 -> 512 or 1024)
        add     ax, 16
        cmp     word ptr [rx_payload_len], ax
        jb      short ndr_fail

        mov     al, ND_OK
        jmp     short ndr_ret

ndr_srv_fail:
        ; Inspect error text at [si+16]
        add     si, 16
        mov     di, offset str_med_chg
        mov     cx, 8                           ; "medium c"
        call    mem_eq
        je      short ndr_changed

        mov     di, offset str_med_ej
        mov     cx, 8                           ; "medium e"
        call    mem_eq
        je      short ndr_ejected

        mov     di, offset str_no_sess
        mov     cx, 7                           ; "no such"
        call    mem_eq
        je      short ndr_nosess

ndr_fail:
        mov     al, ND_FAIL
        jmp     short ndr_ret
ndr_timeout:
        mov     al, ND_TIMEOUT
        jmp     short ndr_ret
ndr_changed:
        mov     al, ND_CHANGED
        jmp     short ndr_ret
ndr_ejected:
        mov     al, ND_EJECTED
        jmp     short ndr_ret
ndr_nosess:
        mov     al, ND_NOSESS

ndr_ret:
        pop     cx
        pop     bx
        pop     di
        pop     si
        ret
nd_read_blocks endp

; Best-effort NetDrive Disconnect (op 2)
nd_disconnect proc near
        cmp     word ptr [nd_session], 0
        je      short ndd_done
        cmp     byte ptr [pkt_bound], 0
        je      short ndd_clear

        inc     word ptr [nd_seq]
        mov     di, offset tx_buf + 42
        mov     word ptr [di+0], 3
        mov     ax, [nd_session]
        mov     [di+2], ax
        mov     ax, [nd_seq]
        mov     [di+4], ax
        mov     byte ptr [di+6], 2              ; op = 2 (Disconnect)
        mov     byte ptr [di+7], 0
        mov     word ptr [di+8], 0
        mov     word ptr [di+10], 0
        mov     word ptr [di+12], 0
        mov     word ptr [di+14], 0
        mov     cx, 16
        call    send_udp_frame

ndd_clear:
        mov     word ptr [nd_session], 0
ndd_done:
        ret
nd_disconnect endp

; Compare CX bytes at DS:SI and DS:DI. ZF=1 if equal. Preserves SI, CX.
mem_eq proc near
        push    si
        push    di
        push    cx
        push    es
        push    ds
        pop     es
        repe    cmpsb
        pop     es
        pop     cx
        pop     di
        pop     si
        ret
mem_eq endp

; ============================================================================
; 7. UDP / IPv4 / ARP / Ethernet Framing & Wait Loop (ALWAYS STI!)
; ============================================================================

; Build IPv4 + UDP + Ethernet headers around payload at tx_buf+42 (len CX)
; and transmit with retries, waiting for a matching NetDrive reply (op in BL,
; sequence == [nd_seq]).
; Returns CF=0 on match (sets rx_payload_off, rx_payload_len), CF=1 on timeout.
udp_transact proc near
        push    dx
        push    si
        push    di

        mov     [ut_pay_len], cx
        mov     [ut_exp_op], bl

        mov     al, [cfg_retries]
        mov     [ut_tries_left], al
        mov     ax, [cfg_ticks]
        mov     [ut_wait_ticks], ax

ut_retry:
        ; Reset RX state before sending
        cli
        mov     byte ptr [rx_ready], 0
        mov     byte ptr [rx_busy], 0
        mov     byte ptr [wait_mode], WAIT_UDP
        sti

        mov     cx, [ut_pay_len]
        call    send_udp_frame
        jc      short ut_next_try

        ; Wait for reply with interrupts ENABLED (STI)
        call    get_ticks
        mov     [wait_start], ax

ut_wait_loop:
        sti                                     ; CRITICAL: keep IF=1 in wait loop!

        ; Handle any incoming ARP request for our IP while waiting
        cmp     byte ptr [arp_req_flag], 0
        je      short ut_chk_rx
        call    send_arp_reply

ut_chk_rx:
        cmp     byte ptr [rx_ready], 1
        jne     short ut_chk_time

        ; Validate IPv4 + UDP + NetDrive header in rx_buf
        call    validate_udp_reply
        jnc     short ut_got_it

        ; Not our reply (e.g. stale seq or op 128 read-ahead): arm RX again
        cli
        mov     byte ptr [rx_ready], 0
        mov     byte ptr [rx_busy], 0
        sti

ut_chk_time:
        call    get_ticks
        sub     ax, [wait_start]
        cmp     ax, [ut_wait_ticks]
        jb      short ut_wait_loop

ut_next_try:
        dec     byte ptr [ut_tries_left]
        jz      short ut_fail
        ; Double timeout after first 2 tries (cap at 36 ticks ~ 2s)
        mov     al, [cfg_retries]
        sub     al, [ut_tries_left]
        cmp     al, 2
        jne     short ut_retry
        shl     word ptr [ut_wait_ticks], 1
        jmp     short ut_retry

ut_got_it:
        cli
        mov     byte ptr [wait_mode], WAIT_NONE
        sti
        pop     di
        pop     si
        pop     dx
        clc
        ret

ut_fail:
        cli
        mov     byte ptr [wait_mode], WAIT_NONE
        sti
        pop     di
        pop     si
        pop     dx
        stc
        ret
udp_transact endp

; Validate rx_buf as IPv4 UDP packet from server matching nd_seq and ut_exp_op.
; Returns CF=0 if matched (sets rx_payload_off, rx_payload_len), CF=1 otherwise.
validate_udp_reply proc near
        push    bx
        push    cx
        push    dx
        push    si

        cmp     word ptr [rx_len], 42 + 16
        jb      short vur_no

        ; IPv4 version/IHL at rx_buf+14
        mov     al, [rx_buf + 14]
        mov     ah, al
        and     ah, 0F0h
        cmp     ah, 40h
        jne     short vur_no
        and     ax, 000Fh
        shl     ax, 1
        shl     ax, 1                           ; AX = IP header len (usually 20)
        cmp     ax, 20
        jb      short vur_no
        mov     bx, ax                          ; BX = IHL

        ; UDP header starts at SI = rx_buf + 14 + IHL
        mov     si, offset rx_buf + 14
        add     si, bx

        ; Verify UDP length
        mov     ax, [si+4]                      ; big-endian UDP length
        xchg    al, ah
        cmp     ax, 8 + 16                      ; at least UDP hdr + NetDrive v3 hdr
        jb      short vur_no
        sub     ax, 8
        mov     [rx_payload_len], ax

        ; Verify rx_len >= 14 + IHL + 8 + payload_len
        mov     cx, bx
        add     cx, 14 + 8
        add     cx, ax
        cmp     cx, [rx_len]
        ja      short vur_no

        ; Verify UDP checksum if non-zero
        cmp     word ptr [si+6], 0
        je      short vur_ck_ok
        mov     cx, ax
        add     cx, 8                           ; UDP total length
        push    si
        call    udp_checksum_rx
        pop     si
        cmp     ax, 0                           ; valid ones-complement sum -> 0
        jne     short vur_no

vur_ck_ok:
        ; NetDrive header at SI + 8
        add     si, 8
        mov     [rx_payload_off], si

        ; Check sequence number & op
        mov     ax, [nd_seq]
        cmp     [si+4], ax
        jne     short vur_no
        mov     al, [ut_exp_op]
        cmp     [si+6], al
        jne     short vur_no

        ; If op != 1 (Connect), also check session ID
        cmp     al, 1
        je      short vur_yes
        mov     ax, [nd_session]
        cmp     [si+2], ax
        jne     short vur_no

vur_yes:
        pop     si
        pop     dx
        pop     cx
        pop     bx
        clc
        ret
vur_no:
        pop     si
        pop     dx
        pop     cx
        pop     bx
        stc
        ret
validate_udp_reply endp

; Build Ethernet + IPv4 + UDP headers around payload at tx_buf+42 (len CX) and send.
send_udp_frame proc near
        push    ax
        push    bx
        push    cx
        push    dx
        push    si
        push    di
        push    es

        push    cs
        pop     es

        mov     bx, cx                          ; BX = UDP payload length

        ; --- Ethernet header (14 bytes at tx_buf+0) ---
        mov     di, offset tx_buf
        mov     si, offset next_hop_mac
        mov     cx, 6
        rep     movsb
        mov     si, offset our_mac
        mov     cx, 6
        rep     movsb
        mov     byte ptr [di+0], 08h            ; EtherType 0800h (IPv4)
        mov     byte ptr [di+1], 00h

        ; --- IPv4 header (20 bytes at tx_buf+14) ---
        mov     di, offset tx_buf + 14
        mov     byte ptr [di+0], 45h            ; ver=4, IHL=5 (20 bytes)
        mov     byte ptr [di+1], 00h            ; DSCP/ECN
        mov     ax, bx
        add     ax, 28                          ; 20 IP + 8 UDP + payload
        xchg    al, ah
        mov     [di+2], ax                      ; total length (BE)
        inc     word ptr [ip_id]
        mov     ax, [ip_id]
        xchg    al, ah
        mov     [di+4], ax                      ; ID (BE)
        mov     word ptr [di+6], 0040h          ; DF flag (4000h BE -> 40h, 00h)
        mov     byte ptr [di+8], 64             ; TTL
        mov     byte ptr [di+9], 17             ; Protocol = UDP
        mov     word ptr [di+10], 0             ; header checksum placeholder

        ; Src IP = local_ip, Dst IP = server_ip
        mov     si, offset cfg_local_ip
        mov     ax, [si]
        mov     [di+12], ax
        mov     ax, [si+2]
        mov     [di+14], ax
        mov     si, offset cfg_server_ip
        mov     ax, [si]
        mov     [di+16], ax
        mov     ax, [si+2]
        mov     [di+18], ax

        ; Compute IPv4 header checksum
        mov     si, di
        mov     cx, 20
        xor     ax, ax
        xor     dx, dx
        call    ip_cksum_add
        call    ip_cksum_finish
        mov     [di+10], ax

        ; --- UDP header (8 bytes at tx_buf+34) ---
        mov     di, offset tx_buf + 34
        mov     ax, [cfg_local_port]
        xchg    al, ah
        mov     [di+0], ax                      ; src port (BE)
        mov     ax, [cfg_server_port]
        xchg    al, ah
        mov     [di+2], ax                      ; dst port (BE)
        mov     ax, bx
        add     ax, 8                           ; UDP len = 8 + payload
        push    ax                              ; save host-order UDP len
        xchg    al, ah
        mov     [di+4], ax                      ; UDP length (BE)
        mov     word ptr [di+6], 0              ; checksum placeholder

        ; Compute UDP checksum (pseudo-header + UDP header + payload)
        pop     cx                              ; CX = host-order UDP len
        mov     si, offset tx_buf + 14 + 12     ; src IP + dst IP (8 bytes)
        xor     ax, ax
        xor     dx, dx
        push    cx
        mov     cx, 8
        call    ip_cksum_add
        pop     cx
        ; Add protocol (0, 17 -> little-endian 1100h) + UDP len (BE)
        add     ax, 1100h
        adc     dx, 0
        mov     si, cx
        xchg    si, ax                          ; save ax in si? easier via stack:
        xchg    si, ax
        push    ax
        mov     ax, cx
        xchg    al, ah                          ; BE UDP len
        pop     si                              ; old ax
        add     ax, si
        adc     dx, 0
        ; Add UDP header + payload
        mov     si, offset tx_buf + 34
        call    ip_cksum_add
        call    ip_cksum_finish
        cmp     ax, 0
        jne     short suf_ck_nz
        mov     ax, 0FFFFh                      ; UDP checksum 0 -> FFFFh
suf_ck_nz:
        mov     [di+6], ax

        ; Total Ethernet frame length = 14 + 20 + 8 + payload
        mov     cx, bx
        add     cx, 42
        cmp     cx, 60
        jae     short suf_send
        ; Pad short frame to 60 bytes
        mov     di, offset tx_buf
        add     di, cx
        push    cx
        mov     ax, 60
        sub     ax, cx
        mov     cx, ax
        xor     al, al
        rep     stosb
        pop     cx
        mov     cx, 60

suf_send:
        mov     si, offset tx_buf
        mov     ah, 4                           ; send_pkt
        call    pkt_call

        pop     es
        pop     di
        pop     si
        pop     dx
        pop     cx
        pop     bx
        pop     ax
        ret
send_udp_frame endp

; Verify UDP checksum of received packet. SI = UDP header in rx_buf, CX = UDP len.
; Returns AX = 0 if valid.
udp_checksum_rx proc near
        push    si
        push    cx
        push    dx
        push    bx

        mov     bx, si                          ; save UDP header ptr
        xor     ax, ax
        xor     dx, dx
        ; Pseudo-header: src IP + dst IP at rx_buf + 14 + 12 (8 bytes)
        mov     si, offset rx_buf + 14 + 12
        push    cx
        mov     cx, 8
        call    ip_cksum_add
        pop     cx
        ; Protocol 17 (BE 00 11 -> LE 1100h)
        add     ax, 1100h
        adc     dx, 0
        ; UDP length (BE)
        push    ax
        mov     ax, cx
        xchg    al, ah
        pop     si
        add     ax, si
        adc     dx, 0
        ; UDP header + payload
        mov     si, bx
        call    ip_cksum_add
        call    ip_cksum_finish

        pop     bx
        pop     dx
        pop     cx
        pop     si
        ret
udp_checksum_rx endp

; Accumulate CX bytes at DS:SI into 32-bit ones-complement sum DX:AX.
ip_cksum_add proc near
        push    bx
        push    cx
        push    si
ica_loop:
        cmp     cx, 2
        jb      short ica_odd
        add     ax, [si]
        adc     dx, 0
        add     si, 2
        sub     cx, 2
        jmp     short ica_loop
ica_odd:
        cmp     cx, 1
        jne     short ica_done
        mov     bl, [si]
        xor     bh, bh
        add     ax, bx
        adc     dx, 0
ica_done:
        pop     si
        pop     cx
        pop     bx
        ret
ip_cksum_add endp

; Fold DX:AX into 16-bit ones-complement checksum in AX.
ip_cksum_finish proc near
        add     ax, dx
        adc     ax, 0
        adc     ax, 0
        not     ax
        ret
ip_cksum_finish endp

; ============================================================================
; 8. ARP Resolution (2-entry cache + ARP reply to incoming requests)
; ============================================================================

; Determine next_hop_ip and resolve its MAC into next_hop_mac.
; Returns CF=0 on success, CF=1 on failure.
arp_resolve proc near
        push    ax
        push    bx
        push    cx
        push    si
        push    di
        push    es

        push    cs
        pop     es

        ; Choose next_hop_ip: if gateway==0 or (server&mask)==(local&mask), use server
        mov     ax, word ptr [cfg_gw_ip]
        or      ax, word ptr [cfg_gw_ip+2]
        jz      short ar_use_srv

        mov     ax, word ptr [cfg_server_ip]
        xor     ax, word ptr [cfg_local_ip]
        and     ax, word ptr [cfg_netmask]
        jnz     short ar_use_gw
        mov     ax, word ptr [cfg_server_ip+2]
        xor     ax, word ptr [cfg_local_ip+2]
        and     ax, word ptr [cfg_netmask+2]
        jnz     short ar_use_gw

ar_use_srv:
        mov     si, offset cfg_server_ip
        jmp     short ar_set_nh
ar_use_gw:
        mov     si, offset cfg_gw_ip
ar_set_nh:
        mov     di, offset next_hop_ip
        movsw
        movsw

        ; Check 2-entry ARP cache
        mov     bx, offset arp_cache
        call    arp_cache_lookup
        jc      short ar_try1
        jmp     ar_ok
ar_try1:
        mov     bx, offset arp_cache + 11
        call    arp_cache_lookup
        jc      short ar_miss
        jmp     ar_ok
ar_miss:

        ; Not in cache: send ARP request with retries
        mov     al, [cfg_retries]
        mov     [ut_tries_left], al

ar_retry:
        cli
        mov     byte ptr [rx_ready], 0
        mov     byte ptr [rx_busy], 0
        mov     byte ptr [wait_mode], WAIT_ARP
        sti

        call    send_arp_request
        jc      short ar_next

        call    get_ticks
        mov     [wait_start], ax

ar_wait:
        sti                                     ; CRITICAL: IF=1 in wait loop!
        cmp     byte ptr [rx_ready], 1
        je      short ar_got
        call    get_ticks
        sub     ax, [wait_start]
        cmp     ax, [cfg_ticks]
        jb      short ar_wait

ar_next:
        dec     byte ptr [ut_tries_left]
        jnz     short ar_retry

        cli
        mov     byte ptr [wait_mode], WAIT_NONE
        sti
        pop     es
        pop     di
        pop     si
        pop     cx
        pop     bx
        pop     ax
        stc
        ret

ar_got:
        cli
        mov     byte ptr [wait_mode], WAIT_NONE
        sti

        ; Copy sender MAC from ARP reply (rx_buf + 14 + 8 = rx_buf + 22)
        mov     si, offset rx_buf + 22
        mov     di, offset next_hop_mac
        mov     cx, 6
        rep     movsb

        ; Store in ARP cache slot (slot 0 for server, slot 1 for gateway)
        mov     di, offset arp_cache
        mov     ax, word ptr [next_hop_ip]
        cmp     ax, word ptr [cfg_server_ip]
        jne     short ar_slot1
        mov     ax, word ptr [next_hop_ip+2]
        cmp     ax, word ptr [cfg_server_ip+2]
        je      short ar_store
ar_slot1:
        mov     di, offset arp_cache + 11
ar_store:
        mov     byte ptr [di], 1                ; valid
        inc     di
        mov     si, offset next_hop_ip
        movsw
        movsw
        mov     si, offset next_hop_mac
        mov     cx, 6
        rep     movsb

ar_ok:
        pop     es
        pop     di
        pop     si
        pop     cx
        pop     bx
        pop     ax
        clc
        ret
arp_resolve endp

; Check ARP cache entry at DS:BX (1 valid + 4 IP + 6 MAC).
; If valid & matches next_hop_ip, copy MAC to next_hop_mac and return CF=0.
arp_cache_lookup proc near
        cmp     byte ptr [bx], 0
        je      short acl_miss
        mov     ax, [bx+1]
        cmp     ax, word ptr [next_hop_ip]
        jne     short acl_miss
        mov     ax, [bx+3]
        cmp     ax, word ptr [next_hop_ip+2]
        jne     short acl_miss
        mov     si, bx
        add     si, 5
        mov     di, offset next_hop_mac
        mov     cx, 6
        rep     movsb
        clc
        ret
acl_miss:
        stc
        ret
arp_cache_lookup endp

; Build and send a 60-byte Ethernet ARP request for next_hop_ip.
send_arp_request proc near
        push    di
        push    si
        push    cx
        push    es
        push    cs
        pop     es

        mov     di, offset tx_buf
        ; Dst MAC = FF:FF:FF:FF:FF:FF
        mov     al, 0FFh
        mov     cx, 6
        rep     stosb
        ; Src MAC = our_mac
        mov     si, offset our_mac
        mov     cx, 6
        rep     movsb
        ; EtherType = 0806h (ARP)
        mov     byte ptr [di+0], 08h
        mov     byte ptr [di+1], 06h
        add     di, 2
        ; ARP header: HTYPE=1, PTYPE=0800h, HLEN=6, PLEN=4, OPER=1 (request)
        mov     word ptr [di+0], 0100h
        mov     word ptr [di+2], 0008h
        mov     byte ptr [di+4], 6
        mov     byte ptr [di+5], 4
        mov     word ptr [di+6], 0100h          ; opcode 1 (BE)
        add     di, 8
        ; Sender MAC + IP
        mov     si, offset our_mac
        mov     cx, 6
        rep     movsb
        mov     si, offset cfg_local_ip
        movsw
        movsw
        ; Target MAC (zeros) + IP (next_hop_ip)
        xor     al, al
        mov     cx, 6
        rep     stosb
        mov     si, offset next_hop_ip
        movsw
        movsw
        ; Zero pad to 60 bytes (18 bytes)
        xor     al, al
        mov     cx, 18
        rep     stosb

        mov     si, offset tx_buf
        mov     cx, 60
        mov     ah, 4                           ; send_pkt
        call    pkt_call

        pop     es
        pop     cx
        pop     si
        pop     di
        ret
send_arp_request endp

; Send ARP reply to pending incoming ARP request (arp_req_mac/arp_req_ip).
send_arp_reply proc near
        push    ax
        push    cx
        push    si
        push    di
        push    es
        push    cs
        pop     es

        mov     byte ptr [arp_req_flag], 0
        ; Use scratch at tx_buf + 256 so we don't clobber an active TX frame
        mov     di, offset tx_buf + 256
        mov     si, offset arp_req_mac
        mov     cx, 6
        rep     movsb
        mov     si, offset our_mac
        mov     cx, 6
        rep     movsb
        mov     byte ptr [di+0], 08h
        mov     byte ptr [di+1], 06h
        add     di, 2
        mov     word ptr [di+0], 0100h
        mov     word ptr [di+2], 0008h
        mov     byte ptr [di+4], 6
        mov     byte ptr [di+5], 4
        mov     word ptr [di+6], 0200h          ; opcode 2 (reply, BE)
        add     di, 8
        mov     si, offset our_mac
        mov     cx, 6
        rep     movsb
        mov     si, offset cfg_local_ip
        movsw
        movsw
        mov     si, offset arp_req_mac
        mov     cx, 6
        rep     movsb
        mov     si, offset arp_req_ip
        movsw
        movsw
        xor     al, al
        mov     cx, 18
        rep     stosb

        mov     si, offset tx_buf + 256
        mov     cx, 60
        mov     ah, 4
        call    pkt_call

        pop     es
        pop     di
        pop     si
        pop     cx
        pop     ax
        ret
send_arp_reply endp

; ============================================================================
; 9. Crynwr Packet Driver Binding & Receive Callback
; ============================================================================

; Find and bind the Crynwr packet driver lazily. Returns CF=0 on success.
pkt_bind proc near
        push    ax
        push    bx
        push    cx
        push    dx
        push    si
        push    di
        push    es

        mov     al, [cfg_pkt_int]
        cmp     al, 0
        jne     short pb_check_one

        ; Scan interrupts 60h..80h for "PKT DRVR" signature at handler+3
        mov     al, 60h
pb_scan:
        call    pkt_check_sig
        jnc     short pb_found
        inc     al
        cmp     al, 81h
        jb      short pb_scan
        jmp     short pb_fail

pb_check_one:
        call    pkt_check_sig
        jc      short pb_fail

pb_found:
        mov     byte ptr [pkt_int_patch], al
        mov     [cfg_pkt_int], al

        ; driver_info (AH=1, AL=FFh) - clobbers DS:SI with driver name!
        push    ds
        mov     ax, 01FFh
        call    pkt_call
        pop     ds
        jc      short pb_fail
        mov     [pkt_class], ch

        ; access_type for IPv4 (0800h)
        mov     ah, 2
        mov     al, [pkt_class]
        mov     bx, 0FFFFh
        xor     dl, dl
        mov     si, offset eth_type_ip
        mov     cx, 2
        push    cs
        pop     es
        mov     di, offset pkt_receiver
        call    pkt_call
        jc      short pb_fail
        mov     [handle_ip], ax

        ; access_type for ARP (0806h)
        mov     ah, 2
        mov     al, [pkt_class]
        mov     bx, 0FFFFh
        xor     dl, dl
        mov     si, offset eth_type_arp
        mov     cx, 2
        push    cs
        pop     es
        mov     di, offset pkt_receiver
        call    pkt_call
        jc      short pb_fail
        mov     [handle_arp], ax

        ; get_address (AH=6) using IP handle
        mov     ah, 6
        mov     bx, [handle_ip]
        push    cs
        pop     es
        mov     di, offset our_mac
        mov     cx, 6
        call    pkt_call
        jc      short pb_fail

        mov     byte ptr [pkt_bound], 1
        pop     es
        pop     di
        pop     si
        pop     dx
        pop     cx
        pop     bx
        pop     ax
        clc
        ret

pb_fail:
        pop     es
        pop     di
        pop     si
        pop     dx
        pop     cx
        pop     bx
        pop     ax
        stc
        ret
pkt_bind endp

; Check if interrupt AL has "PKT DRVR" at offset 3 of its handler.
; Reads IVT directly at segment 0000h (never calls DOS INT 21h!).
; Returns CF=0 if found, CF=1 otherwise. Preserves AL.
pkt_check_sig proc near
        push    ax
        push    bx
        push    cx
        push    si
        push    di
        push    es

        xor     ah, ah
        mov     bx, ax
        shl     bx, 1
        shl     bx, 1                           ; BX = int_num * 4
        xor     ax, ax
        mov     es, ax
        mov     di, es:[bx]                     ; handler offset
        mov     ax, es:[bx+2]                   ; handler segment
        mov     cx, ax
        or      cx, di
        jz      short pcs_no
        mov     es, ax
        add     di, 3
        mov     si, offset pkt_sig
        mov     cx, 8
        repe    cmpsb
        jne     short pcs_no

        pop     es
        pop     di
        pop     si
        pop     cx
        pop     bx
        pop     ax
        clc
        ret
pcs_no:
        pop     es
        pop     di
        pop     si
        pop     cx
        pop     bx
        pop     ax
        stc
        ret
pkt_check_sig endp

; Invoke the bound packet driver interrupt (patched at bind time).
pkt_call proc near
        db      0CDh                            ; INT imm8
pkt_int_patch:
        db      60h
        ret
pkt_call endp

; Packet driver receive upcall (called from NIC IRQ!).
; AX=0: request buffer of CX bytes -> return ES:DI (or 0:0 to drop)
; AX=1: copy complete (DS:SI=buf, CX=len)
pkt_receiver proc far
        cmp     ax, 0
        je      short pr_alloc
        cmp     ax, 1
        je      short pr_done
        ret

pr_alloc:
        push    ds
        push    cs
        pop     ds
        cmp     byte ptr [rx_busy], 0
        jne     short pr_drop
        cmp     byte ptr [rx_ready], 0
        jne     short pr_drop
        cmp     cx, 14
        jb      short pr_drop
        cmp     cx, RX_BUF_SIZE
        ja      short pr_drop

        mov     byte ptr [rx_busy], 1
        mov     [rx_len], cx
        push    cs
        pop     es
        mov     di, offset rx_buf
        pop     ds
        ret

pr_drop:
        xor     di, di
        mov     es, di
        pop     ds
        ret

pr_done:
        push    ax
        push    bx
        push    cx
        push    si
        push    di
        push    ds
        push    es

        push    cs
        pop     ds
        push    cs
        pop     es
        cld

        ; Check EtherType at rx_buf+12
        mov     ax, word ptr [rx_buf + 12]
        cmp     ax, 0608h                       ; ARP (0806h BE -> 0608h LE)
        je      short pr_arp
        cmp     ax, 0008h                       ; IPv4 (0800h BE -> 0008h LE)
        je      short pr_ip
        jmp     pr_discard

pr_arp_disc:
        jmp     pr_discard

pr_arp:
        cmp     word ptr [rx_len], 42
        jb      short pr_arp_disc
        ; Check if ARP request (opcode 0001h BE -> 0100h LE) for our IP
        cmp     word ptr [rx_buf + 20], 0100h
        jne     short pr_arp_rep
        mov     ax, word ptr [rx_buf + 38]      ; target IP lo
        cmp     ax, word ptr [cfg_local_ip]
        jne     short pr_arp_disc
        mov     ax, word ptr [rx_buf + 40]      ; target IP hi
        cmp     ax, word ptr [cfg_local_ip+2]
        jne     short pr_arp_disc
        ; Save sender MAC/IP for main loop to reply
        mov     si, offset rx_buf + 22
        mov     di, offset arp_req_mac
        mov     cx, 6
        rep     movsb
        mov     si, offset rx_buf + 28
        mov     di, offset arp_req_ip
        movsw
        movsw
        mov     byte ptr [arp_req_flag], 1
        jmp     short pr_arp_disc

pr_arp_rep:
        cmp     byte ptr [wait_mode], WAIT_ARP
        jne     short pr_arp_disc
        cmp     word ptr [rx_buf + 20], 0200h   ; ARP reply (0002h BE)
        jne     short pr_arp_disc
        mov     ax, word ptr [rx_buf + 28]      ; sender IP lo
        cmp     ax, word ptr [next_hop_ip]
        jne     short pr_arp_disc
        mov     ax, word ptr [rx_buf + 30]      ; sender IP hi
        cmp     ax, word ptr [next_hop_ip+2]
        jne     short pr_arp_disc
        jmp     pr_accept

pr_ip:
        cmp     byte ptr [wait_mode], WAIT_UDP
        jne     short pr_discard
        cmp     word ptr [rx_len], 42
        jb      short pr_discard
        ; Protocol == 17 (UDP) at rx_buf+23
        cmp     byte ptr [rx_buf + 23], 17
        jne     short pr_discard
        ; Source IP == cfg_server_ip at rx_buf+26
        mov     ax, word ptr [rx_buf + 26]
        cmp     ax, word ptr [cfg_server_ip]
        jne     short pr_discard
        mov     ax, word ptr [rx_buf + 28]
        cmp     ax, word ptr [cfg_server_ip+2]
        jne     short pr_discard
        ; Dest IP == cfg_local_ip at rx_buf+30
        mov     ax, word ptr [rx_buf + 30]
        cmp     ax, word ptr [cfg_local_ip]
        jne     short pr_discard
        mov     ax, word ptr [rx_buf + 32]
        cmp     ax, word ptr [cfg_local_ip+2]
        jne     short pr_discard
        ; Locate UDP header at 14 + IHL
        mov     al, [rx_buf + 14]
        and     ax, 000Fh
        shl     ax, 1
        shl     ax, 1
        mov     bx, offset rx_buf + 14
        add     bx, ax
        ; Check UDP src port == cfg_server_port, dst port == cfg_local_port
        mov     ax, [bx+0]
        xchg    al, ah
        cmp     ax, [cfg_server_port]
        jne     short pr_discard
        mov     ax, [bx+2]
        xchg    al, ah
        cmp     ax, [cfg_local_port]
        jne     short pr_discard

pr_accept:
        mov     byte ptr [rx_ready], 1
        mov     byte ptr [rx_busy], 0
        jmp     short pr_exit

pr_discard:
        mov     byte ptr [rx_busy], 0

pr_exit:
        pop     es
        pop     ds
        pop     di
        pop     si
        pop     cx
        pop     bx
        pop     ax
        ret
pkt_receiver endp

; Read BIOS tick counter low word (0040:006C) into AX.
get_ticks proc near
        push    es
        mov     ax, 0040h
        mov     es, ax
        mov     ax, es:[006Ch]
        pop     es
        ret
get_ticks endp

; ============================================================================
; 10. Resident Data (kept in memory after INIT)
; ============================================================================
pkt_sig         db      'PKT DRVR'
eth_type_ip     db      08h, 00h
eth_type_arp    db      08h, 06h
os_ident        db      'LANDRV 0.4.0'
str_med_chg     db      'medium c'
str_med_ej      db      'medium e'
str_no_sess     db      'no such'
str_unsup       db      'unsuppor'

; Configuration (defaults, overwritten by INIT)
cfg_valid       db      0
cfg_server_ip   db      0, 0, 0, 0
cfg_server_port dw      2002
cfg_local_ip    db      0, 0, 0, 0
cfg_netmask     db      255, 255, 255, 0
cfg_gw_ip       db      0, 0, 0, 0
cfg_pkt_int     db      0                       ; 0 = auto-scan 60h..80h
cfg_local_port  dw      4C44h                   ; 19524 ("LD")
cfg_ticks       dw      9                       ; ~0.5 s per try
cfg_retries     db      4                       ; 4 tries (~3 s total)
cfg_slot_name   db      'disc1', 0
                db      26 dup(0)               ; 32 bytes total

; Driver state
req_off         dw      0
req_seg         dw      0
in_driver       db      0
open_count      dw      0
door_locked     db      0
local_ejected   db      0

; Network / packet driver state
pkt_bound       db      0
pkt_class       db      1
handle_ip       dw      0
handle_arp      dw      0
our_mac         db      6 dup(0)
next_hop_ip     db      4 dup(0)
next_hop_mac    db      6 dup(0)
arp_cache       db      22 dup(0)               ; 2 x (1 valid + 4 IP + 6 MAC)
ip_id           dw      1

; NetDrive / media state
nd_session      dw      0
nd_seq          dw      0
vol_sec_lo      dw      0
vol_sec_hi      dw      0
last_lba_lo     dw      0
last_lba_hi     dw      0
media_state     db      MEDIA_NONE
changed_latch   db      0
read_pending_chg db     0
last_probe_tick dw      0
server_has_op9  db      1
gen_valid       db      0
reported_gen_lo dw      0
reported_gen_hi dw      0

; Wait / RX / Read Long scratch
wait_mode       db      WAIT_NONE
wait_start      dw      0
ut_pay_len      dw      0
ut_exp_op       db      0
ut_tries_left   db      0
ut_wait_ticks   dw      0
rx_busy         db      0
rx_ready        db      0
rx_len          dw      0
rx_payload_off  dw      0
rx_payload_len  dw      0
arp_req_flag    db      0
arp_req_mac     db      6 dup(0)
arp_req_ip      db      4 dup(0)

rl_dst_off      dw      0
rl_dst_seg      dw      0
rl_count        dw      0
rl_lba_lo       dw      0
rl_lba_hi       dw      0
rl_ndlba_lo     dw      0
rl_ndlba_hi     dw      0

; Packet buffers
tx_buf          db      TX_BUF_SIZE dup(0)
rx_buf          db      RX_BUF_SIZE dup(0)

; End of resident portion (everything below is discarded after CMD 0 INIT)
resident_end    label   byte

; ============================================================================
; 11. INIT Section (CMD 0) - Discarded after CONFIG.SYS finishes
; ============================================================================
cmd_init proc near
        ; Return break address (end of resident part)
        les     bx, dword ptr [req_off]
        mov     word ptr es:[bx+14], offset resident_end
        mov     word ptr es:[bx+16], cs

        ; Command line pointer is at es:[bx+18] (far ptr)
        les     si, dword ptr es:[bx+18]

        ; Skip driver filename (first token)
ci_skip_fn:
        mov     al, es:[si]
        cmp     al, 0
        je      short ci_to_done
        cmp     al, 0Dh
        je      short ci_to_done
        cmp     al, 0Ah
        je      short ci_to_done
        cmp     al, ' '
        je      short ci_next_opt
        cmp     al, 09h
        je      short ci_next_opt
        inc     si
        jmp     short ci_skip_fn

ci_next_opt:
        ; Skip whitespace
        mov     al, es:[si]
        cmp     al, ' '
        je      short ci_ws
        cmp     al, 09h
        jne     short ci_chk_end
ci_ws:
        inc     si
        jmp     short ci_next_opt

ci_chk_end:
        cmp     al, 0
        je      short ci_to_done
        cmp     al, 0Dh
        je      short ci_to_done
        cmp     al, 0Ah
        jne     short ci_not_end
ci_to_done:
        jmp     ci_parse_done
ci_not_end:

        ; Expect '/' or '-'
        cmp     al, '/'
        je      short ci_opt
        cmp     al, '-'
        je      short ci_opt
        ; Skip unknown token
ci_skip_tok:
        mov     al, es:[si]
        cmp     al, 0
        je      short ci_to_done
        cmp     al, 0Dh
        je      short ci_to_done
        cmp     al, 0Ah
        je      short ci_to_done
        cmp     al, ' '
        je      short ci_next_opt
        cmp     al, 09h
        je      short ci_next_opt
        inc     si
        jmp     short ci_skip_tok

ci_opt:
        inc     si
        mov     al, es:[si]
        ; Uppercase option letter
        cmp     al, 'a'
        jb      short ci_up
        cmp     al, 'z'
        ja      short ci_up
        sub     al, 20h
ci_up:
        mov     bl, al
        inc     si
        ; Optional ':' or '='
        mov     al, es:[si]
        cmp     al, ':'
        je      short ci_colon
        cmp     al, '='
        jne     short ci_dispatch
ci_colon:
        inc     si

ci_dispatch:
        cmp     bl, 'D'
        je      short opt_devname
        cmp     bl, 'S'
        je      short opt_server
        cmp     bl, 'L'
        jne     short ci_not_l
        jmp     opt_local
ci_not_l:
        cmp     bl, 'G'
        jne     short ci_not_g
        jmp     opt_gw
ci_not_g:
        cmp     bl, 'I'
        jne     short ci_not_i
        jmp     opt_int
ci_not_i:
        cmp     bl, 'M'
        jne     short ci_not_m
        jmp     opt_slot
ci_not_m:
        cmp     bl, 'P'
        jne     short ci_not_p
        jmp     opt_port
ci_not_p:
        cmp     bl, 'T'
        jne     short ci_not_t
        jmp     opt_ticks
ci_not_t:
        cmp     bl, 'R'
        jne     short ci_not_r
        jmp     opt_retries
ci_not_r:
        jmp     ci_skip_tok

opt_devname:
        mov     di, offset dev_name
        mov     cx, 8
od_pad:
        mov     byte ptr [di], ' '
        inc     di
        loop    od_pad
        mov     di, offset dev_name
        mov     cx, 8
od_cp:
        call    is_delim
        jnc     short od_not_d
        jmp     ci_next_opt
od_not_d:
        ; Uppercase device name
        cmp     al, 'a'
        jb      short od_st
        cmp     al, 'z'
        ja      short od_st
        sub     al, 20h
od_st:
        mov     [di], al
        inc     di
        inc     si
        loop    od_cp
        jmp     ci_skip_tok

opt_server:
        mov     di, offset cfg_server_ip
        call    parse_ip
        jnc     short osrv_ok
        jmp     ci_skip_tok
osrv_ok:
        mov     byte ptr [have_server], 1
        ; Optional :port
        cmp     byte ptr es:[si], ':'
        je      short osrv_port
        jmp     ci_next_opt
osrv_port:
        inc     si
        call    parse_num
        mov     [cfg_server_port], ax
        jmp     ci_next_opt

opt_local:
        mov     di, offset cfg_local_ip
        call    parse_ip
        jnc     short oloc_ok
        jmp     ci_skip_tok
oloc_ok:
        mov     byte ptr [have_local], 1
        ; Optional /prefixlen
        cmp     byte ptr es:[si], '/'
        je      short oloc_pfx
        jmp     ci_next_opt
oloc_pfx:
        inc     si
        call    parse_num
        call    prefix_to_mask
        jmp     ci_next_opt

opt_gw:
        mov     di, offset cfg_gw_ip
        call    parse_ip
        jmp     ci_next_opt

opt_int:
        call    parse_num
        mov     [cfg_pkt_int], al
        jmp     ci_next_opt

opt_slot:
        mov     di, offset cfg_slot_name
        mov     cx, 31
os_cp:
        call    is_delim
        jc      short os_term
        mov     [di], al
        inc     di
        inc     si
        loop    os_cp
os_term:
        mov     byte ptr [di], 0
        jmp     ci_skip_tok

opt_port:
        call    parse_num
        mov     [cfg_local_port], ax
        jmp     ci_next_opt

opt_ticks:
        call    parse_num
        cmp     ax, 0
        je      short ot_done
        mov     [cfg_ticks], ax
ot_done:
        jmp     ci_next_opt

opt_retries:
        call    parse_num
        cmp     al, 0
        je      short or_done
        mov     [cfg_retries], al
or_done:
        jmp     ci_next_opt

ci_parse_done:
        ; Print banner (INT 21h AH=09h is allowed during INIT)
        mov     dx, offset msg_banner
        mov     ah, 09h
        int     21h

        cmp     byte ptr [have_server], 0
        je      short ci_missing
        cmp     byte ptr [have_local], 0
        je      short ci_missing

        mov     byte ptr [cfg_valid], 1
        mov     dx, offset msg_ready
        mov     ah, 09h
        int     21h
        ret

ci_missing:
        mov     dx, offset msg_usage
        mov     ah, 09h
        int     21h
        ret
cmd_init endp

; Check if ES:[SI] is a delimiter (0, CR, LF, space, tab). Returns AL=char, CF=1 if delim.
is_delim proc near
        mov     al, es:[si]
        cmp     al, 0
        je      short id_yes
        cmp     al, 0Dh
        je      short id_yes
        cmp     al, 0Ah
        je      short id_yes
        cmp     al, ' '
        je      short id_yes
        cmp     al, 09h
        je      short id_yes
        clc
        ret
id_yes:
        stc
        ret
is_delim endp

; Parse decimal or 0x-prefixed hex number at ES:SI into AX. Advances SI.
parse_num proc near
        push    bx
        push    cx
        push    dx
        xor     ax, ax

        ; Check for 0x or 0X
        cmp     byte ptr es:[si], '0'
        jne     short pn_dec
        mov     bl, es:[si+1]
        cmp     bl, 'x'
        je      short pn_hex_pfx
        cmp     bl, 'X'
        jne     short pn_dec
pn_hex_pfx:
        add     si, 2
pn_hex:
        mov     bl, es:[si]
        cmp     bl, '0'
        jb      short pn_done
        cmp     bl, '9'
        jbe     short pn_h_dig
        cmp     bl, 'A'
        jb      short pn_done
        cmp     bl, 'F'
        jbe     short pn_h_up
        cmp     bl, 'a'
        jb      short pn_done
        cmp     bl, 'f'
        ja      short pn_done
        sub     bl, 'a' - 10
        jmp     short pn_h_acc
pn_h_up:
        sub     bl, 'A' - 10
        jmp     short pn_h_acc
pn_h_dig:
        sub     bl, '0'
pn_h_acc:
        mov     cl, 4
        shl     ax, cl
        xor     bh, bh
        add     ax, bx
        inc     si
        jmp     short pn_hex

pn_dec:
        mov     bl, es:[si]
        cmp     bl, '0'
        jb      short pn_done
        cmp     bl, '9'
        ja      short pn_done
        sub     bl, '0'
        mov     cx, 10
        mul     cx
        xor     bh, bh
        add     ax, bx
        inc     si
        jmp     short pn_dec

pn_done:
        pop     dx
        pop     cx
        pop     bx
        ret
parse_num endp

; Parse dotted-quad IPv4 address at ES:SI into 4 bytes at DS:DI.
; Returns CF=0 on success, CF=1 on syntax error. Advances SI.
parse_ip proc near
        push    ax
        push    cx
        push    di
        mov     cx, 4
pi_oct:
        mov     al, es:[si]
        cmp     al, '0'
        jb      short pi_err
        cmp     al, '9'
        ja      short pi_err
        call    parse_num
        cmp     ax, 255
        ja      short pi_err
        mov     [di], al
        inc     di
        dec     cx
        jz      short pi_ok
        cmp     byte ptr es:[si], '.'
        jne     short pi_err
        inc     si
        jmp     short pi_oct
pi_ok:
        pop     di
        pop     cx
        pop     ax
        clc
        ret
pi_err:
        pop     di
        pop     cx
        pop     ax
        stc
        ret
parse_ip endp

; Convert CIDR prefix length in AL (0..32) to 4-byte netmask at cfg_netmask.
prefix_to_mask proc near
        push    ax
        push    bx
        push    cx
        push    di
        cmp     al, 32
        jbe     short ptm_ok
        mov     al, 24
ptm_ok:
        mov     bl, al                          ; remaining 1-bits
        mov     di, offset cfg_netmask
        mov     cx, 4
ptm_byte:
        xor     ah, ah
        cmp     bl, 0
        je      short ptm_st
        cmp     bl, 8
        jb      short ptm_part
        mov     ah, 0FFh
        sub     bl, 8
        jmp     short ptm_st
ptm_part:
        push    cx
        mov     cl, bl
        mov     ah, 0FFh
        mov     al, 8
        sub     al, cl
        mov     cl, al
        shl     ah, cl
        pop     cx
        xor     bl, bl
ptm_st:
        mov     [di], ah
        inc     di
        loop    ptm_byte
        pop     di
        pop     cx
        pop     bx
        pop     ax
        ret
prefix_to_mask endp

have_server     db      0
have_local      db      0
msg_banner      db      'LanDisc LANDRV.SYS 0.4.0 (MIT) - CraZyP Industries LLC', 0Dh, 0Ah, '$'
msg_ready       db      '  CD-ROM driver installed (lazy packet driver bind).', 0Dh, 0Ah, '$'
msg_usage       db      '  Warning: /S:<server_ip> and /L:<local_ip> required (inactive).', 0Dh, 0Ah, '$'

_TEXT   ends
        end
