/*
 * LanDisc SafeDisc compatibility shim (EXPERIMENTAL): optional full-buffer
 * capture support.
 * MIT License. Copyright (c) 2026 CraZyP Industries LLC.
 */
#include "sdc_capture.h"
#include <string.h>

int sdc_capture_enabled_value(const char *value)
{
    return value != NULL && strcmp(value, "1") == 0;
}

size_t sdc_capture_len(size_t len)
{
    return len < SDC_CAPTURE_MAX ? len : SDC_CAPTURE_MAX;
}

int sdc_capture_truncated(size_t len)
{
    return len > SDC_CAPTURE_MAX;
}

size_t sdc_hex_encode(char *dst, size_t dst_sz, const void *buf, size_t len)
{
    static const char digits[] = "0123456789abcdef";
    const unsigned char *p = (const unsigned char *)buf;
    size_t n, i;
    if (!dst || dst_sz == 0) return 0;
    if (!buf || len == 0) {
        if (dst_sz < 2) { dst[0] = 0; return 0; }
        dst[0] = '-'; dst[1] = 0;
        return 1;
    }
    n = sdc_capture_len(len);
    if (2 * n + 1 > dst_sz) n = (dst_sz - 1) / 2;
    for (i = 0; i < n; i++) {
        dst[2 * i] = digits[p[i] >> 4];
        dst[2 * i + 1] = digits[p[i] & 0x0f];
    }
    dst[2 * n] = 0;
    return 2 * n;
}

int sdc_capture_dir_ok(const char *dir)
{
    if (!dir || !dir[0]) return 0;
    if (dir[0] == '\\' || dir[0] == '/') return 0;
    if (!((dir[0] >= 'A' && dir[0] <= 'Z') || (dir[0] >= 'a' && dir[0] <= 'z'))) return 0;
    if (dir[1] != ':') return 0;
    return dir[2] == '\\' || dir[2] == '/';
}
