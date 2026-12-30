# LanDisc Windows 95/98/ME/2000/XP Win32 Tray Controller (MinGW-w64 i686)
# Targets Windows 95 (WINVER=0x0400, PE subsystem 4.00) - zero Vista+ APIs.

CROSS_PREFIX ?= i686-w64-mingw32-
CC           = $(CROSS_PREFIX)gcc
WINDRES      = $(CROSS_PREFIX)windres

CFLAGS  = -Os -Wall -Wextra -DWINVER=0x0400 -D_WIN32_WINNT=0x0400 -DWIN32_LEAN_AND_MEAN
LDFLAGS = -s -mwindows -Wl,--subsystem,windows:4.0
LIBS    = -lws2_32 -lshell32 -ladvapi32 -luser32 -lgdi32

TARGET  = LanDiscTray.exe
OBJS    = landisctray.o http_client.o safedisc_core.o safedisc_win.o landisctray_res.o

all: $(TARGET)

$(TARGET): $(OBJS)
	$(CC) $(LDFLAGS) -o $(TARGET) $(OBJS) $(LIBS)

landisctray.o: landisctray.c http_client.h resource.h
	$(CC) $(CFLAGS) -c landisctray.c -o landisctray.o

http_client.o: http_client.c http_client.h
	$(CC) $(CFLAGS) -c http_client.c -o http_client.o

safedisc_core.o: safedisc_core.c safedisc_core.h
	$(CC) $(CFLAGS) -c safedisc_core.c -o safedisc_core.o

safedisc_win.o: safedisc_win.c safedisc_win.h safedisc_core.h http_client.h
	$(CC) $(CFLAGS) -c safedisc_win.c -o safedisc_win.o

landisctray_res.o: landisctray.rc resource.h
	$(WINDRES) landisctray.rc -O coff -o landisctray_res.o

HOSTCC ?= gcc
test:
	$(HOSTCC) -std=c99 -Wall -Wextra -Werror -o safedisc_core_test safedisc_core.c safedisc_core_test.c
	./safedisc_core_test
	rm -f safedisc_core_test

clean:
	rm -f safedisc_core_test
	rm -f $(TARGET) *.o *.res

.PHONY: all clean test
