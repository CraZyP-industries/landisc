/*
 * LanDisc SafeDisc compatibility shim (EXPERIMENTAL).
 *
 * Portable description of the part of the Macrovision secdrv.sys request
 * interface that public written sources document. See PROVENANCE.md for
 * every source and what came from it.
 *
 * This header deliberately does NOT define any reply format. No public
 * written source we found describes what secdrv.sys returns to a game,
 * so this component never builds a reply.
 *
 * MIT License. Copyright (c) 2026 CraZyP Industries LLC.
 */
#ifndef SDC_PROTOCOL_H
#define SDC_PROTOCOL_H

#include <stddef.h>
#include <stdint.h>

/* The one IOCTL code named by public write-ups of secdrv.sys.
 * Decoding (Microsoft CTL_CODE layout): device type 0xCA00, access
 * FILE_ANY_ACCESS, function 0xA04, method METHOD_NEITHER (3). */
#define SDC_IOCTL_SECDRV 0xCA002813u

/* IOCTL observed from the unmodified Tiberian Sun (SafeDisc 1.11) on
 * Windows XP SP3. Its buffer layout differs from SDC_IOCTL_SECDRV. */
#define SDC_IOCTL_SECDRV_EF 0xEF002407u

/* Byte offset in the input buffer of the request "TYPE" field. */
#define SDC_TYPE_OFFSET 4u
/* Bytes needed before the TYPE field can be read (offset + 4). */
#define SDC_MIN_INPUT_LEN 8u

/* TYPE values named by the CVE-2018-7249 research notes. */
#define SDC_TYPE_ALLOC 0x96u /* allocate a driver-side context */
#define SDC_TYPE_USE   0x97u /* use a context (transform input) */
#define SDC_TYPE_FREE  0x98u /* free a context */

/* Offset where the driver copies "a part of" its new context for 0x96.
 * The size and contents of that part are not documented. */
#define SDC_ALLOC_RESULT_OFFSET 0x10u

typedef enum {
    SDC_REQ_NOT_SECDRV = 0,  /* a different IOCTL code */
    SDC_REQ_TOO_SHORT,       /* our IOCTL, but input shorter than 8 bytes */
    SDC_REQ_ALLOC,           /* TYPE 0x96 */
    SDC_REQ_USE,             /* TYPE 0x97 */
    SDC_REQ_FREE,            /* TYPE 0x98 */
    SDC_REQ_UNKNOWN_TYPE,    /* our IOCTL, TYPE not documented */
    SDC_REQ_EF               /* observed 0xEF002407; reply rule unknown */
} sdc_req_kind;

typedef struct {
    sdc_req_kind kind;
    uint32_t ioctl;
    uint32_t type;       /* raw 32-bit little-endian word at offset 4 */
    int type_present;    /* 1 if the TYPE field could be read */
} sdc_request;

/* Classify one request. Never reads past in_len. in may be NULL if in_len is 0. */
sdc_req_kind sdc_classify(uint32_t ioctl, const void *in, size_t in_len, sdc_request *out);

const char *sdc_kind_name(sdc_req_kind k);

/* 1 if this request is one the shim would have to answer for a game. */
int sdc_is_secdrv_request(sdc_req_kind k);

#endif
