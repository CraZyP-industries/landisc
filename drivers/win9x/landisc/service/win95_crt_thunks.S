    .text
    .globl ___ms_vsnprintf
___ms_vsnprintf:
    jmp _vsnprintf

    .globl _fputs
_fputs:
    pushl %ebx
    movl 8(%esp), %ebx
    pushl %ebx
    call _strlen
    addl $4, %esp
    pushl $0
    pushl $0
    pushl %eax
    pushl %ebx
    pushl $-11
    call _GetStdHandle@4
    pushl %eax
    call _WriteFile@20
    popl %ebx
    ret

    .data
    .globl __imp__isalpha
__imp__isalpha:
    .long _isalpha
    .globl __imp__toupper
__imp__toupper:
    .long _toupper
    .globl __imp___stricmp
__imp___stricmp:
    .long __stricmp
    .globl __imp____acrt_iob_func
__imp____acrt_iob_func:
    .long ___acrt_iob_func

    .globl _isalpha
    .set _isalpha, _ld_isalpha
    .globl _toupper
    .set _toupper, _ld_toupper
    .globl __stricmp
    .set __stricmp, _ld_stricmp
