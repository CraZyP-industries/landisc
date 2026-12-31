/*
 * LanDisc SafeDisc compatibility shim (EXPERIMENTAL): optional full-buffer
 * capture support. Portable, no Windows headers, so it can be unit tested
 * on Linux.
 *
 * Full capture is OFF by default. It is turned on only when the environment
 * variable LANDISC_SDC_FULL_CAPTURE is exactly "1" (the launcher sets it for
 * --capture-full). The full buffers are written to a private local folder.
 * MIT License. Copyright (c) 2026 CraZyP Industries LLC.
 */
#ifndef SDC_CAPTURE_H
#define SDC_CAPTURE_H

#include <stddef.h>

/* Largest buffer length written in full. Longer buffers are cut here and
 * marked truncated. Tiberian Sun's observed buffers are 1,300 and 1,552. */
#define SDC_CAPTURE_MAX 65536u

/* 1 only if value is exactly "1". NULL or anything else means off. */
int sdc_capture_enabled_value(const char *value);

/* Bytes of a buffer of length len that will be written. */
size_t sdc_capture_len(size_t len);

/* 1 if a buffer of length len is longer than SDC_CAPTURE_MAX. */
int sdc_capture_truncated(size_t len);

/* Write the lowercase hex of the first sdc_capture_len(len) bytes of buf to
 * dst, and NUL-terminate. dst must hold at least
 * 2 * sdc_capture_len(len) + 1 bytes. Returns the number of hex characters
 * written. A NULL buf or zero length writes "-" (returns 1). */
size_t sdc_hex_encode(char *dst, size_t dst_sz, const void *buf, size_t len);

/* 1 if dir is an absolute local Windows path: "X:\..." or "X:/...".
 * Relative paths, empty strings and UNC paths are refused. */
int sdc_capture_dir_ok(const char *dir);

#endif
