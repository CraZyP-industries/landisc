# LanDisc Windows 3.1 Win16 Controller & CLI Launcher (Open Watcom 16-bit NE)
# Requires WATCOM environment variable (e.g. export WATCOM=/opt/watcom)

WCL ?= wcl
WRC ?= wrc

# -bt=windows: 16-bit Windows 3.1 NE executable
# -ml: large memory model (standard for Win16 GUI apps)
# -os: optimize for size
# -bw: default windowing support / Windows application
CFLAGS = -ml -os -bt=windows -zq -wx -zu

TARGET = LANDISC16.EXE
SRCS   = landisc16.c
RC     = landisc16.rc

all: $(TARGET)

$(TARGET): $(SRCS) $(RC) resource.h
	$(WCL) $(CFLAGS) -l=windows -fe=$(TARGET) $(SRCS)
	$(WRC) -q -bt=windows -i=$(WATCOM)/h/win $(RC) $(TARGET)

clean:
	rm -f $(TARGET) *.obj *.OBJ *.res *.RES *.err *.ERR *.map *.MAP

.PHONY: all clean
