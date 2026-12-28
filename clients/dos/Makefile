# LanDisc MS-DOS TUI & CLI Launcher (Open Watcom 16-bit real-mode DOS)
# Requires WATCOM environment variable (e.g. export WATCOM=/opt/watcom)

WCL ?= wcl
# -ms: small memory model (<64KB code, <64KB data)
# -os: optimize for minimal footprint (respects DOS 640KB conventional RAM)
# -bt=dos: 16-bit real-mode MS-DOS target
# -zq: quiet mode
CFLAGS = -ms -os -0 -bt=dos -zq -wx

TARGET = LANDISC.EXE
SRCS   = landisc.c

all: $(TARGET)

$(TARGET): $(SRCS)
	$(WCL) $(CFLAGS) -fe=$(TARGET) $(SRCS)

clean:
	rm -f $(TARGET) *.obj *.OBJ *.err *.ERR *.map *.MAP

.PHONY: all clean
