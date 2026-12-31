/*
 * nd_proto.h - Clean-room mTCP NetDrive UDP v2/v3 optical protocol codec
 * MIT License - CraZyP Productions
 *
 * Portable C99, endian-neutral (works on big-endian 68k/PPC Classic Macs and
 * little-endian x86_64/arm64 hosts).
 */

#ifndef LANDISC_ND_PROTO_H
#define LANDISC_ND_PROTO_H

#include <stddef.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

#define ND_DEFAULT_PORT       2002
#define ND_PROTO_V2           2
#define ND_PROTO_V3           3

#define ND_HEADER_V2_LEN      14
#define ND_HEADER_V3_LEN      16
#define ND_MAX_PAYLOAD        1024 /* LanDisc server maxPayload: 2 x 512-byte blocks */
#define ND_BLOCK_SIZE         512
#define ND_CD_SECTOR_SIZE     2048
#define ND_BLOCKS_PER_SECTOR  4
#define ND_MAX_BLOCKS_PER_PKT 2    /* 2 * 512 = 1024 <= ND_MAX_PAYLOAD */
#define ND_MAX_PACKET         (ND_HEADER_V3_LEN + ND_MAX_PAYLOAD + 64)

/* NetDrive operations */
#define ND_OP_CONNECT         1
#define ND_OP_DISCONNECT      2
#define ND_OP_READ            3
#define ND_OP_WRITE           4
#define ND_OP_MEDIA_STATUS    9    /* LanDisc v0.4.0 optional extension */
#define ND_OP_READ_AHEAD      128

/* NetDrive client types */
#define ND_CLIENT_BLOCK       1
#define ND_CLIENT_OPTICAL     2

/* NetDrive result codes */
#define ND_RESULT_OK          0
#define ND_RESULT_FAIL        1

/* Connect flags */
#define ND_FLAG_READONLY      0x0001

/* Media status flags (op 9) */
#define ND_MEDIA_LOADED       0x0001
#define ND_MEDIA_SLOT_BACKED  0x0002

/* Codec return codes */
#define ND_OK                 0
#define ND_ERR_SHORT          -1
#define ND_ERR_INVALID        -2
#define ND_ERR_SERVER_FAIL    -3
#define ND_ERR_MEDIUM_CHANGED -4
#define ND_ERR_MEDIUM_EJECTED -5
#define ND_ERR_SEQ_MISMATCH   -6
#define ND_ERR_SESSION        -7

typedef struct {
    uint16_t version;
    uint16_t session;
    uint16_t sequence;
    uint8_t  op;
    uint8_t  result;
    uint32_t start_lba;
    uint16_t count;
    uint16_t cmd_ext; /* v3 only */
} NdHeader;

typedef struct {
    uint16_t session;
    uint32_t size32;
    uint16_t flags;
    uint32_t cd_sectors;      /* 2048-byte sectors */
    uint8_t  leadout_msf[4];  /* [0]=frames, [1]=seconds, [2]=minutes, [3]=0 */
    uint64_t size64;
} NdConnectReply;

typedef struct {
    uint32_t generation;
    uint16_t flags;           /* ND_MEDIA_LOADED | ND_MEDIA_SLOT_BACKED */
    uint32_t sector_count;    /* 2048-byte sectors for optical sessions */
} NdMediaStatusReply;

/* Little-endian helpers */
uint16_t nd_get_le16(const uint8_t *p);
uint32_t nd_get_le32(const uint8_t *p);
uint64_t nd_get_le64(const uint8_t *p);
void     nd_put_le16(uint8_t *p, uint16_t v);
void     nd_put_le32(uint8_t *p, uint32_t v);

/* CD addressing helpers */
void     nd_lba_to_msf(uint32_t lba2048, uint8_t *min, uint8_t *sec, uint8_t *frame);
uint8_t  nd_to_bcd(uint8_t val);

/* Header helpers */
size_t   nd_header_len(uint16_t version);
int      nd_parse_header(const uint8_t *buf, size_t len, NdHeader *out);

/* Packet builders (return packet length in bytes, or 0 on error) */
size_t nd_build_connect(uint8_t *buf, size_t cap,
                        uint16_t version, uint16_t seq,
                        const uint8_t mac[6],
                        const char *os_name,
                        const char *image_name);

size_t nd_build_read(uint8_t *buf, size_t cap,
                     uint16_t version, uint16_t session, uint16_t seq,
                     uint32_t start_lba512, uint16_t block_count);

size_t nd_build_media_status(uint8_t *buf, size_t cap,
                             uint16_t version, uint16_t session, uint16_t seq);

size_t nd_build_disconnect(uint8_t *buf, size_t cap,
                           uint16_t version, uint16_t session, uint16_t seq);

/* Reply parsers */
int nd_classify_error(const uint8_t *msg, size_t msg_len);

int nd_parse_connect_reply(const uint8_t *buf, size_t len,
                           uint16_t expected_seq,
                           NdConnectReply *out,
                           char *err_msg, size_t err_cap);

int nd_parse_read_reply(const uint8_t *buf, size_t len,
                        uint16_t expected_session, uint16_t expected_seq,
                        uint16_t expected_blocks,
                        uint8_t *out_data, size_t out_cap,
                        size_t *out_bytes,
                        char *err_msg, size_t err_cap);

int nd_parse_media_status_reply(const uint8_t *buf, size_t len,
                                uint16_t expected_session, uint16_t expected_seq,
                                NdMediaStatusReply *out,
                                char *err_msg, size_t err_cap);

#ifdef __cplusplus
}
#endif

#endif /* LANDISC_ND_PROTO_H */
