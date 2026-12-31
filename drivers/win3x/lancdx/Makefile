# LanDisc Windows 3.x / DOS MSCDEX Replacement (LANCDX.COM) & Core Tests
# Built 100% with free GNU binutils (as/ld) and gcc. Zero Microsoft files.

AS     ?= as
LD     ?= ld
HOSTCC ?= gcc

all: LANCDX.COM WIN3XCHK.COM

lancdx.o: asm/lancdx.S
	$(AS) --32 asm/lancdx.S -o $@

LANCDX.COM: lancdx.o
	$(LD) -m elf_i386 --oformat binary -Ttext 0x100 lancdx.o -o $@

win3xchk.o: asm/win3xchk.S
	$(AS) --32 asm/win3xchk.S -o $@

WIN3XCHK.COM: win3xchk.o
	$(LD) -m elf_i386 --oformat binary -Ttext 0x100 win3xchk.o -o $@

test:
	$(HOSTCC) -std=c99 -D_POSIX_C_SOURCE=200809L -Wall -Wextra -Werror \
		-o test_lancdx tests/test_lancdx.c core/lancdx_core.c
	./test_lancdx
	rm -f test_lancdx

clean:
	rm -f LANCDX.COM WIN3XCHK.COM *.o test_lancdx

.PHONY: all test clean
