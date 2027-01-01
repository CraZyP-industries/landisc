/* Minimal CRT for stock Windows 95, which has no MSVCRT.DLL.
 * Linked with -nostdlib so landisc9x.exe and landisc9xctl.exe do not import msvcrt.dll.
 */
#pragma GCC diagnostic ignored "-Wattributes"
#include <windows.h>
#include <stdarg.h>
#include <stddef.h>

void *malloc(size_t n) {
    if (n == 0) n = 1;
    return HeapAlloc(GetProcessHeap(), 0, n);
}
void free(void *p) {
    if (p) HeapFree(GetProcessHeap(), 0, p);
}
void *calloc(size_t a, size_t b) {
    size_t n = a * b;
    if (n == 0) n = 1;
    return HeapAlloc(GetProcessHeap(), HEAP_ZERO_MEMORY, n);
}
void *realloc(void *p, size_t n) {
    if (!p) return malloc(n);
    if (n == 0) { free(p); return NULL; }
    return HeapReAlloc(GetProcessHeap(), 0, p, n);
}
void *memcpy(void *d, const void *s, size_t n) {
    unsigned char *dd = d; const unsigned char *ss = s;
    while (n--) *dd++ = *ss++;
    return d;
}
void *memset(void *d, int c, size_t n) {
    unsigned char *dd = d;
    while (n--) *dd++ = (unsigned char)c;
    return d;
}
size_t strlen(const char *s) {
    size_t n = 0;
    while (s[n]) n++;
    return n;
}
int strcmp(const char *a, const char *b) {
    while (*a && *a == *b) { a++; b++; }
    return (unsigned char)*a - (unsigned char)*b;
}
int strncmp(const char *a, const char *b, size_t n) {
    while (n && *a && *a == *b) { a++; b++; n--; }
    if (!n) return 0;
    return (unsigned char)*a - (unsigned char)*b;
}
char *strrchr(const char *s, int c) {
    const char *last = NULL;
    do {
        if (*s == (char)c) last = s;
    } while (*s++);
    return (char *)last;
}
char *strchr(const char *s, int c) {
    while (*s) {
        if (*s == (char)c) return (char *)s;
        s++;
    }
    return c == 0 ? (char *)s : NULL;
}
static int lower(int c) {
    return (c >= 'A' && c <= 'Z') ? c + 32 : c;
}
int ld_stricmp(const char *a, const char *b) {
    while (*a && lower((unsigned char)*a) == lower((unsigned char)*b)) { a++; b++; }
    return lower((unsigned char)*a) - lower((unsigned char)*b);
}
int ld_isalpha(int c) {
    return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z');
}
int ld_toupper(int c) {
    return (c >= 'a' && c <= 'z') ? c - 32 : c;
}
unsigned long strtoul(const char *s, char **end, int base) {
    unsigned long v = 0;
    const char *p = s;
    while (*p == ' ' || *p == '\t') p++;
    if (base == 0) base = 10;
    while (*p) {
        int d;
        if (*p >= '0' && *p <= '9') d = *p - '0';
        else if (*p >= 'a' && *p <= 'f') d = *p - 'a' + 10;
        else if (*p >= 'A' && *p <= 'F') d = *p - 'A' + 10;
        else break;
        if (d >= base) break;
        v = v * (unsigned long)base + (unsigned long)d;
        p++;
    }
    if (end) *end = (char *)p;
    return v;
}

