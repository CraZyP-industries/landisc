# LanDisc SafeDisc compatibility shim (EXPERIMENTAL)
#
# Not connected to the tray client or the default downloads.
#
#   make test      build and run the portable unit tests on Linux
#   make win32     build 32-bit Windows binaries (SafeDisc games are 32-bit)
#   make win64     build 64-bit Windows binaries
#   make all       test + win32 + win64
#   make clean

CC       ?= gcc
CC32     ?= i686-w64-mingw32-gcc
CC64     ?= x86_64-w64-mingw32-gcc

CFLAGS   ?= -O2 -Wall -Wextra -Werror -std=c99
WINCFLAGS = -O2 -Wall -Wextra -Werror -D_WIN32_WINNT=0x0600
WINLIBS   = -ladvapi32

PORTABLE = src/sdc_protocol.c src/sdc_policy.c src/sdc_capture.c

.PHONY: all test win32 win64 obs-tools clean

all: test win32 win64

test: build/test_sdc
	./build/test_sdc

build/test_sdc: tests/test_sdc.c $(PORTABLE) include/sdc_protocol.h include/sdc_policy.h include/sdc_capture.h
	mkdir -p build
	$(CC) $(CFLAGS) -Iinclude -o $@ tests/test_sdc.c $(PORTABLE)

win32:
	mkdir -p build/win32
	$(CC32) $(WINCFLAGS) -Iinclude -shared -o build/win32/landisc-sdc-observer.dll src/sdc_observer.c $(PORTABLE) $(WINLIBS) -static-libgcc
	$(CC32) $(WINCFLAGS) -municode -Iinclude -o build/win32/landisc-sdc-launch.exe src/sdc_launch.c src/sdc_policy.c $(WINLIBS) -static-libgcc
	$(CC32) $(WINCFLAGS) -Iinclude -o build/win32/sdc-probe.exe tools/sdc_probe.c src/sdc_protocol.c -static-libgcc

win64:
	mkdir -p build/win64
	$(CC64) $(WINCFLAGS) -Iinclude -shared -o build/win64/landisc-sdc-observer.dll src/sdc_observer.c $(PORTABLE) $(WINLIBS) -static-libgcc
	$(CC64) $(WINCFLAGS) -municode -Iinclude -o build/win64/landisc-sdc-launch.exe src/sdc_launch.c src/sdc_policy.c $(WINLIBS) -static-libgcc
	$(CC64) $(WINCFLAGS) -Iinclude -o build/win64/sdc-probe.exe tools/sdc_probe.c src/sdc_protocol.c -static-libgcc

clean:
	rm -rf build

# Black-box observation tools used on a test VM that has its own secdrv.sys.
# Not part of any download.
obs-tools:
	mkdir -p build/win32
	$(CC32) $(WINCFLAGS) -Iinclude -o build/win32/sdc-blackbox.exe tools/sdc_blackbox.c src/sdc_protocol.c -ladvapi32 -static-libgcc
	$(CC32) $(WINCFLAGS) -Iinclude -o build/win32/sdc-observe2.exe tools/sdc_observe2.c -static-libgcc
	$(CC32) $(WINCFLAGS) -Iinclude -o build/win32/sdc-observe3.exe tools/sdc_observe3.c -static-libgcc
	$(CC32) $(WINCFLAGS) -Iinclude -o build/win32/test_sdc.exe tests/test_sdc.c $(PORTABLE) -static-libgcc
