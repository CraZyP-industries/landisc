/*
 * LanDisc SafeDisc compatibility shim (EXPERIMENTAL): request classifier.
 * MIT License. Copyright (c) 2026 CraZyP Industries LLC.
 */
#include "sdc_protocol.h"

static uint32_t read_le32(const unsigned char *p)
{
    return (uint32_t)p[0] | ((uint32_t)p[1] << 8) | ((uint32_t)p[2] << 16) | ((uint32_t)p[3] << 24);
}

sdc_req_kind sdc_classify(uint32_t ioctl, const void *in, size_t in_len, sdc_request *out)
{
    sdc_request r;
    r.kind = SDC_REQ_NOT_SECDRV;
    r.ioctl = ioctl;
    r.type = 0;
    r.type_present = 0;

    if (ioctl == SDC_IOCTL_SECDRV_EF) {
        r.kind = SDC_REQ_EF;
        if (in != NULL && in_len >= SDC_MIN_INPUT_LEN) {
            r.type = read_le32((const unsigned char *)in + SDC_TYPE_OFFSET);
            r.type_present = 1;
        }
    } else if (ioctl == SDC_IOCTL_SECDRV) {
        if (in == NULL || in_len < SDC_MIN_INPUT_LEN) {
            r.kind = SDC_REQ_TOO_SHORT;
        } else {
            r.type = read_le32((const unsigned char *)in + SDC_TYPE_OFFSET);
            r.type_present = 1;
            switch (r.type) {
            case SDC_TYPE_ALLOC: r.kind = SDC_REQ_ALLOC; break;
            case SDC_TYPE_USE:   r.kind = SDC_REQ_USE; break;
            case SDC_TYPE_FREE:  r.kind = SDC_REQ_FREE; break;
            default:             r.kind = SDC_REQ_UNKNOWN_TYPE; break;
            }
        }
    }
    if (out) *out = r;
    return r.kind;
}

const char *sdc_kind_name(sdc_req_kind k)
{
    switch (k) {
    case SDC_REQ_NOT_SECDRV:    return "not-secdrv";
    case SDC_REQ_TOO_SHORT:     return "secdrv-too-short";
    case SDC_REQ_ALLOC:         return "secdrv-alloc(0x96)";
    case SDC_REQ_USE:           return "secdrv-use(0x97)";
    case SDC_REQ_FREE:          return "secdrv-free(0x98)";
    case SDC_REQ_UNKNOWN_TYPE:  return "secdrv-unknown-type";
    case SDC_REQ_EF:            return "secdrv-ef002407";
    }
    return "invalid";
}

int sdc_is_secdrv_request(sdc_req_kind k)
{
    return k != SDC_REQ_NOT_SECDRV;
}
