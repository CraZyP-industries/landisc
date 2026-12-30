/*
 * Unit tests for the portable parts of the LanDisc SafeDisc compatibility
 * shim. Built and run on Linux with the host compiler.
 * MIT License. Copyright (c) 2026 CraZyP Industries LLC.
 */
#include <stdio.h>
#include <string.h>
#include "sdc_protocol.h"
#include "sdc_policy.h"

static int failures = 0, checks = 0;
#define CHECK(cond) do { checks++; if (!(cond)) { failures++; printf("FAIL %s:%d: %s\n", __FILE__, __LINE__, #cond); } } while (0)

static void put_le32(unsigned char *p, uint32_t v)
{
    p[0] = (unsigned char)v; p[1] = (unsigned char)(v >> 8); p[2] = (unsigned char)(v >> 16); p[3] = (unsigned char)(v >> 24);
}

static void test_ioctl_decode(void)
{
    uint32_t v = SDC_IOCTL_SECDRV;
    CHECK((v >> 16) == 0xCA00);        /* device type */
    CHECK(((v >> 14) & 3) == 0);       /* FILE_ANY_ACCESS */
    CHECK(((v >> 2) & 0xFFF) == 0xA04);/* function */
    CHECK((v & 3) == 3);               /* METHOD_NEITHER */
}

static void test_classify(void)
{
    unsigned char buf[32];
    sdc_request r;
    memset(buf, 0, sizeof buf);

    CHECK(sdc_classify(0x002D1400u, buf, sizeof buf, &r) == SDC_REQ_NOT_SECDRV);
    CHECK(sdc_classify(SDC_IOCTL_SECDRV, NULL, 0, &r) == SDC_REQ_TOO_SHORT);
    CHECK(r.type_present == 0);
    CHECK(sdc_classify(SDC_IOCTL_SECDRV, buf, 7, &r) == SDC_REQ_TOO_SHORT);
    CHECK(sdc_classify(SDC_IOCTL_SECDRV, buf, 8, &r) == SDC_REQ_UNKNOWN_TYPE); /* type 0 */

    put_le32(buf + 4, 0x96);
    CHECK(sdc_classify(SDC_IOCTL_SECDRV, buf, sizeof buf, &r) == SDC_REQ_ALLOC);
    CHECK(r.type == 0x96 && r.type_present == 1 && r.ioctl == SDC_IOCTL_SECDRV);
    put_le32(buf + 4, 0x97);
    CHECK(sdc_classify(SDC_IOCTL_SECDRV, buf, sizeof buf, &r) == SDC_REQ_USE);
    put_le32(buf + 4, 0x98);
    CHECK(sdc_classify(SDC_IOCTL_SECDRV, buf, sizeof buf, &r) == SDC_REQ_FREE);
    put_le32(buf + 4, 0x99);
    CHECK(sdc_classify(SDC_IOCTL_SECDRV, buf, sizeof buf, &r) == SDC_REQ_UNKNOWN_TYPE);

    /* TYPE is read little-endian from offset 4, not from offset 0. */
    memset(buf, 0, sizeof buf);
    put_le32(buf + 0, 0x96);
    CHECK(sdc_classify(SDC_IOCTL_SECDRV, buf, sizeof buf, &r) == SDC_REQ_UNKNOWN_TYPE);
    memset(buf, 0, sizeof buf);
    buf[4] = 0x97; buf[5] = 0x00;
    CHECK(sdc_classify(SDC_IOCTL_SECDRV, buf, sizeof buf, &r) == SDC_REQ_USE);

    /* High bytes set: not one of the documented types. */
    memset(buf, 0, sizeof buf);
    put_le32(buf + 4, 0x10096);
    CHECK(sdc_classify(SDC_IOCTL_SECDRV, buf, sizeof buf, &r) == SDC_REQ_UNKNOWN_TYPE);

    /* NULL out pointer is allowed. */
    CHECK(sdc_classify(SDC_IOCTL_SECDRV, buf, sizeof buf, NULL) == SDC_REQ_UNKNOWN_TYPE);

    CHECK(sdc_is_secdrv_request(SDC_REQ_NOT_SECDRV) == 0);
    CHECK(sdc_is_secdrv_request(SDC_REQ_TOO_SHORT) == 1);
    CHECK(sdc_is_secdrv_request(SDC_REQ_ALLOC) == 1);
    CHECK(strcmp(sdc_kind_name(SDC_REQ_FREE), "secdrv-free(0x98)") == 0);
}

