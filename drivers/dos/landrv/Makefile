# Build LANDRV.SYS using Open Watcom 2.0 (wasm + wlink)
# Run with WATCOM=/opt/watcom and PATH=/opt/watcom/binl64:$PATH

WASM  ?= wasm
WLINK ?= wlink

all: LANDRV.SYS

landrv.obj: landrv.asm
	$(WASM) -0 -q -fo=$@ $<

LANDRV.SYS: landrv.obj
	$(WLINK) option quiet format raw bin option offset=0 name $@ file $<

clean:
	rm -f landrv.obj LANDRV.SYS

.PHONY: all clean
