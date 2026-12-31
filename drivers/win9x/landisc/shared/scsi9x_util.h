/*
 * scsi9x_util.h - Clean-room SCSI/MMC-3 CDB builders and Sense-to-IOS status mapping
 *
 * Portable C99: shared by LANDISC.VXD/PDR (freestanding i386) and Linux unit tests.
 */

#ifndef LANDISC9X_SCSI_UTIL_H
#define LANDISC9X_SCSI_UTIL_H

#include "landisc9x_ioctl.h"

#define LD9X_SCSI_STATUS_GOOD            0x00u
#define LD9X_SCSI_STATUS_CHECK_CONDITION 0x02u
#define LD9X_SCSI_STATUS_BUSY            0x08u

#define LD9X_SCSI_OP_TEST_UNIT_READY     0x00u
#define LD9X_SCSI_OP_REQUEST_SENSE       0x03u
#define LD9X_SCSI_OP_INQUIRY             0x12u
#define LD9X_SCSI_OP_START_STOP_UNIT     0x1Bu
#define LD9X_SCSI_OP_PREVENT_ALLOW       0x1Eu
#define LD9X_SCSI_OP_READ_CAPACITY       0x25u
#define LD9X_SCSI_OP_READ_10             0x28u
#define LD9X_SCSI_OP_READ_SUBCHANNEL     0x42u
#define LD9X_SCSI_OP_READ_TOC            0x43u
#define LD9X_SCSI_OP_READ_CD             0xBEu

/* Raw track modes matching CD-ROM raw read specs */
#define LD9X_TRACK_MODE_YELLOW_MODE2     0u
#define LD9X_TRACK_MODE_XA_FORM2         1u
#define LD9X_TRACK_MODE_CDDA             2u
#define LD9X_TRACK_MODE_RAW_C2_SUB       3u
#define LD9X_TRACK_MODE_RAW_C2           4u
#define LD9X_TRACK_MODE_RAW_SUB          5u

typedef struct _LANDISC9X_SENSE_INFO {
    uint8_t  ResponseCode;
    uint8_t  SenseKey;
    uint8_t  Asc;
    uint8_t  Ascq;
    uint8_t  InfoValid;
    uint8_t  Reserved[3];
    uint32_t Information;
} LANDISC9X_SENSE_INFO;

uint16_t ld9x_be16(const uint8_t *p);
uint32_t ld9x_be32(const uint8_t *p);
void     ld9x_put_be16(uint8_t *p, uint16_t v);
void     ld9x_put_be32(uint8_t *p, uint32_t v);

void ld9x_cdb_test_unit_ready(uint8_t cdb[LANDISC9X_MAX_CDB], uint8_t *cdb_len);
void ld9x_cdb_inquiry(uint8_t cdb[LANDISC9X_MAX_CDB], uint8_t *cdb_len, uint8_t alloc_len);
void ld9x_cdb_read_capacity(uint8_t cdb[LANDISC9X_MAX_CDB], uint8_t *cdb_len);
void ld9x_cdb_read10(uint8_t cdb[LANDISC9X_MAX_CDB], uint8_t *cdb_len, uint32_t lba, uint16_t blocks);
int  ld9x_cdb_read_cd(uint8_t cdb[LANDISC9X_MAX_CDB], uint8_t *cdb_len,
                      uint32_t lba, uint32_t blocks, uint32_t track_mode,
                      uint32_t *out_sector_bytes);
void ld9x_cdb_read_toc(uint8_t cdb[LANDISC9X_MAX_CDB], uint8_t *cdb_len,
                       uint8_t msf, uint8_t format, uint8_t track_or_session, uint16_t alloc_len);
void ld9x_cdb_read_subchannel(uint8_t cdb[LANDISC9X_MAX_CDB], uint8_t *cdb_len,
                              uint8_t msf, uint8_t subq, uint8_t format, uint8_t track, uint16_t alloc_len);
void ld9x_cdb_start_stop(uint8_t cdb[LANDISC9X_MAX_CDB], uint8_t *cdb_len, uint8_t load_eject, uint8_t start);
void ld9x_cdb_prevent_allow(uint8_t cdb[LANDISC9X_MAX_CDB], uint8_t *cdb_len, uint8_t prevent);

int      ld9x_parse_sense(const uint8_t *sense, uint32_t sense_len, LANDISC9X_SENSE_INFO *out);
uint16_t ld9x_sense_to_iors(uint8_t scsi_status, const uint8_t *sense, uint32_t sense_len);

#endif /* LANDISC9X_SCSI_UTIL_H */