static void test_observed_game_ioctl(void)
{
    unsigned char buf[1300];
    sdc_request r;
    uint32_t v = SDC_IOCTL_SECDRV_EF;
    memset(buf, 0, sizeof buf);
    CHECK((v >> 16) == 0xEF00);
    CHECK(((v >> 14) & 3) == 0);
    CHECK(((v >> 2) & 0xFFF) == 0x901);
    CHECK((v & 3) == 3);

    put_le32(buf, 1);
    put_le32(buf + 4, 3);
    put_le32(buf + 12, 60);
    CHECK(sdc_classify(v, buf, sizeof buf, &r) == SDC_REQ_EF);
    CHECK(r.ioctl == v && r.type_present == 1 && r.type == 3);
    CHECK(sdc_is_secdrv_request(r.kind) == 1);
    CHECK(strcmp(sdc_kind_name(r.kind), "secdrv-ef002407") == 0);

    /* The same offset does not turn this IOCTL into an older request type. */
    put_le32(buf + 4, 0x97);
    CHECK(sdc_classify(v, buf, sizeof buf, &r) == SDC_REQ_EF);
    CHECK(sdc_classify(SDC_IOCTL_SECDRV, buf, sizeof buf, &r) == SDC_REQ_USE);
    CHECK(sdc_classify(v, NULL, 0, &r) == SDC_REQ_EF);
    CHECK(r.type_present == 0 && r.type == 0);
    CHECK(sdc_classify(v, buf, 7, &r) == SDC_REQ_EF);
    CHECK(r.type_present == 0);
    CHECK(sdc_classify(v, buf, sizeof buf, NULL) == SDC_REQ_EF);

    /* Neighbouring codes and CD-ROM pass-through are not this interface. */
    CHECK(sdc_classify(v + 4, buf, sizeof buf, &r) == SDC_REQ_NOT_SECDRV);
    CHECK(sdc_classify(0x0004D014u, buf, sizeof buf, &r) == SDC_REQ_NOT_SECDRV);
}

static void test_policy(void)
{
    sdc_env e;
    memset(&e, 0, sizeof e);
    CHECK(sdc_choose_mode(&e) == SDC_MODE_OBSERVE);
    CHECK(sdc_choose_mode(NULL) == SDC_MODE_PASSIVE);

    e.safediscshim_installed = 1;
    CHECK(sdc_choose_mode(&e) == SDC_MODE_PASSIVE);
    e.user_force_observe = 1;
    CHECK(sdc_choose_mode(&e) == SDC_MODE_OBSERVE);

    memset(&e, 0, sizeof e);
    e.safediscshim_module = 1;
    CHECK(sdc_choose_mode(&e) == SDC_MODE_PASSIVE);
    memset(&e, 0, sizeof e);
    e.other_secdrv_shim = 1;
    CHECK(sdc_choose_mode(&e) == SDC_MODE_PASSIVE);

    CHECK(sdc_name_is_safediscshim("SafeDiscShim") == 1);
    CHECK(sdc_name_is_safediscshim("safediscshim 0.9.0") == 1);
    CHECK(sdc_name_is_safediscshim("SafeDisc Shim") == 1);
    CHECK(sdc_name_is_safediscshim("LanDisc") == 0);
    CHECK(sdc_name_is_safediscshim(NULL) == 0);
    CHECK(sdc_module_is_safediscshim("SafeDiscShim.dll") == 1);
    CHECK(sdc_module_is_safediscshim("C:\\Program Files\\SafeDiscShim\\safediscshim64.dll") == 1);
    CHECK(sdc_module_is_safediscshim("kernel32.dll") == 0);
    CHECK(strcmp(sdc_mode_name(SDC_MODE_PASSIVE), "passive") == 0);
}

int main(void)
{
    test_ioctl_decode();
    test_classify();
    test_observed_game_ioctl();
    test_policy();
    printf("%d checks, %d failures\n", checks, failures);
    return failures ? 1 : 0;
}
