# LanDisc Windows 3.1 / WfW 3.11 386 Enhanced Mode VxD (LANDISC.386)
# Built 100% with free toolchains (i686-w64-mingw32-gcc/ld, GNU as/ld, Python 3).
# Zero Microsoft DDK files.

MINGW_CC ?= i686-w64-mingw32-gcc
MINGW_LD ?= i686-w64-mingw32-ld
AS       ?= as
LD       ?= ld
HOSTCC   ?= gcc
PYTHON   ?= python3

VXD_CFLAGS = -std=c99 -Os -m32 -march=i386 -ffreestanding -fno-builtin \
             -fno-stack-protector -fno-pic -fno-pie -Wall -Wextra -Werror

all: LANDISC.386 WIN386CK.COM

vxd386_entry.o: vxd/vxd386_entry.S
	$(MINGW_CC) -m32 -c vxd/vxd386_entry.S -o $@

landisc386_core_vxd.o: core/landisc386_core.c core/landisc386_core.h
	$(MINGW_CC) $(VXD_CFLAGS) -c core/landisc386_core.c -o $@

landisc386.pe: vxd386_entry.o landisc386_core_vxd.o vxd/vxd386.ld
	$(MINGW_LD) -shared --image-base 0x10000 -T vxd/vxd386.ld \
		vxd386_entry.o landisc386_core_vxd.o -o $@

LANDISC.386: landisc386.pe vxd/le386_pack.py
	$(PYTHON) vxd/le386_pack.py landisc386.pe $@

win386ck.o: tools/win386ck.S
	$(AS) --32 tools/win386ck.S -o $@

WIN386CK.COM: win386ck.o
	$(LD) -m elf_i386 --oformat binary -Ttext 0x100 $< -o $@

test_win386: tests/test_win386.c core/landisc386_core.c core/landisc386_core.h
	$(HOSTCC) -std=c99 -D_POSIX_C_SOURCE=200809L -Wall -Wextra -Werror \
		tests/test_win386.c core/landisc386_core.c -o $@

test: test_win386 LANDISC.386 WIN386CK.COM
	$(PYTHON) vxd/le386_pack.py --verify LANDISC.386
	./test_win386

clean:
	rm -f *.o *.pe LANDISC.386 WIN386CK.COM test_win386

.PHONY: all test clean
