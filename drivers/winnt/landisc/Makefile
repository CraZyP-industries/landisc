# LanDisc Native Windows NT 4.0 / 2000 / XP CD-ROM Driver & Tools
# Built 100% with free MinGW-w64 (i686) + ReactOS/MinGW DDK headers.
# Zero Microsoft DDK/WDK files or Microsoft binaries.

CROSS_PREFIX ?= i686-w64-mingw32-
CC           = $(CROSS_PREFIX)gcc
HOSTCC       ?= gcc
PYTHON       ?= python3

DDK_INC      ?= /usr/i686-w64-mingw32/include/ddk

SYS_CFLAGS   = -Os -Wall -Wextra -Werror \
               -I$(DDK_INC) -D_X86_=1 -Di386=1 -DSTD_CALL \
               -fno-builtin -fno-stack-protector -mno-stack-arg-probe

SYS_LDFLAGS  = -shared -nostdlib \
               -Wl,--subsystem,native:4.0 \
               -Wl,--image-base,0x10000 \
               -Wl,--file-alignment,0x200 \
               -Wl,--section-alignment,0x1000 \
               -Wl,--entry,_DriverEntry@8 \
               -Wl,--disable-auto-import

WIN_CFLAGS   = -Os -Wall -Wextra -Werror -DWINVER=0x0400 -D_WIN32_WINNT=0x0400 -DWIN32_LEAN_AND_MEAN
WIN_LDFLAGS  = -s -Wl,--subsystem,console:4.0

TARGETS      = landisc.sys landiscdrv.exe landiscctl.exe

all: $(TARGETS)

scsi_util_sys.o: shared/scsi_util.c shared/scsi_util.h shared/landisc_ioctl.h
	$(CC) $(SYS_CFLAGS) -c shared/scsi_util.c -o $@

landisc_sys.o: sys/landisc_sys.c shared/landisc_ioctl.h shared/scsi_util.h
	$(CC) $(SYS_CFLAGS) -c sys/landisc_sys.c -o $@

landisc.sys: landisc_sys.o scsi_util_sys.o
	$(CC) $(SYS_LDFLAGS) -o $@ landisc_sys.o scsi_util_sys.o -lntoskrnl -lhal
	$(PYTHON) sys/pe_checksum.py $@

scsi_util_win.o: shared/scsi_util.c shared/scsi_util.h shared/landisc_ioctl.h
	$(CC) $(WIN_CFLAGS) -c shared/scsi_util.c -o $@

iscsi_client_win.o: service/iscsi_client.c service/iscsi_client.h shared/landisc_ioctl.h shared/scsi_util.h
	$(CC) $(WIN_CFLAGS) -c service/iscsi_client.c -o $@

landiscdrv.o: service/landiscdrv.c service/iscsi_client.h shared/landisc_ioctl.h shared/scsi_util.h
	$(CC) $(WIN_CFLAGS) -c service/landiscdrv.c -o $@

landiscdrv.exe: landiscdrv.o iscsi_client_win.o scsi_util_win.o
	$(CC) $(WIN_LDFLAGS) -o $@ landiscdrv.o iscsi_client_win.o scsi_util_win.o -lws2_32 -ladvapi32

landiscctl.o: ctl/landiscctl.c service/iscsi_client.h shared/landisc_ioctl.h
	$(CC) $(WIN_CFLAGS) -c ctl/landiscctl.c -o $@

landiscctl.exe: landiscctl.o iscsi_client_win.o scsi_util_win.o
	$(CC) $(WIN_LDFLAGS) -o $@ landiscctl.o iscsi_client_win.o scsi_util_win.o -lws2_32 -ladvapi32

test:
	$(HOSTCC) -std=c99 -D_POSIX_C_SOURCE=200809L -Wall -Wextra -Werror -pthread \
		-o test_ntdrv tests/test_ntdrv.c shared/scsi_util.c service/iscsi_client.c
	./test_ntdrv
	rm -f test_ntdrv

clean:
	rm -f $(TARGETS) *.o test_ntdrv

.PHONY: all test clean
