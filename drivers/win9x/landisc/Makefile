# LanDisc Native Windows 95 / 98 / ME CD-ROM Driver (LE VxD/PDR) & Tools
# Built 100% with free MinGW-w64 (i686) + Python 3. Zero Microsoft DDK files.

CROSS_PREFIX ?= i686-w64-mingw32-
CC           = $(CROSS_PREFIX)gcc
AS           = $(CROSS_PREFIX)as
LD           = $(CROSS_PREFIX)ld
HOSTCC       ?= gcc
PYTHON       ?= python3

VXD_CFLAGS   = -Os -Wall -Wextra -Werror -march=i386 -ffreestanding -fno-pic \
               -fno-stack-protector -mno-stack-arg-probe

WIN_CFLAGS   = -Os -Wall -Wextra -Werror -DWINVER=0x0400 -D_WIN32_WINNT=0x0400 -DWIN32_LEAN_AND_MEAN -D__USE_MINGW_ANSI_STDIO=0
WIN_LDFLAGS  = -s -Wl,--subsystem,console:4.0

TARGETS      = LANDISC.VXD LANDISC.PDR landisc9x.exe landisc9xctl.exe

all: $(TARGETS)

vxd_entry.o: vxd/vxd_entry.S
	$(AS) vxd/vxd_entry.S -o $@

landisc9x_vxd.o: vxd/landisc9x_vxd.c shared/landisc9x_ioctl.h shared/scsi9x_util.h
	$(CC) $(VXD_CFLAGS) -c vxd/landisc9x_vxd.c -o $@

scsi9x_util_vxd.o: shared/scsi9x_util.c shared/scsi9x_util.h shared/landisc9x_ioctl.h
	$(CC) $(VXD_CFLAGS) -c shared/scsi9x_util.c -o $@

landisc9x_vxd.pe: vxd_entry.o landisc9x_vxd.o scsi9x_util_vxd.o vxd/vxd.ld
	$(LD) -shared --image-base 0x10000 -e _LANDISC_DDB -T vxd/vxd.ld -o $@ \
		vxd_entry.o landisc9x_vxd.o scsi9x_util_vxd.o

LANDISC.VXD: landisc9x_vxd.pe vxd/le_pack.py
	$(PYTHON) vxd/le_pack.py landisc9x_vxd.pe $@

LANDISC.PDR: LANDISC.VXD
	cp LANDISC.VXD $@

scsi9x_util_win.o: shared/scsi9x_util.c shared/scsi9x_util.h shared/landisc9x_ioctl.h
	$(CC) $(WIN_CFLAGS) -c shared/scsi9x_util.c -o $@

iscsi9x_client_win.o: service/iscsi9x_client.c service/iscsi9x_client.h shared/landisc9x_ioctl.h shared/scsi9x_util.h
	$(CC) $(WIN_CFLAGS) -c service/iscsi9x_client.c -o $@

landisc9x.o: service/landisc9x.c service/iscsi9x_client.h shared/landisc9x_ioctl.h shared/scsi9x_util.h
	$(CC) $(WIN_CFLAGS) -c service/landisc9x.c -o $@

win95_crt.o: service/win95_crt.c
	$(CC) $(WIN_CFLAGS) -c service/win95_crt.c -o $@

win95_crt_thunks.o: service/win95_crt_thunks.S
	$(CC) -c service/win95_crt_thunks.S -o $@

landisc9x.exe: landisc9x.o iscsi9x_client_win.o scsi9x_util_win.o win95_crt.o win95_crt_thunks.o
	$(CC) -nostdlib $(WIN_LDFLAGS) -e _ld9x_entry -o $@ landisc9x.o iscsi9x_client_win.o scsi9x_util_win.o win95_crt.o win95_crt_thunks.o -lkernel32 -lwsock32

landisc9xctl.o: ctl/landisc9xctl.c service/iscsi9x_client.h shared/landisc9x_ioctl.h
	$(CC) $(WIN_CFLAGS) -c ctl/landisc9xctl.c -o $@

landisc9xctl.exe: landisc9xctl.o iscsi9x_client_win.o scsi9x_util_win.o win95_crt.o win95_crt_thunks.o
	$(CC) -nostdlib $(WIN_LDFLAGS) -e _ld9x_entry -o $@ landisc9xctl.o iscsi9x_client_win.o scsi9x_util_win.o win95_crt.o win95_crt_thunks.o -lkernel32 -lwsock32

verify: LANDISC.VXD LANDISC.PDR
	$(PYTHON) vxd/le_pack.py --verify LANDISC.VXD
	$(PYTHON) vxd/le_pack.py --verify LANDISC.PDR

test:
	$(PYTHON) -B tests/test_le_pack.py
	$(HOSTCC) -std=c99 -D_POSIX_C_SOURCE=200809L -Wall -Wextra -Werror -pthread \
		-o test_win9x tests/test_win9x.c vxd/landisc9x_vxd.c shared/scsi9x_util.c service/iscsi9x_client.c
	./test_win9x
	rm -f test_win9x

clean:
	rm -f $(TARGETS) *.o *.pe test_win9x

.PHONY: all verify test clean
