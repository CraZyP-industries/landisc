/* Linker script combining Win 3.1 VxD DDB, code, rodata, data, and bss into
 * one flat .text section (DDB at offset 0) while preserving .reloc for LE fixups. */
SECTIONS
{
    .text 0x11000 : {
        *(.vxd_ddb)
        *(.text*)
        *(.rdata*)
        *(.rodata*)
        *(.data*)
        *(.bss*)
        *(COMMON)
    }
    .reloc BLOCK(4096) : {
        *(.reloc)
    }
    /DISCARD/ : {
        *(.eh_frame)
        *(.comment)
        *(.rdata$zzz)
    }
}
