# Host unit tests and POSIX UDP probe for LanDisc Classic Mac OS CD-ROM driver
# For Classic Mac 68k binaries, use CMake with Retro68 (see README.md).

CC     ?= gcc
CFLAGS ?= -std=c99 -O2 -Wall -Wextra -Werror

all: test_cd_driver landisccd_probe

test_cd_driver: test_cd_driver.c cd_core.c nd_proto.c cd_core.h nd_proto.h
	$(CC) $(CFLAGS) -o $@ test_cd_driver.c cd_core.c nd_proto.c

landisccd_probe: landisccd_probe.c cd_core.c nd_proto.c cd_core.h nd_proto.h
	$(CC) $(CFLAGS) -o $@ landisccd_probe.c cd_core.c nd_proto.c

test: test_cd_driver
	./test_cd_driver

clean:
	rm -f test_cd_driver landisccd_probe

.PHONY: all test clean