typedef struct { char *buf; size_t cap; size_t len; HANDLE h; int file; } out_t;
static void put(out_t *o, char c) {
    if (o->file) {
        DWORD w;
        WriteFile(o->h, &c, 1, &w, NULL);
        o->len++;
    } else if (o->cap) {
        if (o->len + 1 < o->cap) o->buf[o->len] = c;
        o->len++;
    } else {
        o->len++;
    }
}
static void puts_pad(out_t *o, const char *s, int width, int left) {
    int n = (int)strlen(s);
    int pad = width > n ? width - n : 0;
    if (!left) while (pad--) put(o, ' ');
    while (*s) put(o, *s++);
    if (left) while (pad--) put(o, ' ');
}
static void put_unum(out_t *o, unsigned long v, int width, int left) {
    char tmp[16];
    int n = 0;
    if (v == 0) tmp[n++] = '0';
    while (v) { tmp[n++] = (char)('0' + (v % 10)); v /= 10; }
    char s[16];
    for (int i = 0; i < n; i++) s[i] = tmp[n - 1 - i];
    s[n] = 0;
    puts_pad(o, s, width, left);
}
static int format(out_t *o, const char *fmt, va_list ap) {
    while (*fmt) {
        if (*fmt != '%') { put(o, *fmt++); continue; }
        fmt++;
        int left = 0, width = 0, lng = 0;
        if (*fmt == '-') { left = 1; fmt++; }
        while (*fmt >= '0' && *fmt <= '9') { width = width * 10 + (*fmt - '0'); fmt++; }
        if (*fmt == 'l') { lng = 1; fmt++; }
        if (*fmt == 's') {
            const char *s = va_arg(ap, const char *);
            puts_pad(o, s ? s : "(null)", width, left);
        } else if (*fmt == 'c') {
            char c = (char)va_arg(ap, int);
            put(o, c);
        } else if (*fmt == 'u') {
            unsigned long v = lng ? va_arg(ap, unsigned long) : va_arg(ap, unsigned int);
            put_unum(o, v, width, left);
        } else if (*fmt == 'd' || *fmt == 'i') {
            long v = lng ? va_arg(ap, long) : va_arg(ap, int);
            if (v < 0) { put(o, '-'); put_unum(o, (unsigned long)(-v), width, left); }
            else put_unum(o, (unsigned long)v, width, left);
        } else if (*fmt == '%') {
            put(o, '%');
        } else if (*fmt) {
            put(o, *fmt);
        }
        if (*fmt) fmt++;
    }
    if (!o->file && o->cap) {
        size_t z = o->len < o->cap ? o->len : o->cap - 1;
        o->buf[z] = 0;
    }
    return (int)o->len;
}
int vsnprintf(char *buf, size_t cap, const char *fmt, va_list ap) {
    out_t o = { buf, cap, 0, NULL, 0 };
    return format(&o, fmt, ap);
}
int snprintf(char *buf, size_t cap, const char *fmt, ...) {
    va_list ap; va_start(ap, fmt);
    int n = vsnprintf(buf, cap, fmt, ap);
    va_end(ap);
    return n;
}
static HANDLE std_handle(int err) {
    return GetStdHandle(err ? STD_ERROR_HANDLE : STD_OUTPUT_HANDLE);
}
int vfprintf(void *stream, const char *fmt, va_list ap) {
    (void)stream;
    out_t o = { NULL, 0, 0, std_handle(0), 1 };
    return format(&o, fmt, ap);
}
int fprintf(void *stream, const char *fmt, ...) {
    (void)stream;
    va_list ap; va_start(ap, fmt);
    out_t o = { NULL, 0, 0, std_handle(0), 1 };
    int n = format(&o, fmt, ap);
    va_end(ap);
    return n;
}
int printf(const char *fmt, ...) {
    va_list ap; va_start(ap, fmt);
    out_t o = { NULL, 0, 0, std_handle(0), 1 };
    int n = format(&o, fmt, ap);
    va_end(ap);
    return n;
}
void *__acrt_iob_func(unsigned idx) {
    return (void *)(uintptr_t)(idx + 1);
}
int sscanf(const char *s, const char *fmt, ...) {
    va_list ap; va_start(ap, fmt);
    int count = 0;
    while (*fmt) {
        if (*fmt == ' ') {
            while (*s == ' ' || *s == '\t' || *s == '\r' || *s == '\n') s++;
            fmt++;
            continue;
        }
        if (*fmt == '%' && fmt[1]) {
            fmt++;
            int width = 0;
            while (*fmt >= '0' && *fmt <= '9') { width = width * 10 + (*fmt - '0'); fmt++; }
            if (*fmt == 's') {
                char *dst = va_arg(ap, char *);
                while (*s == ' ' || *s == '\t' || *s == '\r' || *s == '\n') s++;
                if (!*s) break;
                int n = 0;
                while (*s && *s != ' ' && *s != '\t' && *s != '\r' && *s != '\n' && (width == 0 || n < width)) {
                    dst[n++] = *s++;
                }
                dst[n] = 0;
                count++;
                fmt++;
                continue;
            }
        }
        if (*fmt == *s) { fmt++; s++; }
        else break;
    }
    va_end(ap);
    return count;
}
void __main(void) {}
void __chkstk_ms(void) {}

extern int main(int argc, char **argv);
void ld9x_entry(void) {
    char *cmdline = GetCommandLineA();
    char *argv[16];
    int argc = 0;
    char *p = cmdline;
    while (*p && argc < 15) {
        while (*p == ' ' || *p == '\t') p++;
        if (!*p) break;
        if (*p == '"') {
            p++;
            argv[argc++] = p;
            while (*p && *p != '"') p++;
            if (*p) *p++ = 0;
        } else {
            argv[argc++] = p;
            while (*p && *p != ' ' && *p != '\t') p++;
            if (*p) *p++ = 0;
        }
    }
    argv[argc] = NULL;
    ExitProcess((UINT)main(argc, argv));
}
int puts(const char *s) {
    DWORD w;
    HANDLE h = GetStdHandle(STD_OUTPUT_HANDLE);
    WriteFile(h, s, (DWORD)strlen(s), &w, NULL);
    WriteFile(h, "\r\n", 2, &w, NULL);
    return 0;
}
